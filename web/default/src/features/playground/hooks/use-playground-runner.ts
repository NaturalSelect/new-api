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
import { useCallback, useEffect, useRef, useState } from 'react'
import { nanoid } from 'nanoid'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import {
  editImages,
  generateImages,
  PlaygroundApiError,
  sendChatCompletion,
  streamChatCompletion,
} from '../api'
import { MESSAGE_STATUS } from '../constants'
import { resolveModelCapabilities } from '../lib/model-capabilities'
import {
  buildChatCompletionPayload,
  buildImageEditFormData,
  buildImageGenerationPayload,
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

interface UsePlaygroundRunnerOptions {
  modelMetaMap: Map<string, PlaygroundModelMeta>
}

export function usePlaygroundRunner({
  modelMetaMap,
}: UsePlaygroundRunnerOptions) {
  const { t } = useTranslation()
  const [isGenerating, setIsGenerating] = useState(false)
  const abortControllerRef = useRef<AbortController | null>(null)

  useEffect(() => {
    return () => {
      abortControllerRef.current?.abort()
    }
  }, [])

  const stopGeneration = useCallback(() => {
    abortControllerRef.current?.abort()
    abortControllerRef.current = null
  }, [])

  const executeAssistantTurn = useCallback(
    async (params: {
      sessionId: string
      historyMessages: PlaygroundMessage[]
      assistantMessageId: string
      assistantVersionId: string
      config: SessionConfig
    }) => {
      const {
        sessionId,
        historyMessages,
        assistantMessageId,
        assistantVersionId,
        config,
      } = params

      const updateVersion = usePlaygroundStore.getState().updateVersion
      const meta = modelMetaMap.get(config.model)
      const capabilities = resolveModelCapabilities(meta, config.model)

      const controller = new AbortController()
      abortControllerRef.current = controller
      setIsGenerating(true)

      const startedAt = Date.now()
      let reasoningStartAt: number | null = null
      let reasoningDuration = 0

      try {
        // Dedicated image models -> /pg/images/generations or /pg/images/edits
        if (capabilities.isDedicatedImageModel) {
          const lastUser = [...historyMessages]
            .reverse()
            .find((m) => m.role === 'user')
          const lastUserVersion = lastUser ? getActiveVersion(lastUser) : null
          const prompt = lastUserVersion?.content.trim() ?? ''
          const imageAttachments = (lastUserVersion?.attachments ?? []).filter(
            (att) => att.kind === 'image'
          )

          let generatedImages: GeneratedImageItem[]
          if (imageAttachments.length > 0) {
            const formData = await buildImageEditFormData(
              prompt || 'Edit the provided image',
              imageAttachments,
              config
            )
            generatedImages = await editImages(
              formData,
              config.group,
              config.imageConfig.size,
              controller.signal
            )
          } else {
            const payload = buildImageGenerationPayload(prompt, config)
            generatedImages = await generateImages(
              payload,
              config.group,
              controller.signal
            )
          }

          const revisedPrompts = generatedImages
            .map((img) => img.revisedPrompt)
            .filter((p): p is string => Boolean(p))
          const summaryText =
            revisedPrompts.length > 0 ? revisedPrompts[0] : ''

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
          let usage: MessageUsage | undefined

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
                  delta.reasoning_content ?? delta.reasoning ?? ''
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
                  usage: usage
                    ? { ...usage, durationMs: Date.now() - startedAt }
                    : v.usage,
                  status: MESSAGE_STATUS.STREAMING,
                })
              )
            },
            controller.signal
          )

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

          updateVersion(
            sessionId,
            assistantMessageId,
            assistantVersionId,
            (v) => ({
              ...v,
              content: finalExtracted.cleanedMarkdown,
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
              usage: {
                ...(usage ?? {}),
                durationMs: Date.now() - startedAt,
              },
              status: MESSAGE_STATUS.COMPLETE,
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
            msg?.reasoning_content ?? msg?.reasoning ?? ''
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

          updateVersion(
            sessionId,
            assistantMessageId,
            assistantVersionId,
            (v) => ({
              ...v,
              content: extracted.cleanedMarkdown,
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
              status: MESSAGE_STATUS.COMPLETE,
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
                  (v.generatedImages && v.generatedImages.length > 0)
              )
              return {
                ...v,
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
        if (abortControllerRef.current === controller) {
          abortControllerRef.current = null
        }
        setIsGenerating(false)
      }
    },
    [modelMetaMap, t]
  )

  const sendMessage = useCallback(
    async (text: string, attachments: PlaygroundAttachment[] = []) => {
      if (isGenerating) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const trimmed = text.trim()
      if (!trimmed && attachments.length === 0) return

      const state = usePlaygroundStore.getState()
      const session = state.sessions.find((s) => s.id === state.activeSessionId)
      if (!session) return

      if (!session.config.model) {
        toast.warning(t('Please select a model first'))
        return
      }

      const {
        sessionId,
        assistantMessageId,
        assistantVersionId,
      } = state.appendUserAndAssistantTurn({
        userContent: trimmed,
        userAttachments: attachments,
        model: session.config.model,
      })

      const updatedSession = usePlaygroundStore
        .getState()
        .sessions.find((s) => s.id === sessionId)
      if (!updatedSession) return

      // Exclude the newly created placeholder assistant message from history
      const historyMessages = updatedSession.messages.slice(0, -1)

      await executeAssistantTurn({
        sessionId,
        historyMessages,
        assistantMessageId,
        assistantVersionId,
        config: updatedSession.config,
      })
    },
    [isGenerating, executeAssistantTurn, t]
  )

  const regenerateMessage = useCallback(
    async (messageId: string) => {
      if (isGenerating) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const state = usePlaygroundStore.getState()
      const session = state.sessions.find((s) => s.id === state.activeSessionId)
      if (!session) return

      const msgIndex = session.messages.findIndex((m) => m.id === messageId)
      if (msgIndex === -1) return
      if (session.messages[msgIndex].role !== 'assistant') return

      const versionId = state.appendAssistantVersion(
        session.id,
        messageId,
        session.config.model
      )
      if (!versionId) return

      const historyMessages = session.messages.slice(0, msgIndex)
      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages,
        assistantMessageId: messageId,
        assistantVersionId: versionId,
        config: session.config,
      })
    },
    [isGenerating, executeAssistantTurn, t]
  )

  const editAndSubmitUserMessage = useCallback(
    async (messageId: string, newContent: string) => {
      if (isGenerating) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const trimmed = newContent.trim()
      if (!trimmed) return

      const state = usePlaygroundStore.getState()
      const session = state.sessions.find((s) => s.id === state.activeSessionId)
      if (!session) return

      state.editMessageContent(session.id, messageId, trimmed)
      state.truncateAfterMessage(session.id, messageId)

      const afterTruncate = usePlaygroundStore
        .getState()
        .sessions.find((s) => s.id === session.id)
      if (!afterTruncate) return

      const assistantMessageId = nanoid()
      const assistantVersionId = nanoid()
      const now = Date.now()

      usePlaygroundStore.setState((s) => ({
        sessions: s.sessions.map((sess) =>
          sess.id === session.id
            ? {
                ...sess,
                updatedAt: now,
                messages: [
                  ...sess.messages,
                  {
                    id: assistantMessageId,
                    role: 'assistant',
                    activeVersionIndex: 0,
                    createdAt: now,
                    versions: [
                      {
                        id: assistantVersionId,
                        content: '',
                        model: sess.config.model,
                        status: MESSAGE_STATUS.LOADING,
                        createdAt: now,
                      },
                    ],
                  },
                ],
              }
            : sess
        ),
      }))

      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages: afterTruncate.messages,
        assistantMessageId,
        assistantVersionId,
        config: afterTruncate.config,
      })
    },
    [isGenerating, executeAssistantTurn, t]
  )

  const continueAfterToolSubmit = useCallback(
    async (assistantMessageId: string) => {
      if (isGenerating) {
        toast.warning(t('Please wait for the current generation to complete'))
        return
      }
      const state = usePlaygroundStore.getState()
      const session = state.sessions.find((s) => s.id === state.activeSessionId)
      if (!session) return

      const msgIndex = session.messages.findIndex(
        (m) => m.id === assistantMessageId
      )
      if (msgIndex === -1) return

      const historyMessages = session.messages.slice(0, msgIndex + 1)
      const nextAssistantId = nanoid()
      const nextVersionId = nanoid()
      const now = Date.now()

      usePlaygroundStore.setState((s) => ({
        sessions: s.sessions.map((sess) =>
          sess.id === session.id
            ? {
                ...sess,
                updatedAt: now,
                messages: [
                  ...historyMessages,
                  {
                    id: nextAssistantId,
                    role: 'assistant',
                    activeVersionIndex: 0,
                    createdAt: now,
                    versions: [
                      {
                        id: nextVersionId,
                        content: '',
                        model: sess.config.model,
                        status: MESSAGE_STATUS.LOADING,
                        createdAt: now,
                      },
                    ],
                  },
                ],
              }
            : sess
        ),
      }))

      await executeAssistantTurn({
        sessionId: session.id,
        historyMessages,
        assistantMessageId: nextAssistantId,
        assistantVersionId: nextVersionId,
        config: session.config,
      })
    },
    [isGenerating, executeAssistantTurn, t]
  )

  return {
    isGenerating,
    sendMessage,
    regenerateMessage,
    editAndSubmitUserMessage,
    continueAfterToolSubmit,
    stopGeneration,
  }
}
