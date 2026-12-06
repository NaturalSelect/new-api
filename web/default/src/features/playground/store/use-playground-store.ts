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
import { nanoid } from 'nanoid'
import { toast } from 'sonner'
import { create } from 'zustand'
import { createDefaultSessionConfig, MESSAGE_STATUS } from '../constants'
import {
  loadPlaygroundState,
  savePlaygroundState,
} from '../lib/session-storage'
import type {
  MessageVersion,
  PlaygroundAttachment,
  PlaygroundMessage,
  PlaygroundSession,
  SessionConfig,
} from '../types'

export type StudioSettingsSection =
  | 'general'
  | 'system'
  | 'thinking'
  | 'tools'
  | 'image'
  | 'parameters'

interface PlaygroundStoreState {
  hydrated: boolean
  sessions: PlaygroundSession[]
  activeSessionId: string
  sidebarOpen: boolean
  studioSettingsOpen: boolean
  studioSettingsSection: StudioSettingsSection
  pendingComposerAttachments: PlaygroundAttachment[]

  hydrate: () => Promise<void>
  setSidebarOpen: (open: boolean) => void
  toggleSidebar: () => void
  openStudioSettings: (section?: StudioSettingsSection) => void
  setStudioSettingsOpen: (open: boolean) => void

  enqueueComposerAttachment: (attachment: PlaygroundAttachment) => void
  consumeComposerAttachments: () => PlaygroundAttachment[]

  createSession: (overrides?: Partial<SessionConfig>) => string
  selectSession: (sessionId: string) => void
  renameSession: (sessionId: string, title: string) => void
  togglePinSession: (sessionId: string) => void
  deleteSession: (sessionId: string) => void
  importSessions: (sessions: PlaygroundSession[]) => void
  clearActiveSessionMessages: () => void

  updateSessionConfig: (
    updater:
      | Partial<SessionConfig>
      | ((prev: SessionConfig) => SessionConfig)
  ) => void
  resetSessionConfig: () => void

  appendUserAndAssistantTurn: (params: {
    sessionId?: string
    userContent: string
    userAttachments?: PlaygroundAttachment[]
    model: string
  }) => {
    sessionId: string
    userMessageId: string
    assistantMessageId: string
    assistantVersionId: string
  }

  appendAssistantVersion: (
    sessionId: string,
    messageId: string,
    model: string
  ) => string | null

  appendAssistantPlaceholder: (
    sessionId: string,
    model: string,
    truncateToMessageId?: string
  ) => {
    assistantMessageId: string
    assistantVersionId: string
  } | null

  setActiveVersion: (
    sessionId: string,
    messageId: string,
    versionIndex: number
  ) => void

  updateVersion: (
    sessionId: string,
    messageId: string,
    versionId: string,
    updater: (prev: MessageVersion) => MessageVersion
  ) => void

  editMessageContent: (
    sessionId: string,
    messageId: string,
    content: string
  ) => void

  deleteMessage: (sessionId: string, messageId: string) => void
  truncateAfterMessage: (sessionId: string, messageId: string) => void

  submitToolCallResult: (
    sessionId: string,
    messageId: string,
    versionId: string,
    toolCallId: string,
    result: string
  ) => void

  dismissToolCall: (
    sessionId: string,
    messageId: string,
    versionId: string,
    toolCallId: string
  ) => void
}

function createEmptySession(
  configOverrides?: Partial<SessionConfig>
): PlaygroundSession {
  const now = Date.now()
  return {
    id: nanoid(),
    title: '',
    pinned: false,
    createdAt: now,
    updatedAt: now,
    config: createDefaultSessionConfig(configOverrides),
    messages: [],
  }
}

let persistTimer: ReturnType<typeof setTimeout> | null = null
let quotaToastShown = false

function schedulePersist(getState: () => PlaygroundStoreState) {
  if (persistTimer) {
    clearTimeout(persistTimer)
  }
  persistTimer = setTimeout(() => {
    const { sessions, activeSessionId, hydrated } = getState()
    if (!hydrated) return
    savePlaygroundState({
      version: 2,
      activeSessionId,
      sessions,
    }).catch((err: unknown) => {
      const name = err instanceof Error ? err.name : ''
      if (name === 'QuotaExceededError' && !quotaToastShown) {
        quotaToastShown = true
        toast.error(
          'Local browser storage is full. Please export or delete old conversations.'
        )
      }
    })
  }, 350)
}

function deriveAutoTitle(content: string, hasAttachments: boolean): string {
  const cleaned = content.replace(/\s+/g, ' ').trim()
  if (cleaned) {
    return cleaned.length > 48 ? `${cleaned.slice(0, 48)}…` : cleaned
  }
  return hasAttachments ? 'Multimodal conversation' : ''
}

const initialSession = createEmptySession()

export const usePlaygroundStore = create<PlaygroundStoreState>()((set, get) => ({
  hydrated: false,
  sessions: [initialSession],
  activeSessionId: initialSession.id,
  sidebarOpen: true,
  studioSettingsOpen: false,
  studioSettingsSection: 'general',
  pendingComposerAttachments: [],

  hydrate: async () => {
    if (get().hydrated) return
    const loaded = await loadPlaygroundState()
    if (loaded && loaded.sessions.length > 0) {
      const activeExists = loaded.sessions.some(
        (s) => s.id === loaded.activeSessionId
      )
      set({
        hydrated: true,
        sessions: loaded.sessions,
        activeSessionId: activeExists
          ? (loaded.activeSessionId as string)
          : loaded.sessions[0].id,
      })
    } else {
      set({ hydrated: true })
      schedulePersist(get)
    }
  },

  setSidebarOpen: (open) => set({ sidebarOpen: open }),
  toggleSidebar: () => set((s) => ({ sidebarOpen: !s.sidebarOpen })),

  openStudioSettings: (section = 'general') =>
    set({ studioSettingsOpen: true, studioSettingsSection: section }),
  setStudioSettingsOpen: (open) => set({ studioSettingsOpen: open }),

  enqueueComposerAttachment: (attachment) =>
    set((s) => ({
      pendingComposerAttachments: [...s.pendingComposerAttachments, attachment],
    })),

  consumeComposerAttachments: () => {
    const items = get().pendingComposerAttachments
    if (items.length > 0) {
      set({ pendingComposerAttachments: [] })
    }
    return items
  },

  createSession: (overrides) => {
    const current = get().sessions.find((s) => s.id === get().activeSessionId)
    const nextConfig: Partial<SessionConfig> = {
      model: current?.config.model ?? '',
      group: current?.config.group ?? 'default',
      ...overrides,
    }
    const created = createEmptySession(nextConfig)
    set((s) => ({
      sessions: [created, ...s.sessions],
      activeSessionId: created.id,
    }))
    schedulePersist(get)
    return created.id
  },

  selectSession: (sessionId) => {
    set({ activeSessionId: sessionId })
    schedulePersist(get)
  },

  renameSession: (sessionId, title) => {
    set((s) => ({
      sessions: s.sessions.map((session) =>
        session.id === sessionId
          ? { ...session, title: title.trim(), updatedAt: Date.now() }
          : session
      ),
    }))
    schedulePersist(get)
  },

  togglePinSession: (sessionId) => {
    set((s) => ({
      sessions: s.sessions.map((session) =>
        session.id === sessionId
          ? { ...session, pinned: !session.pinned }
          : session
      ),
    }))
    schedulePersist(get)
  },

  deleteSession: (sessionId) => {
    set((s) => {
      const remaining = s.sessions.filter((session) => session.id !== sessionId)
      if (remaining.length === 0) {
        const deleted = s.sessions.find((session) => session.id === sessionId)
        const fresh = createEmptySession({
          model: deleted?.config.model ?? '',
          group: deleted?.config.group ?? 'default',
        })
        return {
          sessions: [fresh],
          activeSessionId: fresh.id,
        }
      }
      const nextActive =
        s.activeSessionId === sessionId ? remaining[0].id : s.activeSessionId
      return {
        sessions: remaining,
        activeSessionId: nextActive,
      }
    })
    schedulePersist(get)
  },

  importSessions: (imported) => {
    if (imported.length === 0) return
    set((s) => ({
      sessions: [...imported, ...s.sessions],
      activeSessionId: imported[0].id,
    }))
    schedulePersist(get)
  },

  clearActiveSessionMessages: () => {
    const activeId = get().activeSessionId
    set((s) => ({
      sessions: s.sessions.map((session) =>
        session.id === activeId
          ? { ...session, title: '', messages: [], updatedAt: Date.now() }
          : session
      ),
    }))
    schedulePersist(get)
  },

  updateSessionConfig: (updater) => {
    const activeId = get().activeSessionId
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== activeId) return session
        const nextConfig =
          typeof updater === 'function'
            ? updater(session.config)
            : { ...session.config, ...updater }
        return {
          ...session,
          config: nextConfig,
        }
      }),
    }))
    schedulePersist(get)
  },

  resetSessionConfig: () => {
    const activeId = get().activeSessionId
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== activeId) return session
        return {
          ...session,
          config: createDefaultSessionConfig({
            model: session.config.model,
            group: session.config.group,
          }),
        }
      }),
    }))
    schedulePersist(get)
  },

  appendUserAndAssistantTurn: ({
    sessionId: targetSessionId,
    userContent,
    userAttachments,
    model,
  }) => {
    const sessionId = targetSessionId ?? get().activeSessionId
    const now = Date.now()
    const userMessageId = nanoid()
    const assistantMessageId = nanoid()
    const assistantVersionId = nanoid()

    const userMessage: PlaygroundMessage = {
      id: userMessageId,
      role: 'user',
      activeVersionIndex: 0,
      createdAt: now,
      versions: [
        {
          id: nanoid(),
          content: userContent,
          attachments:
            userAttachments && userAttachments.length > 0
              ? userAttachments
              : undefined,
          status: MESSAGE_STATUS.COMPLETE,
          createdAt: now,
        },
      ],
    }

    const assistantMessage: PlaygroundMessage = {
      id: assistantMessageId,
      role: 'assistant',
      activeVersionIndex: 0,
      createdAt: now + 1,
      versions: [
        {
          id: assistantVersionId,
          content: '',
          model,
          status: MESSAGE_STATUS.LOADING,
          createdAt: now + 1,
        },
      ],
    }

    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        const nextTitle =
          session.title ||
          deriveAutoTitle(userContent, Boolean(userAttachments?.length))
        return {
          ...session,
          title: nextTitle,
          updatedAt: now,
          messages: [...session.messages, userMessage, assistantMessage],
        }
      }),
    }))
    schedulePersist(get)

    return {
      sessionId,
      userMessageId,
      assistantMessageId,
      assistantVersionId,
    }
  },

  appendAssistantVersion: (sessionId, messageId, model) => {
    const versionId = nanoid()
    const now = Date.now()
    let found = false

    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          updatedAt: now,
          messages: session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            found = true
            const nextVersions: MessageVersion[] = [
              ...msg.versions,
              {
                id: versionId,
                content: '',
                model,
                status: MESSAGE_STATUS.LOADING,
                createdAt: now,
              },
            ]
            return {
              ...msg,
              versions: nextVersions,
              activeVersionIndex: nextVersions.length - 1,
            }
          }),
        }
      }),
    }))

    if (!found) return null
    schedulePersist(get)
    return versionId
  },

  appendAssistantPlaceholder: (sessionId, model, truncateToMessageId) => {
    const assistantMessageId = nanoid()
    const assistantVersionId = nanoid()
    const now = Date.now()
    let found = false

    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        let baseMessages = session.messages
        if (truncateToMessageId) {
          const idx = session.messages.findIndex(
            (m) => m.id === truncateToMessageId
          )
          if (idx === -1) return session
          baseMessages = session.messages.slice(0, idx + 1)
        }
        found = true
        return {
          ...session,
          updatedAt: now,
          messages: [
            ...baseMessages,
            {
              id: assistantMessageId,
              role: 'assistant',
              activeVersionIndex: 0,
              createdAt: now,
              versions: [
                {
                  id: assistantVersionId,
                  content: '',
                  model,
                  status: MESSAGE_STATUS.LOADING,
                  createdAt: now,
                },
              ],
            },
          ],
        }
      }),
    }))

    if (!found) return null
    schedulePersist(get)
    return { assistantMessageId, assistantVersionId }
  },

  setActiveVersion: (sessionId, messageId, versionIndex) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          messages: session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            const clamped = Math.min(
              Math.max(0, versionIndex),
              Math.max(0, msg.versions.length - 1)
            )
            return { ...msg, activeVersionIndex: clamped }
          }),
        }
      }),
    }))
    schedulePersist(get)
  },

  updateVersion: (sessionId, messageId, versionId, updater) => {
    let found = false
    set((s) => {
      if (!s.sessions.some((session) => session.id === sessionId)) {
        return s
      }
      found = true
      return {
        sessions: s.sessions.map((session) => {
          if (session.id !== sessionId) return session
          let shouldTouchUpdatedAt = false
          const nextMessages = session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            return {
              ...msg,
              versions: msg.versions.map((v) => {
                if (v.id !== versionId) return v
                const next = updater(v)
                // NOTE: Keep sidebar order stable while multiple sessions stream concurrently.
                if (next.status !== MESSAGE_STATUS.STREAMING) {
                  shouldTouchUpdatedAt = true
                }
                return next
              }),
            }
          })
          return {
            ...session,
            updatedAt: shouldTouchUpdatedAt ? Date.now() : session.updatedAt,
            messages: nextMessages,
          }
        }),
      }
    })
    if (found) {
      schedulePersist(get)
    }
  },

  editMessageContent: (sessionId, messageId, content) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          updatedAt: Date.now(),
          messages: session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            const idx = msg.activeVersionIndex
            return {
              ...msg,
              versions: msg.versions.map((v, i) =>
                i === idx ? { ...v, content } : v
              ),
            }
          }),
        }
      }),
    }))
    schedulePersist(get)
  },

  deleteMessage: (sessionId, messageId) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          updatedAt: Date.now(),
          messages: session.messages.filter((m) => m.id !== messageId),
        }
      }),
    }))
    schedulePersist(get)
  },

  truncateAfterMessage: (sessionId, messageId) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        const idx = session.messages.findIndex((m) => m.id === messageId)
        if (idx === -1) return session
        return {
          ...session,
          updatedAt: Date.now(),
          messages: session.messages.slice(0, idx + 1),
        }
      }),
    }))
    schedulePersist(get)
  },

  submitToolCallResult: (
    sessionId,
    messageId,
    versionId,
    toolCallId,
    result
  ) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          updatedAt: Date.now(),
          messages: session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            return {
              ...msg,
              versions: msg.versions.map((v) => {
                if (v.id !== versionId || !v.toolCalls) return v
                return {
                  ...v,
                  toolCalls: v.toolCalls.map((tc) =>
                    tc.id === toolCallId
                      ? { ...tc, status: 'submitted', result }
                      : tc
                  ),
                }
              }),
            }
          }),
        }
      }),
    }))
    schedulePersist(get)
  },

  dismissToolCall: (sessionId, messageId, versionId, toolCallId) => {
    set((s) => ({
      sessions: s.sessions.map((session) => {
        if (session.id !== sessionId) return session
        return {
          ...session,
          updatedAt: Date.now(),
          messages: session.messages.map((msg) => {
            if (msg.id !== messageId) return msg
            return {
              ...msg,
              versions: msg.versions.map((v) => {
                if (v.id !== versionId || !v.toolCalls) return v
                return {
                  ...v,
                  toolCalls: v.toolCalls.map((tc) =>
                    tc.id === toolCallId
                      ? { ...tc, status: 'ignored' }
                      : tc
                  ),
                }
              }),
            }
          }),
        }
      }),
    }))
    schedulePersist(get)
  },
}))

export function getActiveVersion(message: PlaygroundMessage): MessageVersion {
  return (
    message.versions[message.activeVersionIndex] ??
    message.versions[0] ?? {
      id: message.id,
      content: '',
      status: MESSAGE_STATUS.COMPLETE,
      createdAt: message.createdAt,
    }
  )
}
