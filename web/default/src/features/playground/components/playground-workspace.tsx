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
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { getPlaygroundModels, getUserGroups } from '../api'
import { usePlaygroundRunner } from '../hooks/use-playground-runner'
import { createRemoteImageAttachment } from '../lib/media-utils'
import { resolveModelCapabilities } from '../lib/model-capabilities'
import { usePlaygroundStore } from '../store/use-playground-store'
import type { PlaygroundModelMeta } from '../types'
import type { ModelCategoryFilter } from './model-picker'
import { PlaygroundChat } from './playground-chat'
import { PlaygroundComposer } from './playground-composer'
import { PlaygroundHeader } from './playground-header'
import { SessionSidebar } from './session-sidebar'
import { StudioSettingsSheet } from './studio-settings-sheet'

export function PlaygroundWorkspace() {
  const { t } = useTranslation()

  const hydrated = usePlaygroundStore((s) => s.hydrated)
  const hydrate = usePlaygroundStore((s) => s.hydrate)
  const sessions = usePlaygroundStore((s) => s.sessions)
  const activeSessionId = usePlaygroundStore((s) => s.activeSessionId)
  const createSession = usePlaygroundStore((s) => s.createSession)
  const deleteSession = usePlaygroundStore((s) => s.deleteSession)
  const updateSessionConfig = usePlaygroundStore((s) => s.updateSessionConfig)
  const resetSessionConfig = usePlaygroundStore((s) => s.resetSessionConfig)
  const setActiveVersion = usePlaygroundStore((s) => s.setActiveVersion)
  const editMessageContent = usePlaygroundStore((s) => s.editMessageContent)
  const deleteMessage = usePlaygroundStore((s) => s.deleteMessage)
  const submitToolCallResult = usePlaygroundStore((s) => s.submitToolCallResult)
  const dismissToolCall = usePlaygroundStore((s) => s.dismissToolCall)
  const enqueueComposerAttachment = usePlaygroundStore(
    (s) => s.enqueueComposerAttachment
  )

  const [draftsBySession, setDraftsBySession] = useState<Record<string, string>>(
    {}
  )
  const [modelPickerOpen, setModelPickerOpen] = useState(false)
  const [modelPickerCategory, setModelPickerCategory] =
    useState<ModelCategoryFilter>('all')

  useEffect(() => {
    void hydrate()
  }, [hydrate])

  const { data: models = [] } = useQuery({
    queryKey: ['playground', 'models-meta'],
    queryFn: getPlaygroundModels,
    staleTime: 60_000,
  })

  const { data: groups = [] } = useQuery({
    queryKey: ['playground', 'user-groups'],
    queryFn: getUserGroups,
    staleTime: 60_000,
  })

  const modelMetaMap = useMemo(() => {
    const map = new Map<string, PlaygroundModelMeta>()
    for (const m of models) {
      map.set(m.model_name, m)
    }
    return map
  }, [models])

  const activeSession = useMemo(
    () => sessions.find((s) => s.id === activeSessionId) ?? sessions[0],
    [sessions, activeSessionId]
  )

  const activeConfig = activeSession.config
  const activeModelMeta = modelMetaMap.get(activeConfig.model) ?? null
  const capabilities = useMemo(
    () => resolveModelCapabilities(activeModelMeta, activeConfig.model),
    [activeModelMeta, activeConfig.model]
  )

  // Auto-heal model selection when available models load
  useEffect(() => {
    if (!hydrated || models.length === 0) return
    const valid = models.some((m) => m.model_name === activeConfig.model)
    if (!valid) {
      const preferred =
        models.find((m) => m.model_name.toLowerCase().includes('gemini-2.5')) ??
        models.find((m) => m.model_name.toLowerCase().includes('gemini')) ??
        models.find(
          (m) => !resolveModelCapabilities(m, m.model_name).isDedicatedImageModel
        ) ??
        models[0]
      if (preferred) {
        updateSessionConfig({ model: preferred.model_name })
      }
    }
  }, [hydrated, models, activeConfig.model, updateSessionConfig])

  // Auto-heal group selection when available groups load
  useEffect(() => {
    if (!hydrated || groups.length === 0) return
    const valid = groups.some((g) => g.value === activeConfig.group)
    if (!valid) {
      const fallback =
        groups.find((g) => g.value === 'auto') ??
        groups.find((g) => g.value === 'default') ??
        groups[0]
      if (fallback) {
        updateSessionConfig({ group: fallback.value })
      }
    }
  }, [hydrated, groups, activeConfig.group, updateSessionConfig])

  const {
    runningSessionIds,
    sendMessage,
    regenerateMessage,
    editAndSubmitUserMessage,
    continueAfterToolSubmit,
    stopGeneration,
    stopAllGenerations,
  } = usePlaygroundRunner({ modelMetaMap })

  const isActiveGenerating = runningSessionIds.has(activeSession.id)
  const draftText = draftsBySession[activeSession.id] ?? ''

  const setDraftText = useCallback(
    (text: string) => {
      setDraftsBySession((prev) => {
        if (prev[activeSession.id] === text) return prev
        if (!text) {
          if (!(activeSession.id in prev)) return prev
          const next = { ...prev }
          delete next[activeSession.id]
          return next
        }
        return { ...prev, [activeSession.id]: text }
      })
    },
    [activeSession.id]
  )

  const handleDeleteSession = useCallback(
    (sessionId: string) => {
      stopGeneration(sessionId)
      deleteSession(sessionId)
      setDraftsBySession((prev) => {
        if (!(sessionId in prev)) return prev
        const next = { ...prev }
        delete next[sessionId]
        return next
      })
    },
    [stopGeneration, deleteSession]
  )

  const handleSaveEdit = useCallback(
    (messageId: string, content: string, resubmit: boolean) => {
      if (resubmit) {
        void editAndSubmitUserMessage(messageId, content, activeSession.id)
      } else {
        editMessageContent(activeSession.id, messageId, content)
      }
    },
    [activeSession.id, editAndSubmitUserMessage, editMessageContent]
  )

  const handleRemixImage = useCallback(
    (url: string) => {
      const att = url.startsWith('data:')
        ? {
            id: `remix-${Date.now()}`,
            kind: 'image' as const,
            name: 'reference-image.png',
            mimeType: 'image/png',
            size: Math.round((url.length * 3) / 4),
            dataUrl: url,
          }
        : createRemoteImageAttachment(url)
      enqueueComposerAttachment(att)
      toast.info(t('Attached image for editing'))
    },
    [enqueueComposerAttachment, t]
  )

  const handleSwitchToImageModel = useCallback(() => {
    if (capabilities.supportsImageGeneration) {
      return
    }
    const imageModels = models.filter(
      (m) => resolveModelCapabilities(m, m.model_name).supportsImageGeneration
    )
    if (imageModels.length === 0) {
      toast.info(t('No image-capable models are available in your account'))
      return
    }
    // Prefer Gemini native image model if available, otherwise open filtered picker
    const preferredNative = imageModels.find(
      (m) => resolveModelCapabilities(m, m.model_name).supportsNativeImageOutput
    )
    if (imageModels.length === 1 || preferredNative) {
      const chosen = preferredNative ?? imageModels[0]
      updateSessionConfig({ model: chosen.model_name })
      toast.success(
        t('Switched to image model: {{model}}', { model: chosen.model_name })
      )
      return
    }
    setModelPickerCategory('image')
    setModelPickerOpen(true)
  }, [capabilities.supportsImageGeneration, models, updateSessionConfig, t])

  const handleQuickCreateImage = useCallback(() => {
    handleSwitchToImageModel()
    setDraftText(
      t('A serene Japanese garden at golden hour, studio photography lighting')
    )
  }, [handleSwitchToImageModel, setDraftText, t])

  const ensureChatModelSelected = useCallback(() => {
    if (!capabilities.isDedicatedImageModel) return true
    const chatModel = models.find(
      (m) => !resolveModelCapabilities(m, m.model_name).isDedicatedImageModel
    )
    if (!chatModel) return false
    updateSessionConfig({ model: chatModel.model_name })
    return true
  }, [capabilities.isDedicatedImageModel, models, updateSessionConfig])

  const handleQuickWebResearch = useCallback(
    (prompt: string) => {
      if (!ensureChatModelSelected()) return
      updateSessionConfig((prev) => ({
        ...prev,
        tools: { ...prev.tools, webSearch: true },
      }))
      void sendMessage(prompt, [], activeSession.id)
    },
    [
      ensureChatModelSelected,
      updateSessionConfig,
      sendMessage,
      activeSession.id,
    ]
  )

  const handleQuickDeepThink = useCallback(
    (prompt: string) => {
      if (!ensureChatModelSelected()) return
      if (capabilities.supportsThinking) {
        updateSessionConfig((prev) => ({
          ...prev,
          thinking: { ...prev.thinking, mode: 'effort', effort: 'high' },
        }))
      }
      void sendMessage(prompt, [], activeSession.id)
    },
    [
      ensureChatModelSelected,
      capabilities.supportsThinking,
      updateSessionConfig,
      sendMessage,
      activeSession.id,
    ]
  )

  const declaredToolNames = useMemo(
    () =>
      activeConfig.tools.functions
        .filter((fn) => fn.enabled && fn.name.trim())
        .map((fn) => fn.name.trim()),
    [activeConfig.tools.functions]
  )

  return (
    <div className='bg-background flex size-full min-h-0 overflow-hidden'>
      <SessionSidebar
        runningSessionIds={runningSessionIds}
        onStopSession={stopGeneration}
        onStopAll={stopAllGenerations}
        onDeleteSession={handleDeleteSession}
      />

      <div className='flex min-w-0 flex-1 flex-col overflow-hidden'>
        <PlaygroundHeader
          models={models}
          groups={groups}
          config={activeConfig}
          hasMessages={activeSession.messages.length > 0}
          isGenerating={isActiveGenerating}
          runningCount={runningSessionIds.size}
          modelPickerOpen={modelPickerOpen}
          onModelPickerOpenChange={(open) => {
            setModelPickerOpen(open)
            if (!open) setModelPickerCategory('all')
          }}
          modelPickerCategory={modelPickerCategory}
          onModelPickerCategoryChange={setModelPickerCategory}
          onSelectModel={(modelName) =>
            updateSessionConfig({ model: modelName })
          }
          onSelectGroup={(group) => updateSessionConfig({ group })}
          onNewChat={() => createSession()}
        />

        <PlaygroundChat
          messages={activeSession.messages}
          modelMetaMap={modelMetaMap}
          declaredToolNames={declaredToolNames}
          capabilities={capabilities}
          isGenerating={isActiveGenerating}
          onRegenerate={(id) => void regenerateMessage(id, activeSession.id)}
          onSaveEdit={handleSaveEdit}
          onDelete={(id) => deleteMessage(activeSession.id, id)}
          onSelectVersion={(id, idx) =>
            setActiveVersion(activeSession.id, id, idx)
          }
          onRemixImage={handleRemixImage}
          onSubmitToolResult={(msgId, verId, toolCallId, result) =>
            submitToolCallResult(
              activeSession.id,
              msgId,
              verId,
              toolCallId,
              result
            )
          }
          onDismissToolCall={(msgId, verId, toolCallId) =>
            dismissToolCall(activeSession.id, msgId, verId, toolCallId)
          }
          onContinueToolCalls={(msgId) =>
            void continueAfterToolSubmit(msgId, activeSession.id)
          }
          onQuickPrompt={(prompt) => void sendMessage(prompt, [], activeSession.id)}
          onQuickCreateImage={handleQuickCreateImage}
          onQuickWebResearch={handleQuickWebResearch}
          onQuickDeepThink={handleQuickDeepThink}
        />

        <PlaygroundComposer
          sessionId={activeSession.id}
          config={activeConfig}
          capabilities={capabilities}
          isGenerating={isActiveGenerating}
          draftText={draftText}
          onDraftTextChange={setDraftText}
          onSend={(text, atts) => void sendMessage(text, atts, activeSession.id)}
          onStop={() => stopGeneration(activeSession.id)}
          onUpdateConfig={updateSessionConfig}
          onRequestImageModelSwitch={handleSwitchToImageModel}
        />
      </div>

      <StudioSettingsSheet
        config={activeConfig}
        groups={groups}
        modelMeta={activeModelMeta}
        capabilities={capabilities}
        onUpdateConfig={updateSessionConfig}
        onResetConfig={resetSessionConfig}
      />
    </div>
  )
}
