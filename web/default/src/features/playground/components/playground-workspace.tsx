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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useAuthStore } from '@/stores/auth-store'
import { getPlaygroundModels, getUserGroups } from '../api'
import { usePlaygroundRunner } from '../hooks/use-playground-runner'
import { createRemoteImageAttachment } from '../lib/media-utils'
import {
  DEFAULT_IMAGE_MODEL_KEYWORDS,
  resolveEffectiveRequestMode,
  resolveModelCapabilities,
} from '../lib/model-capabilities'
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

  const userId = useAuthStore((s) => s.auth.user?.id ?? null)

  const hydrated = usePlaygroundStore((s) => s.hydrated)
  const hydrateForUser = usePlaygroundStore((s) => s.hydrateForUser)
  const syncWithServer = usePlaygroundStore((s) => s.syncWithServer)
  const unloadedSessionIds = usePlaygroundStore((s) => s.unloadedSessionIds)
  const loadingSessionIds = usePlaygroundStore((s) => s.loadingSessionIds)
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
  const draftsBySession = usePlaygroundStore((s) => s.draftsBySession)
  const setSessionDraft = usePlaygroundStore((s) => s.setSessionDraft)

  const [modelPickerOpen, setModelPickerOpen] = useState(false)
  const [modelPickerCategory, setModelPickerCategory] =
    useState<ModelCategoryFilter>('all')
  const prevUserIdRef = useRef<number | null | undefined>(undefined)

  const { data: modelsPayload } = useQuery({
    queryKey: ['playground', 'models-meta'],
    queryFn: getPlaygroundModels,
    staleTime: 60_000,
  })
  const models = modelsPayload?.models ?? []
  const imageModelKeywords =
    modelsPayload?.imageModelKeywords ?? DEFAULT_IMAGE_MODEL_KEYWORDS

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
  const isActiveSessionLoading = Boolean(
    loadingSessionIds[activeSession.id] || unloadedSessionIds[activeSession.id]
  )
  const activeModelMeta = modelMetaMap.get(activeConfig.model) ?? null
  const capabilities = useMemo(
    () =>
      resolveModelCapabilities(
        activeModelMeta,
        activeConfig.model,
        imageModelKeywords
      ),
    [activeModelMeta, activeConfig.model, imageModelKeywords]
  )
  const effectiveRequestMode = useMemo(
    () => resolveEffectiveRequestMode(capabilities, activeConfig.requestMode),
    [capabilities, activeConfig.requestMode]
  )

  // NOTE: Only pick a default model when empty so manually entered models are preserved even if absent from metadata.
  useEffect(() => {
    if (
      !hydrated ||
      isActiveSessionLoading ||
      models.length === 0 ||
      activeConfig.model.trim()
    ) {
      return
    }
    const preferred =
      models.find((m) => m.model_name.toLowerCase().includes('gemini-2.5')) ??
      models.find((m) => m.model_name.toLowerCase().includes('gemini')) ??
      models.find(
        (m) =>
          !resolveModelCapabilities(m, m.model_name, imageModelKeywords)
            .supportsImageApi
      ) ??
      models.find(
        (m) =>
          resolveModelCapabilities(m, m.model_name, imageModelKeywords)
            .supportsChat
      ) ??
      models[0]
    if (preferred) {
      updateSessionConfig({ model: preferred.model_name, requestMode: 'auto' })
    }
  }, [
    hydrated,
    isActiveSessionLoading,
    models,
    imageModelKeywords,
    activeConfig.model,
    updateSessionConfig,
  ])

  // Auto-heal group selection when available groups load
  useEffect(() => {
    if (!hydrated || isActiveSessionLoading || groups.length === 0) return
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
  }, [
    hydrated,
    isActiveSessionLoading,
    groups,
    activeConfig.group,
    updateSessionConfig,
  ])

  const {
    runningSessionIds,
    sendMessage,
    regenerateMessage,
    editAndSubmitUserMessage,
    continueAfterToolSubmit,
    stopGeneration,
    stopAllGenerations,
  } = usePlaygroundRunner({ modelMetaMap, imageModelKeywords })

  useEffect(() => {
    if (
      prevUserIdRef.current !== undefined &&
      prevUserIdRef.current !== userId
    ) {
      stopAllGenerations()
    }
    prevUserIdRef.current = userId
    void hydrateForUser(userId)
  }, [userId, hydrateForUser, stopAllGenerations])

  useEffect(() => {
    if (userId == null) return
    const handleOnline = () => {
      void syncWithServer()
    }
    const handleVisibilityChange = () => {
      if (document.visibilityState !== 'visible') return
      const lastSyncedAt = usePlaygroundStore.getState().lastSyncedAt
      if (!lastSyncedAt || Date.now() - lastSyncedAt >= 30_000) {
        void syncWithServer()
      }
    }
    window.addEventListener('online', handleOnline)
    document.addEventListener('visibilitychange', handleVisibilityChange)
    return () => {
      window.removeEventListener('online', handleOnline)
      document.removeEventListener('visibilitychange', handleVisibilityChange)
    }
  }, [userId, syncWithServer])

  const isActiveGenerating = runningSessionIds.has(activeSession.id)
  const draftText = draftsBySession[activeSession.id] ?? ''

  const setDraftText = useCallback(
    (text: string) => {
      setSessionDraft(activeSession.id, text)
    },
    [activeSession.id, setSessionDraft]
  )

  const handleDeleteSession = useCallback(
    (sessionId: string) => {
      stopGeneration(sessionId)
      deleteSession(sessionId)
    },
    [stopGeneration, deleteSession]
  )

  const handleRegenerate = useCallback(
    (messageId: string) => {
      void regenerateMessage(messageId, activeSession.id)
    },
    [activeSession.id, regenerateMessage]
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

  const handleDeleteMessage = useCallback(
    (messageId: string) => {
      deleteMessage(activeSession.id, messageId)
    },
    [activeSession.id, deleteMessage]
  )

  const handleSelectVersion = useCallback(
    (messageId: string, versionIndex: number) => {
      setActiveVersion(activeSession.id, messageId, versionIndex)
    },
    [activeSession.id, setActiveVersion]
  )

  const handleSubmitToolResult = useCallback(
    (
      messageId: string,
      versionId: string,
      toolCallId: string,
      result: string
    ) => {
      submitToolCallResult(
        activeSession.id,
        messageId,
        versionId,
        toolCallId,
        result
      )
    },
    [activeSession.id, submitToolCallResult]
  )

  const handleDismissToolCall = useCallback(
    (messageId: string, versionId: string, toolCallId: string) => {
      dismissToolCall(activeSession.id, messageId, versionId, toolCallId)
    },
    [activeSession.id, dismissToolCall]
  )

  const handleContinueToolCalls = useCallback(
    (messageId: string) => {
      void continueAfterToolSubmit(messageId, activeSession.id)
    },
    [activeSession.id, continueAfterToolSubmit]
  )

  const handleQuickPrompt = useCallback(
    (prompt: string) => {
      void sendMessage(prompt, [], activeSession.id)
    },
    [activeSession.id, sendMessage]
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
    if (capabilities.supportsDualMode && effectiveRequestMode !== 'image') {
      updateSessionConfig({ requestMode: 'image' })
      return
    }
    if (capabilities.supportsImageGeneration) {
      return
    }
    const imageModels = models.filter(
      (m) =>
        resolveModelCapabilities(m, m.model_name, imageModelKeywords)
          .supportsImageGeneration
    )
    if (imageModels.length === 0) {
      toast.info(t('No image-capable models are available in your account'))
      return
    }
    // Prefer Gemini native image model if available, otherwise open filtered picker
    const preferredNative = imageModels.find(
      (m) =>
        resolveModelCapabilities(m, m.model_name, imageModelKeywords)
          .supportsNativeImageOutput
    )
    if (imageModels.length === 1 || preferredNative) {
      const chosen = preferredNative ?? imageModels[0]
      const chosenCaps = resolveModelCapabilities(
        chosen,
        chosen.model_name,
        imageModelKeywords
      )
      updateSessionConfig({
        model: chosen.model_name,
        requestMode: chosenCaps.supportsDualMode ? 'image' : 'auto',
      })
      toast.success(
        t('Switched to image model: {{model}}', { model: chosen.model_name })
      )
      return
    }
    setModelPickerCategory('image')
    setModelPickerOpen(true)
  }, [
    capabilities.supportsDualMode,
    capabilities.supportsImageGeneration,
    effectiveRequestMode,
    models,
    imageModelKeywords,
    updateSessionConfig,
    t,
  ])

  const handleQuickCreateImage = useCallback(() => {
    handleSwitchToImageModel()
    setDraftText(
      t('A serene Japanese garden at golden hour, studio photography lighting')
    )
  }, [handleSwitchToImageModel, setDraftText, t])

  const ensureChatModelSelected = useCallback(() => {
    if (effectiveRequestMode === 'chat') return true
    if (capabilities.supportsChat) {
      updateSessionConfig({ requestMode: 'chat' })
      return true
    }
    const chatModel = models.find(
      (m) =>
        resolveModelCapabilities(m, m.model_name, imageModelKeywords)
          .supportsChat
    )
    if (!chatModel) return false
    const chatCaps = resolveModelCapabilities(
      chatModel,
      chatModel.model_name,
      imageModelKeywords
    )
    updateSessionConfig({
      model: chatModel.model_name,
      requestMode: chatCaps.supportsDualMode ? 'chat' : 'auto',
    })
    return true
  }, [
    effectiveRequestMode,
    capabilities.supportsChat,
    models,
    imageModelKeywords,
    updateSessionConfig,
  ])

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
          imageModelKeywords={imageModelKeywords}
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
          onSelectModel={(modelName, preferredMode) => {
            const trimmed = modelName.trim()
            if (trimmed) {
              updateSessionConfig({
                model: trimmed,
                requestMode: preferredMode ?? 'auto',
              })
            }
          }}
          onSelectGroup={(group) => updateSessionConfig({ group })}
          onNewChat={() => createSession()}
        />

        <PlaygroundChat
          sessionId={activeSession.id}
          messages={activeSession.messages}
          modelMetaMap={modelMetaMap}
          declaredToolNames={declaredToolNames}
          capabilities={capabilities}
          requestMode={effectiveRequestMode}
          isGenerating={isActiveGenerating}
          isLoadingSession={isActiveSessionLoading}
          onRegenerate={handleRegenerate}
          onSaveEdit={handleSaveEdit}
          onDelete={handleDeleteMessage}
          onSelectVersion={handleSelectVersion}
          onRemixImage={handleRemixImage}
          onSubmitToolResult={handleSubmitToolResult}
          onDismissToolCall={handleDismissToolCall}
          onContinueToolCalls={handleContinueToolCalls}
          onQuickPrompt={handleQuickPrompt}
          onQuickCreateImage={handleQuickCreateImage}
          onQuickWebResearch={handleQuickWebResearch}
          onQuickDeepThink={handleQuickDeepThink}
        />

        <PlaygroundComposer
          sessionId={activeSession.id}
          config={activeConfig}
          capabilities={capabilities}
          isGenerating={isActiveGenerating}
          isLoadingSession={isActiveSessionLoading}
          draftText={draftText}
          onDraftTextChange={setDraftText}
          onSend={(text, atts) => sendMessage(text, atts, activeSession.id)}
          onStop={() => stopGeneration(activeSession.id)}
          onUpdateConfig={updateSessionConfig}
          onRequestImageModelSwitch={handleSwitchToImageModel}
        />
      </div>

      <StudioSettingsSheet
        sessionId={activeSession.id}
        config={activeConfig}
        groups={groups}
        modelMeta={activeModelMeta}
        capabilities={capabilities}
        isGenerating={isActiveGenerating}
        onUpdateConfig={updateSessionConfig}
        onResetConfig={resetSessionConfig}
      />
    </div>
  )
}
