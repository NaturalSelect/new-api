/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useCallback, useSyncExternalStore } from 'react'
import { nanoid } from 'nanoid'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import {
  editImages,
  generateImages,
  PlaygroundApiError,
  sendChatCompletion,
  streamChatCompletion,
} from '../api'
import { MESSAGE_STATUS } from '../constants'
import {
  resolveEffectiveRequestMode,
  resolveModelCapabilities,
} from '../lib/model-capabilities'
import {
  buildChatCompletionPayload,
  buildImageEditPayload,
  buildImageGenerationPayload,
  normalizeImageSizeParam,
} from '../lib/payload-builder'
import {
  extractInlineDataImages,
  mergeToolCallDeltas,
  parseAnnotations,
  parseThinkTags,
} from '../lib/response-parser'
import {
  getActiveVersion,
  usePlaygroundStore,
} from '../store/use-playground-store'
import type {
  GeneratedImageItem,
  MessageSource,
  MessageToolCall,
  MessageUsage,
  PlaygroundAttachment,
  PlaygroundMessage,
  PlaygroundModelMeta,
  SessionConfig,
} from '../types'

interface ActiveRunEntry {
  controller: AbortController
  ownerUserId: number | null
}

// NOTE: Keep active runs at module scope so navigating to other SPA pages does not abort in-flight requests.
const activeRuns = new Map<string, ActiveRunEntry>()
let runningSnapshot: ReadonlySet<string> = new Set()
const runnerListeners = new Set<() => void>()

function emitRunnerChange() {
  runningSnapshot = new Set(activeRuns.keys())
  for (const listener of runnerListeners) {
    listener()
  }
}

function subscribeRunner(listener: () => void) {
  runnerListeners.add(listener)
  return () => {
    runnerListeners.delete(listener)
  }
}

function getRunningSnapshot(): ReadonlySet<string> {
  return runningSnapshot
}

function registerSessionRun(
  sessionId: string,
  ownerUserId: number | null,
  controller?: AbortController
): AbortController {
  const existing = activeRuns.get(sessionId)
  const resolved = controller ?? existing?.controller ?? new AbortController()
  activeRuns.set(sessionId, {
    controller: resolved,
    ownerUserId,
  })
  emitRunnerChange()
  return resolved
}

function clearSessionRun(sessionId: string, controller?: AbortController) {
  const existing = activeRuns.get(sessionId)
  if (!existing) return
  if (controller && existing.controller !== controller) return
  activeRuns.delete(sessionId)
  emitRunnerChange()
}

function stopForeignUserRuns(userId: number | null) {
  for (const entry of activeRuns.values()) {
    if (entry.ownerUserId !== userId) {
      entry.controller.abort()
    }
  }
}

useAuthStore.subscribe((state) => {
  if (activeRuns.size === 0) return
  stopForeignUserRuns(state.auth.user?.id ?? null)
})

interface UsePlaygroundRunnerOptions {
  modelMetaMap: Map<string, PlaygroundModelMeta>
  imageModelKeywords?: readonly string[]
}

export function usePlaygroundRunner({
  modelMetaMap,
  imageModelKeywords,
}: UsePlaygroundRunnerOptions) {
  const { t } = useTranslation()
  const runningSessionIds = useSyncExternalStore(
    subscribeRunner,
    getRunningSnapshot,
    getRunningSnapshot
  )

  const stopGeneration = useCallback((sessionId?: string) => {
    const targetId = sessionId ?? usePlaygroundStore.getState().activeSessionId
    activeRuns.get(targetId)?.controller.abort()
  }, [])

  const stopAllGenerations = useCallback(() => {
    for (const entry of activeRuns.values()) {
      entry.controller.abort()
    }
  }, [])

  const executeAssistantTurn = useCallback(
    async (params: {
      sessionId: string
      historyMessages: PlaygroundMessage[]
      assistantMessageId: string
      assistantVersionId: string
      config: SessionConfig
      controller?: AbortController
    }) => {
      const {
        sessionId,
        historyMessages,
        assistantMessageId,
        assistantVersionId,
        config,
      } = params

      const ownerUserId = usePlaygroundStore.getState().currentUserId
      const rawUpdateVersion = usePlaygroundStore.getState().updateVersion
      const updateVersion: typeof rawUpdateVersion = (
        targetSessionId,
        targetMessageId,
        targetVersionId,
        updater
      ) => {
        // NOTE: Drop late writes if the user switched accounts while this request ran in the background.
        if (usePlaygroundStore.getState().currentUserId !== ownerUserId) return
        rawUpdateVersion(
          targetSessionId,
          targetMessageId,
          targetVersionId,
          updater
        )
      }
      const meta = modelMetaMap.get(config.model)
      const capabilities = resolveModelCapabilities(
        meta,
        config.model,
        imageModelKeywords
      )
      const effectiveMode = resolveEffectiveRequestMode(
        capabilities,
        config.requestMode
      )

      const controller = registerSessionRun(
        sessionId,
        ownerUserId,
        params.controller
      )

      const startedAt = Date.now()
      let reasoningStartAt: number | null = null
      let reasoningDuration = 0

      try {
        if (controller.signal.aborted) {
          throw new DOMException('Aborted', 'AbortError')
        }

        // Image API mode -> /pg/images/generations or /pg/images/edits
        if (effectiveMode === 'image') {
          const lastUser = [...historyMessages]
            .reverse()
            .find((m) => m.role === 'user')
          const lastUserVersion = lastUser ? getActiveVersion(lastUser) : null
          const prompt = lastUserVersion?.content.trim() ?? ''
          const imageAttachments = (lastUserVersion?.attachments ?? []).filter(
            (att) => att.kind === 'image'
          )

          const handleImageProgress = (partialImages: GeneratedImageItem[]) => {
            if (partialImages.length === 0) return
            updateVersion(
              sessionId,
              assistantMessageId,
              assistantVersionId,
              (v) => ({
                ...v,
                generatedImages: partialImages,
                status: MESSAGE_STATUS.STREAMING,
              })
            )
          }

          let generatedImages: GeneratedImageItem[]
          if (imageAttachments.length > 0) {
            const editPayload = await buildImageEditPayload(
              prompt || 'Edit the provided image',
              imageAttachments,
              config
            )
            generatedImages = await editImages(
              editPayload,
              config.group,
              normalizeImageSizeParam(config.imageConfig.size),
              controller.signal,
              handleImageProgress
            )
          } else {
            const payload = buildImageGenerationPayload(prompt, config)
            generatedImages = await generateImages(
              payload,
              config.group,
              controller.signal,
              handleImageProgress
            )
          }

          const revisedPrompts = generatedImages
            .map((img) => img.revisedPrompt)
            .filter((p): p is string => Boolean(p))
          const summaryText =
            revisedPrompts.length > 0 ? revisedPrompts[0] : ''

          if (generatedImages.length === 0 && !summaryText) {
            updateVersion(
              sessionId,
              assistantMessageId,
              assistantVersionId,
              (v) => ({
                ...v,
                content: t('Model returned no image'),
                status: MESSAGE_STATUS.ERROR,
                usage: {
                  durationMs: Date.now() - startedAt,
                },
              })
            )
            return
          }

          updateVersion(sessionId, assistantMessageId, assistantVersionId, (v) => ({
            ...v,
            content: summaryText,
            generatedImages,
            status: MESSAGE_STATUS.COMPLETE,
            usage: {
              durationMs: Date.now() - startedAt,
            },
          }))
          return
        }

        // Chat completions (streaming or non-streaming), including Gemini native image generation
        const payload = buildChatCompletionPayload(
          historyMessages,
          config,
          capabilities
        )

        if (config.stream) {
          let rawContent = ''
          let explicitReasoning = ''
          let sources: MessageSource[] = []
          let toolCalls: MessageToolCall[] = []
          let images: GeneratedImageItem[] = []
          let extraContent: Record<string, unknown> | undefined
          let usage: MessageUsage | undefined
          let flushTimer: ReturnType<typeof setTimeout> | null = null
          let hasFlushedFirstChunk = false
          let hasPendingChunk = false

          const flushStreamSnapshot = () => {
            if (flushTimer !== null) {
              clearTimeout(flushTimer)
              flushTimer = null
            }
            if (!hasPendingChunk) return
            hasPendingChunk = false
            hasFlushedFirstChunk = true

            const thinkParsed = parseThinkTags(rawContent)
            if (thinkParsed.inThinkBlock && reasoningStartAt === null) {
              reasoningStartAt = Date.now()
            } else if (
              !thinkParsed.inThinkBlock &&
              thinkParsed.reasoning &&
              reasoningStartAt !== null &&
              reasoningDuration === 0
            ) {
              reasoningDuration = Math.max(
                1,
                Math.round((Date.now() - reasoningStartAt) / 1000)
              )
            }

            const combinedReasoning = [
              explicitReasoning.trim(),
              thinkParsed.reasoning,
            ]
              .filter(Boolean)
              .join('\n\n')

            const extracted = extractInlineDataImages(
              thinkParsed.content,
              images
            )
            images = extracted.images

            updateVersion(
              sessionId,
              assistantMessageId,
              assistantVersionId,
              (v) => ({
                ...v,
                content: extracted.cleanedMarkdown,
                generatedImages: images.length > 0 ? images : undefined,
                reasoning: combinedReasoning
                  ? {
                      content: combinedReasoning,
                      duration: reasoningDuration,
                    }
                  : undefined,
                sources: sources.length > 0 ? sources : undefined,
                toolCalls: toolCalls.length > 0 ? toolCalls : undefined,
                extraContent: extraContent ?? v.extraContent,
                usage: usage
                  ? { ...usage, durationMs: Date.now() - startedAt }
                  : v.usage,
                status: MESSAGE_STATUS.STREAMING,
              })
            )
          }

          const scheduleStreamFlush = () => {
            hasPendingChunk = true
            if (!hasFlushedFirstChunk) {
              flushStreamSnapshot()
              return
            }
            if (flushTimer !== null) return
            flushTimer = setTimeout(flushStreamSnapshot, 40)
          }

          try {
            await streamChatCompletion(
              payload,
              config.group,
              (chunk) => {
                if (chunk.usage) {
                  usage = {
                    promptTokens: chunk.usage.prompt_tokens,
                    completionTokens: chunk.usage.completion_tokens,
                    totalTokens: chunk.usage.total_tokens,
                    reasoningTokens:
                      chunk.usage.completion_tokens_details?.reasoning_tokens,
                  }
                }

                const choice = chunk.choices?.[0]
                const delta = choice?.delta
                if (!delta && !chunk.usage) return

                if (delta?.reasoning_content || delta?.reasoning) {
                  if (reasoningStartAt === null) {
                    reasoningStartAt = Date.now()
                  }
                  explicitReasoning +=
                    delta.reasoning_content || delta.reasoning || ''
                }

                if (delta?.content) {
                  if (reasoningStartAt !== null && reasoningDuration === 0) {
                    reasoningDuration = Math.max(
                      1,
                      Math.round((Date.now() - reasoningStartAt) / 1000)
                    )
                  }
                  rawContent += delta.content
                }

                if (delta?.annotations && delta.annotations.length > 0) {
                  sources = parseAnnotations(delta.annotations, sources)
                }

                if (delta?.tool_calls && delta.tool_calls.length > 0) {
                  toolCalls = mergeToolCallDeltas(toolCalls, delta.tool_calls)
                }

                if (delta?.extra_content) {
                  extraContent = {
                    ...(extraContent ?? {}),
                    ...delta.extra_content,
                  }
                }

                scheduleStreamFlush()
              },
              controller.signal
            )
          } catch (streamErr) {
            // NOTE: Flush buffered chunks before handling abort/error so received partial output is preserved.
            flushStreamSnapshot()
            throw streamErr
          } finally {
            if (flushTimer !== null) {
              clearTimeout(flushTimer)
              flushTimer = null
            }
          }

          // Finalize streaming turn
          const finalThink = parseThinkTags(rawContent)
          const finalReasoning = [
            explicitReasoning.trim(),
            finalThink.reasoning,
          ]
            .filter(Boolean)
            .join('\n\n')
          if (
            finalReasoning &&
            reasoningStartAt !== null &&
            reasoningDuration === 0
          ) {
            reasoningDuration = Math.max(
              1,
              Math.round((Date.now() - reasoningStartAt) / 1000)
            )
          }

          const finalExtracted = extractInlineDataImages(
            finalThink.content,
            images
          )
          const finalizedToolCalls: MessageToolCall[] = toolCalls.map((tc) => ({
            ...tc,
            status: tc.status === 'streaming' ? 'pending' : tc.status,
          }))
          const hasOutput = Boolean(
            finalExtracted.cleanedMarkdown.trim() ||
              finalReasoning ||
              finalExtracted.images.length > 0 ||
              finalizedToolCalls.length > 0
          )

          updateVersion(
            sessionId,
            assistantMessageId,
            assistantVersionId,
            (v) => ({
              ...v,
              content: hasOutput
                ? finalExtracted.cleanedMarkdown
                : t('Model returned an empty response'),
              generatedImages:
                finalExtracted.images.length > 0
                  ? finalExtracted.images
                  : undefined,
              reasoning: finalReasoning
                ? { content: finalReasoning, duration: reasoningDuration }
                : undefined,
              sources: sources.length > 0 ? sources : undefined,
              toolCalls:
                finalizedToolCalls.length > 0 ? finalizedToolCalls : undefined,
              extraContent: extraContent ?? v.extraContent,
              usage: {
                ...(usage ?? {}),
                durationMs: Date.now() - startedAt,
              },
              status: hasOutput
                ? MESSAGE_STATUS.COMPLETE
                : MESSAGE_STATUS.ERROR,
            })
          )
        } else {
          const response = await sendChatCompletion(
            payload,
            config.group,
            controller.signal
          )
          const choice = response.choices?.[0]
          const msg = choice?.message
          const rawContent = msg?.content ?? ''
          const explicitReasoning =
            msg?.reasoning_content || msg?.reasoning || ''
          const thinkParsed = parseThinkTags(rawContent)
          const combinedReasoning = [
            explicitReasoning.trim(),
            thinkParsed.reasoning,
          ]
            .filter(Boolean)
            .join('\n\n')

          const extracted = extractInlineDataImages(thinkParsed.content)
          const sources = parseAnnotations(msg?.annotations)
          const toolCalls: MessageToolCall[] = (msg?.tool_calls ?? []).map(
            (tc) => ({
              id: tc.id || nanoid(),
              name: tc.function.name,
              arguments: tc.function.arguments,
              extraContent: tc.extra_content,
              status: 'pending',
            })
          )
          const hasOutput = Boolean(
            extracted.cleanedMarkdown.trim() ||
              combinedReasoning ||
              extracted.images.length > 0 ||
              toolCalls.length > 0
          )

          updateVersion(
            sessionId,
            assistantMessageId,
            assistantVersionId,
            (v) => ({
              ...v,
              content: hasOutput
                ? extracted.cleanedMarkdown
                : t('Model returned an empty response'),
              generatedImages:
                extracted.images.length > 0 ? extracted.images : undefined,
              reasoning: combinedReasoning
                ? { content: combinedReasoning, duration: 0 }
                : undefined,
              sources: sources.length > 0 ? sources : undefined,
              toolCalls: toolCalls.length > 0 ? toolCalls : undefined,
              extraContent: msg?.extra_content,
              usage: {
                promptTokens: response.usage?.prompt_tokens,
                completionTokens: response.usage?.completion_tokens,
                totalTokens: response.usage?.total_tokens,
                reasoningTokens:
                  response.usage?.completion_tokens_details?.reasoning_tokens,
                durationMs: Date.now() - startedAt,
              },
              status: hasOutput
                ? MESSAGE_STATUS.COMPLETE
                : MESSAGE_STATUS.ERROR,
            })
          )
        }
      } catch (err: unknown) {
        const isAbort =
          err instanceof DOMException
            ? err.name === 'AbortError'
            : err instanceof Error && err.name === 'AbortError'

        if (isAbort) {
          updateVersion(
            sessionId,
            assistantMessageId,
            assistantVersionId,
            (v) => {
              const hasOutput = Boolean(
                v.content ||
                  v.reasoning?.content ||
                  (v.generatedImages && v.generatedImages.length > 0) ||
                  (v.toolCalls && v.toolCalls.length > 0)
              )
              const finalizedAbortToolCalls = v.toolCalls?.map((tc) => ({
                ...tc,
                status: tc.status === 'streaming' ? ('pending' as const) : tc.status,
              }))
              return {
                ...v,
                toolCalls: finalizedAbortToolCalls,
                status: hasOutput
                  ? MESSAGE_STATUS.COMPLETE
                  : MESSAGE_STATUS.ERROR,
                content: hasOutput ? v.content : t('Generation was interrupted'),
                usage: {
                  ...(v.usage ?? {}),
                  durationMs: Date.now() - startedAt,
                },
              }
            }
          )
          return
        }

        const apiErr = err instanceof PlaygroundApiError ? err : null
        const errorMessage =
          apiErr?.message ||
          (err instanceof Error ? err.message : t('Request error occurred'))

        updateVersion(
          sessionId,
          assistantMessageId,
          assistantVersionId,
          (v) => ({
            ...v,
            content: errorMessage,
            status: MESSAGE_STATUS.ERROR,
            errorCode: apiErr?.code ?? null,
            usage: {
              ...(v.usage ?? {}),
              durationMs: Date.now() - startedAt,
            },
          })
        )
      } finally {
        clearSessionRun(sessionId, controller)
      }
    },
    [modelMetaMap, imageModelKeywords, t]
  )

  const sendMessage = useCallback(
    (
      text: string,
      attachments: PlaygroundAttachment[] = [],
      targetSessionId?: string
    ): boolean => {
      const trimmed = text.trim()
      if (!trimmed && attachments.length === 0) return false

      const state = usePlaygroundStore.getState()
      const sessionId = targetSessionId ?? state.activeSessionId
      if (activeRuns.has(sessionId)) {
        toast.warning(t('Please wait for the current generation to complete'))
        return false
      }
      const session = state.sessions.find((s) => s.id === sessionId)
      if (!session) return false

      if (!session.config.model.trim()) {
        toast.warning(t('Please select a model first'))
        return false
      }

      const controller = registerSessionRun(sessionId, state.currentUserId)
      const {
        assistantMessageId,
        assistantVersionId,
      } = state.appendUserAndAssistantTurn({
        sessionId,
        userContent: trimmed,
        userAttachments: attachments,
        model: session.config.model,
      })

      const updatedSession = usePlaygroundStore
        .getState()
        .sessions.find((s) => s.id === sessionId)
      if (!updatedSession) {
        clearSessionRun(sessionId, controller)
        return false
      }

      // Exclude the newly created placeholder assistant message from history
      const historyMessages = updatedSession.messages.slice(0, -1)

      void executeAssistantTurn({
        sessionId,
        historyMessages,
        assistantMessageId,
        assistantVersionId,
        config: updatedSession.config,
        controller,
      })
      return true
    },
    [executeAssistantTurn, t]
  )

  const regenerateMessage = useCallback(
    async (messageId: string, targetSessionId?: string) => {
      const state = usePlaygroundStore.getState()
      const sessionId = targetSessionId ?? state.activeSessionId
      if (activeRuns.has(sessionId)) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const session = state.sessions.find((s) => s.id === sessionId)
      if (!session) return

      const msgIndex = session.messages.findIndex((m) => m.id === messageId)
      if (msgIndex === -1) return
      if (session.messages[msgIndex].role !== 'assistant') return

      const controller = registerSessionRun(sessionId, state.currentUserId)
      const versionId = state.appendAssistantVersion(
        session.id,
        messageId,
        session.config.model
      )
      if (!versionId) {
        clearSessionRun(sessionId, controller)
        return
      }

      const historyMessages = session.messages.slice(0, msgIndex)
      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages,
        assistantMessageId: messageId,
        assistantVersionId: versionId,
        config: session.config,
        controller,
      })
    },
    [executeAssistantTurn, t]
  )

  const editAndSubmitUserMessage = useCallback(
    async (
      messageId: string,
      newContent: string,
      targetSessionId?: string
    ) => {
      const state = usePlaygroundStore.getState()
      const sessionId = targetSessionId ?? state.activeSessionId
      if (activeRuns.has(sessionId)) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const session = state.sessions.find((s) => s.id === sessionId)
      if (!session) return

      const targetMessage = session.messages.find((m) => m.id === messageId)
      const targetVersion = targetMessage
        ? getActiveVersion(targetMessage)
        : null
      const trimmed = newContent.trim()
      if (!trimmed && !(targetVersion?.attachments?.length)) return

      const controller = registerSessionRun(sessionId, state.currentUserId)
      state.editMessageContent(session.id, messageId, trimmed)
      state.truncateAfterMessage(session.id, messageId)

      const afterTruncate = usePlaygroundStore
        .getState()
        .sessions.find((s) => s.id === session.id)
      if (!afterTruncate) {
        clearSessionRun(sessionId, controller)
        return
      }

      const placeholder = state.appendAssistantPlaceholder(
        session.id,
        afterTruncate.config.model
      )
      if (!placeholder) {
        clearSessionRun(sessionId, controller)
        return
      }

      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages: afterTruncate.messages,
        assistantMessageId: placeholder.assistantMessageId,
        assistantVersionId: placeholder.assistantVersionId,
        config: afterTruncate.config,
        controller,
      })
    },
    [executeAssistantTurn, t]
  )

  const continueAfterToolSubmit = useCallback(
    async (assistantMessageId: string, targetSessionId?: string) => {
      const state = usePlaygroundStore.getState()
      const sessionId = targetSessionId ?? state.activeSessionId
      if (activeRuns.has(sessionId)) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const session = state.sessions.find((s) => s.id === sessionId)
      if (!session) return

      const msgIndex = session.messages.findIndex(
        (m) => m.id === assistantMessageId
      )
      if (msgIndex === -1) return

      const controller = registerSessionRun(sessionId, state.currentUserId)
      const historyMessages = session.messages.slice(0, msgIndex + 1)
      const placeholder = state.appendAssistantPlaceholder(
        session.id,
        session.config.model,
        assistantMessageId
      )
      if (!placeholder) {
        clearSessionRun(sessionId, controller)
        return
      }

      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages,
        assistantMessageId: placeholder.assistantMessageId,
        assistantVersionId: placeholder.assistantVersionId,
        config: session.config,
        controller,
      })
    },
    [executeAssistantTurn, t]
  )

  return {
    runningSessionIds,
    sendMessage,
    regenerateMessage,
    editAndSubmitUserMessage,
    continueAfterToolSubmit,
    stopGeneration,
    stopAllGenerations,
  }
}
