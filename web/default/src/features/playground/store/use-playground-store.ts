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
import {
  deleteRemotePlaygroundFolder,
  deleteRemotePlaygroundSession,
  getRemotePlaygroundSession,
  listRemotePlaygroundSessions,
  upsertRemotePlaygroundFolder,
  upsertRemotePlaygroundSession,
} from '../api'
import { createDefaultSessionConfig, MESSAGE_STATUS } from '../constants'
import {
  loadPlaygroundState,
  savePlaygroundState,
} from '../lib/session-storage'
import {
  isSessionStreaming,
  isSessionSyncable,
  isUntouchedEmptySession,
  reconcileRemoteState,
  runWithConcurrency,
  type SyncStatus,
} from '../lib/session-sync'
import type {
  MessageVersion,
  PlaygroundAttachment,
  PlaygroundFolder,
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
  currentUserId: number | null
  sessions: PlaygroundSession[]
  folders: PlaygroundFolder[]
  collapsedFolderIds: Record<string, true>
  activeSessionId: string
  sidebarOpen: boolean
  studioSettingsOpen: boolean
  studioSettingsSection: StudioSettingsSection
  pendingComposerAttachments: PlaygroundAttachment[]
  draftsBySession: Record<string, string>
  attachmentsBySession: Record<string, PlaygroundAttachment[]>

  syncStatus: SyncStatus
  lastSyncedAt: number | null
  syncError: string | null
  unloadedSessionIds: Record<string, true>
  loadingSessionIds: Record<string, true>
  dirtySessionIds: Record<string, true>
  pendingDeleteIds: Record<string, number>
  dirtyFolderIds: Record<string, true>
  pendingDeleteFolderIds: Record<string, number>

  hydrateForUser: (userId: number | null) => Promise<void>
  syncWithServer: () => Promise<void>
  ensureSessionLoaded: (sessionId: string) => Promise<void>
  ensureAllSessionsLoaded: () => Promise<void>

  setSidebarOpen: (open: boolean) => void
  toggleSidebar: () => void
  openStudioSettings: (section?: StudioSettingsSection) => void
  setStudioSettingsOpen: (open: boolean) => void

  enqueueComposerAttachment: (attachment: PlaygroundAttachment) => void
  consumeComposerAttachments: () => PlaygroundAttachment[]
  setSessionDraft: (sessionId: string, text: string) => void
  setSessionAttachments: (
    sessionId: string,
    updater:
      | PlaygroundAttachment[]
      | ((prev: PlaygroundAttachment[]) => PlaygroundAttachment[])
  ) => void

  createSession: (
    overrides?: Partial<SessionConfig>,
    options?: { folderId?: string | null }
  ) => string
  selectSession: (sessionId: string) => void
  renameSession: (sessionId: string, title: string) => void
  togglePinSession: (sessionId: string) => void
  deleteSession: (sessionId: string) => void
  createFolder: (name: string) => PlaygroundFolder | null
  renameFolder: (folderId: string, name: string) => void
  deleteFolder: (folderId: string) => void
  toggleFolderCollapsed: (folderId: string) => void
  moveSessionToFolder: (sessionId: string, folderId: string | null) => void
  importSessions: (
    sessions: PlaygroundSession[],
    folders?: PlaygroundFolder[]
  ) => {
    importedCount: number
    skippedCount: number
    importedFoldersCount: number
  }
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
  configOverrides?: Partial<SessionConfig>,
  folderId: string | null = null
): PlaygroundSession {
  const now = Date.now()
  return {
    id: nanoid(),
    title: '',
    folderId,
    pinned: false,
    createdAt: now,
    updatedAt: now,
    config: createDefaultSessionConfig(configOverrides),
    messages: [],
  }
}

function isBrowserOffline(): boolean {
  return typeof navigator !== 'undefined' && navigator.onLine === false
}

function removeKey<T>(
  record: Record<string, T>,
  key: string
): Record<string, T> {
  if (!(key in record)) return record
  const next = { ...record }
  delete next[key]
  return next
}

function dirtyIdsToRecord(ids?: string[]): Record<string, true> {
  const out: Record<string, true> = {}
  if (!ids) return out
  for (const id of ids) {
    out[id] = true
  }
  return out
}

let persistTimer: ReturnType<typeof setTimeout> | null = null
let quotaToastShown = false
let hydratedUserKey: number | null | undefined = undefined
let activeAccountEpoch = 0
let syncInFlightPromise: Promise<void> | null = null
let syncQueued = false
const remotePushTimers = new Map<string, ReturnType<typeof setTimeout>>()
const remoteFolderPushTimers = new Map<string, ReturnType<typeof setTimeout>>()
const inFlightSessionLoads = new Map<string, Promise<void>>()
const inFlightSessionPushes = new Map<string, Promise<boolean>>()
const inFlightFolderPushes = new Map<string, Promise<boolean>>()

function clearAllSyncTimers() {
  if (persistTimer) {
    clearTimeout(persistTimer)
    persistTimer = null
  }
  for (const timer of remotePushTimers.values()) {
    clearTimeout(timer)
  }
  remotePushTimers.clear()
  for (const timer of remoteFolderPushTimers.values()) {
    clearTimeout(timer)
  }
  remoteFolderPushTimers.clear()
  inFlightSessionLoads.clear()
  inFlightSessionPushes.clear()
  inFlightFolderPushes.clear()
  syncInFlightPromise = null
  syncQueued = false
}

function schedulePersist(getState: () => PlaygroundStoreState) {
  if (persistTimer) {
    clearTimeout(persistTimer)
  }
  const epoch = activeAccountEpoch
  persistTimer = setTimeout(() => {
    if (epoch !== activeAccountEpoch) return
    const {
      currentUserId,
      sessions,
      folders,
      collapsedFolderIds,
      activeSessionId,
      unloadedSessionIds,
      dirtySessionIds,
      pendingDeleteIds,
      dirtyFolderIds,
      pendingDeleteFolderIds,
      hydrated,
    } = getState()
    if (!hydrated) return
    savePlaygroundState(currentUserId, {
      version: 2,
      activeSessionId,
      sessions,
      folders,
      collapsedFolderIds: Object.keys(collapsedFolderIds),
      unloadedSessionIds: Object.keys(unloadedSessionIds),
      dirtySessionIds: Object.keys(dirtySessionIds),
      pendingDeleteIds,
      dirtyFolderIds: Object.keys(dirtyFolderIds),
      pendingDeleteFolderIds,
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

export const usePlaygroundStore = create<PlaygroundStoreState>()((set, get) => {
  const removeLocalSessionSafely = (sessionId: string) => {
    set((s) => {
      const remaining = s.sessions.filter((session) => session.id !== sessionId)
      const nextUnloaded = removeKey(s.unloadedSessionIds, sessionId)
      const nextLoading = removeKey(s.loadingSessionIds, sessionId)
      const nextDirty = removeKey(s.dirtySessionIds, sessionId)
      const nextDrafts = removeKey(s.draftsBySession, sessionId)
      const nextAttachments = removeKey(s.attachmentsBySession, sessionId)
      if (remaining.length === 0) {
        const deleted = s.sessions.find((session) => session.id === sessionId)
        const fresh = createEmptySession({
          model: deleted?.config.model ?? '',
          group: deleted?.config.group ?? 'default',
        })
        return {
          sessions: [fresh],
          activeSessionId: fresh.id,
          unloadedSessionIds: nextUnloaded,
          loadingSessionIds: nextLoading,
          dirtySessionIds: nextDirty,
          draftsBySession: nextDrafts,
          attachmentsBySession: nextAttachments,
        }
      }
      const nextActive =
        s.activeSessionId === sessionId ? remaining[0].id : s.activeSessionId
      return {
        sessions: remaining,
        activeSessionId: nextActive,
        unloadedSessionIds: nextUnloaded,
        loadingSessionIds: nextLoading,
        dirtySessionIds: nextDirty,
        draftsBySession: nextDrafts,
        attachmentsBySession: nextAttachments,
      }
    })
    schedulePersist(get)
  }

  const pushSessionNow = async (
    sessionId: string,
    epoch: number
  ): Promise<boolean> => {
    const pendingTimer = remotePushTimers.get(sessionId)
    if (pendingTimer) {
      clearTimeout(pendingTimer)
      remotePushTimers.delete(sessionId)
    }

    while (inFlightSessionPushes.has(sessionId)) {
      const prevOk = await inFlightSessionPushes.get(sessionId)!
      if (epoch !== activeAccountEpoch) return true
      if (!get().dirtySessionIds[sessionId]) {
        return prevOk
      }
    }

    const state = get()
    if (epoch !== activeAccountEpoch || state.currentUserId == null) {
      return true
    }
    if (state.unloadedSessionIds[sessionId]) {
      return true
    }
    const session = state.sessions.find((s) => s.id === sessionId)
    if (!session || !isSessionSyncable(session)) {
      return true
    }
    if (isBrowserOffline()) {
      set({ syncStatus: 'offline' })
      return false
    }

    const pushedUpdatedAt = session.updatedAt
    let task!: Promise<boolean>
    task = (async (): Promise<boolean> => {
      try {
        const res = await upsertRemotePlaygroundSession(session)
        if (epoch !== activeAccountEpoch) return true

        if (res.deleted) {
          const current = get().sessions.find((s) => s.id === sessionId)
          if (current && !isSessionStreaming(current)) {
            removeLocalSessionSafely(sessionId)
          }
          return true
        }

        if (!res.applied) {
          set((s) => ({
            dirtySessionIds: removeKey(s.dirtySessionIds, sessionId),
            unloadedSessionIds: { ...s.unloadedSessionIds, [sessionId]: true },
          }))
          schedulePersist(get)
          if (get().activeSessionId === sessionId) {
            void get().ensureSessionLoaded(sessionId)
          }
          return true
        }

        set((s) => {
          const latest = s.sessions.find((item) => item.id === sessionId)
          const nextDirty =
            !latest || latest.updatedAt <= pushedUpdatedAt
              ? removeKey(s.dirtySessionIds, sessionId)
              : s.dirtySessionIds
          const hasPendingWork =
            Object.keys(nextDirty).length > 0 ||
            Object.keys(s.pendingDeleteIds).length > 0 ||
            Object.keys(s.dirtyFolderIds).length > 0 ||
            Object.keys(s.pendingDeleteFolderIds).length > 0
          return {
            dirtySessionIds: nextDirty,
            lastSyncedAt: Date.now(),
            syncError: null,
            syncStatus: hasPendingWork ? s.syncStatus : 'synced',
          }
        })
        schedulePersist(get)
        return true
      } catch (err: unknown) {
        if (epoch !== activeAccountEpoch) return false
        const status = (err as { response?: { status?: number } })?.response
          ?.status
        const message =
          err instanceof Error ? err.message : 'Failed to sync conversation'
        // NOTE: Stop retrying oversized sessions (413) until the user modifies them again.
        set((s) => ({
          dirtySessionIds:
            status === 413
              ? removeKey(s.dirtySessionIds, sessionId)
              : s.dirtySessionIds,
          syncStatus: isBrowserOffline() ? 'offline' : 'error',
          syncError: message,
        }))
        if (status === 413) {
          schedulePersist(get)
        }
        return false
      } finally {
        if (inFlightSessionPushes.get(sessionId) === task) {
          inFlightSessionPushes.delete(sessionId)
        }
      }
    })()

    inFlightSessionPushes.set(sessionId, task)
    return task
  }

  const scheduleRemoteSessionPush = (sessionId: string, delayMs = 1200) => {
    const state = get()
    if (state.currentUserId == null) return
    if (state.unloadedSessionIds[sessionId]) return

    const session = state.sessions.find((s) => s.id === sessionId)
    if (!session || !isSessionSyncable(session)) return

    set((s) =>
      s.dirtySessionIds[sessionId]
        ? s
        : { dirtySessionIds: { ...s.dirtySessionIds, [sessionId]: true } }
    )
    schedulePersist(get)

    const prevTimer = remotePushTimers.get(sessionId)
    if (prevTimer) {
      clearTimeout(prevTimer)
    }

    const epoch = activeAccountEpoch
    const timer = setTimeout(() => {
      remotePushTimers.delete(sessionId)
      if (epoch !== activeAccountEpoch) return
      void pushSessionNow(sessionId, epoch)
    }, delayMs)
    remotePushTimers.set(sessionId, timer)
  }

  const pushFolderNow = async (
    folderId: string,
    epoch: number
  ): Promise<boolean> => {
    const pendingTimer = remoteFolderPushTimers.get(folderId)
    if (pendingTimer) {
      clearTimeout(pendingTimer)
      remoteFolderPushTimers.delete(folderId)
    }

    while (inFlightFolderPushes.has(folderId)) {
      const prevOk = await inFlightFolderPushes.get(folderId)!
      if (epoch !== activeAccountEpoch) return true
      if (!get().dirtyFolderIds[folderId]) {
        return prevOk
      }
    }

    const state = get()
    if (epoch !== activeAccountEpoch || state.currentUserId == null) {
      return true
    }
    const folder = state.folders.find((f) => f.id === folderId)
    if (!folder) {
      return true
    }
    if (isBrowserOffline()) {
      set({ syncStatus: 'offline' })
      return false
    }

    const pushedUpdatedAt = folder.updatedAt
    let task!: Promise<boolean>
    task = (async (): Promise<boolean> => {
      try {
        const res = await upsertRemotePlaygroundFolder(folder)
        if (epoch !== activeAccountEpoch) return true

        if (res.deleted) {
          set((s) => ({
            folders: s.folders.filter((f) => f.id !== folderId),
            sessions: s.sessions.map((session) =>
              session.folderId === folderId
                ? { ...session, folderId: null }
                : session
            ),
            collapsedFolderIds: removeKey(s.collapsedFolderIds, folderId),
            dirtyFolderIds: removeKey(s.dirtyFolderIds, folderId),
          }))
          schedulePersist(get)
          return true
        }

        if (!res.applied) {
          set((s) => ({
            dirtyFolderIds: removeKey(s.dirtyFolderIds, folderId),
          }))
          schedulePersist(get)
          void get().syncWithServer()
          return true
        }

        set((s) => {
          const latest = s.folders.find((item) => item.id === folderId)
          const nextDirtyFolders =
            !latest || latest.updatedAt <= pushedUpdatedAt
              ? removeKey(s.dirtyFolderIds, folderId)
              : s.dirtyFolderIds
          const hasPendingWork =
            Object.keys(s.dirtySessionIds).length > 0 ||
            Object.keys(s.pendingDeleteIds).length > 0 ||
            Object.keys(nextDirtyFolders).length > 0 ||
            Object.keys(s.pendingDeleteFolderIds).length > 0
          return {
            dirtyFolderIds: nextDirtyFolders,
            lastSyncedAt: Date.now(),
            syncError: null,
            syncStatus: hasPendingWork ? s.syncStatus : 'synced',
          }
        })
        schedulePersist(get)
        return true
      } catch (err: unknown) {
        if (epoch !== activeAccountEpoch) return false
        const message =
          err instanceof Error ? err.message : 'Failed to sync folder'
        set({
          syncStatus: isBrowserOffline() ? 'offline' : 'error',
          syncError: message,
        })
        return false
      } finally {
        if (inFlightFolderPushes.get(folderId) === task) {
          inFlightFolderPushes.delete(folderId)
        }
      }
    })()

    inFlightFolderPushes.set(folderId, task)
    return task
  }

  const scheduleRemoteFolderPush = (folderId: string, delayMs = 400) => {
    const state = get()
    if (state.currentUserId == null) return
    if (!state.folders.some((f) => f.id === folderId)) return

    set((s) =>
      s.dirtyFolderIds[folderId]
        ? s
        : { dirtyFolderIds: { ...s.dirtyFolderIds, [folderId]: true } }
    )
    schedulePersist(get)

    const prevTimer = remoteFolderPushTimers.get(folderId)
    if (prevTimer) {
      clearTimeout(prevTimer)
    }

    const epoch = activeAccountEpoch
    const timer = setTimeout(() => {
      remoteFolderPushTimers.delete(folderId)
      if (epoch !== activeAccountEpoch) return
      void pushFolderNow(folderId, epoch)
    }, delayMs)
    remoteFolderPushTimers.set(folderId, timer)
  }

  return {
    hydrated: false,
    currentUserId: null,
    sessions: [initialSession],
    folders: [],
    collapsedFolderIds: {},
    activeSessionId: initialSession.id,
    sidebarOpen: true,
    studioSettingsOpen: false,
    studioSettingsSection: 'general',
    pendingComposerAttachments: [],
    draftsBySession: {},
    attachmentsBySession: {},

    syncStatus: 'idle',
    lastSyncedAt: null,
    syncError: null,
    unloadedSessionIds: {},
    loadingSessionIds: {},
    dirtySessionIds: {},
    pendingDeleteIds: {},
    dirtyFolderIds: {},
    pendingDeleteFolderIds: {},

    hydrateForUser: async (userId) => {
      if (hydratedUserKey === userId && get().hydrated) {
        return
      }
      hydratedUserKey = userId
      activeAccountEpoch += 1
      const epoch = activeAccountEpoch
      clearAllSyncTimers()

      const fresh = createEmptySession()
      set({
        hydrated: false,
        currentUserId: userId,
        sessions: [fresh],
        folders: [],
        collapsedFolderIds: {},
        activeSessionId: fresh.id,
        pendingComposerAttachments: [],
        draftsBySession: {},
        attachmentsBySession: {},
        syncStatus: userId != null && isBrowserOffline() ? 'offline' : 'idle',
        lastSyncedAt: null,
        syncError: null,
        unloadedSessionIds: {},
        loadingSessionIds: {},
        dirtySessionIds: {},
        pendingDeleteIds: {},
        dirtyFolderIds: {},
        pendingDeleteFolderIds: {},
      })

      const loaded = await loadPlaygroundState(userId)
      if (epoch !== activeAccountEpoch) return

      if (loaded && loaded.sessions.length > 0) {
        const sessionIds = new Set(loaded.sessions.map((s) => s.id))
        const restoredFolders = loaded.folders ?? []
        const folderIdSet = new Set(restoredFolders.map((f) => f.id))
        const activeExists = loaded.sessions.some(
          (s) => s.id === loaded.activeSessionId
        )
        const restoredUnloaded = dirtyIdsToRecord(
          (loaded.unloadedSessionIds ?? []).filter((id) => sessionIds.has(id))
        )
        const restoredCollapsed = dirtyIdsToRecord(
          (loaded.collapsedFolderIds ?? []).filter((id) => folderIdSet.has(id))
        )
        const nextActiveId = activeExists
          ? (loaded.activeSessionId as string)
          : loaded.sessions[0].id
        set({
          hydrated: true,
          currentUserId: userId,
          sessions: loaded.sessions.map((s) =>
            s.folderId && !folderIdSet.has(s.folderId)
              ? { ...s, folderId: null }
              : s
          ),
          folders: restoredFolders,
          collapsedFolderIds: restoredCollapsed,
          activeSessionId: nextActiveId,
          unloadedSessionIds: restoredUnloaded,
          dirtySessionIds: dirtyIdsToRecord(loaded.dirtySessionIds),
          pendingDeleteIds: loaded.pendingDeleteIds ?? {},
          dirtyFolderIds: dirtyIdsToRecord(loaded.dirtyFolderIds),
          pendingDeleteFolderIds: loaded.pendingDeleteFolderIds ?? {},
        })
        if (userId != null && restoredUnloaded[nextActiveId]) {
          void get().ensureSessionLoaded(nextActiveId)
        }
      } else {
        set({ hydrated: true, currentUserId: userId })
        schedulePersist(get)
      }

      if (userId != null) {
        void get().syncWithServer()
      }
    },

    ensureSessionLoaded: async (sessionId) => {
      const state = get()
      if (state.currentUserId == null || !state.unloadedSessionIds[sessionId]) {
        return
      }
      const existingPromise = inFlightSessionLoads.get(sessionId)
      if (existingPromise) {
        await existingPromise
        return
      }

      const epoch = activeAccountEpoch
      const task = (async () => {
        set((s) => ({
          loadingSessionIds: { ...s.loadingSessionIds, [sessionId]: true },
        }))
        try {
          const detail = await getRemotePlaygroundSession(sessionId)
          if (epoch !== activeAccountEpoch) return

          if (!detail) {
            removeLocalSessionSafely(sessionId)
            return
          }

          let shouldPushMergedMeta = false
          set((s) => {
            const validFolderIds = new Set(s.folders.map((f) => f.id))
            const sanitizedDetail: PlaygroundSession =
              detail.folderId && !validFolderIds.has(detail.folderId)
                ? { ...detail, folderId: null }
                : detail
            const exists = s.sessions.some((item) => item.id === sessionId)
            const nextSessions = exists
              ? s.sessions.map((item) => {
                  if (item.id !== sessionId) return item
                  if (isSessionStreaming(item)) return item
                  // NOTE: Preserve local rename/pin/move edits made while this session was still unloaded.
                  if (item.updatedAt > sanitizedDetail.updatedAt) {
                    shouldPushMergedMeta = true
                    const mergedFolderId =
                      item.folderId && validFolderIds.has(item.folderId)
                        ? item.folderId
                        : null
                    return {
                      ...sanitizedDetail,
                      title: item.title,
                      folderId: mergedFolderId,
                      pinned: item.pinned,
                      updatedAt: item.updatedAt,
                    }
                  }
                  return sanitizedDetail
                })
              : [sanitizedDetail, ...s.sessions]

            return {
              sessions: nextSessions,
              unloadedSessionIds: removeKey(s.unloadedSessionIds, sessionId),
              loadingSessionIds: removeKey(s.loadingSessionIds, sessionId),
            }
          })
          schedulePersist(get)
          if (shouldPushMergedMeta) {
            scheduleRemoteSessionPush(sessionId, 300)
          }
        } catch (err: unknown) {
          if (epoch !== activeAccountEpoch) return
          const message =
            err instanceof Error ? err.message : 'Failed to load conversation'
          set((s) => ({
            loadingSessionIds: removeKey(s.loadingSessionIds, sessionId),
            syncStatus: isBrowserOffline() ? 'offline' : 'error',
            syncError: message,
          }))
        } finally {
          inFlightSessionLoads.delete(sessionId)
        }
      })()

      inFlightSessionLoads.set(sessionId, task)
      await task
    },

    ensureAllSessionsLoaded: async () => {
      const ids = Object.keys(get().unloadedSessionIds)
      if (ids.length === 0) return
      await runWithConcurrency(ids, 3, async (id) => {
        await get().ensureSessionLoaded(id)
      })
    },

    syncWithServer: async () => {
      const state = get()
      if (state.currentUserId == null || !state.hydrated) return
      if (isBrowserOffline()) {
        set({ syncStatus: 'offline' })
        return
      }
      if (syncInFlightPromise) {
        syncQueued = true
        await syncInFlightPromise
        return
      }

      const epoch = activeAccountEpoch
      const run = (async () => {
        set({ syncStatus: 'syncing', syncError: null })
        try {
          const remote = await listRemotePlaygroundSessions()
          if (epoch !== activeAccountEpoch) return

          const latest = get()
          const reconciled = reconcileRemoteState({
            localSessions: latest.sessions,
            localFolders: latest.folders,
            activeSessionId: latest.activeSessionId,
            dirtySessionIds: latest.dirtySessionIds,
            pendingDeleteIds: latest.pendingDeleteIds,
            dirtyFolderIds: latest.dirtyFolderIds,
            pendingDeleteFolderIds: latest.pendingDeleteFolderIds,
            existingUnloadedIds: latest.unloadedSessionIds,
            remoteSummaries: remote.sessions,
            remoteDeleted: remote.deleted,
            remoteFolders: remote.folders,
            remoteDeletedFolders: remote.deletedFolders,
          })

          let nextSessions = reconciled.sessions
          let nextActiveId = reconciled.activeSessionId
          if (nextSessions.length === 0) {
            const fallback = createEmptySession({
              model: latest.sessions[0]?.config.model ?? '',
              group: latest.sessions[0]?.config.group ?? 'default',
            })
            nextSessions = [fallback]
            nextActiveId = fallback.id
          }

          const folderIdSet = new Set(reconciled.folders.map((f) => f.id))
          const nextCollapsedFolders: Record<string, true> = {}
          for (const id of Object.keys(latest.collapsedFolderIds)) {
            if (folderIdSet.has(id)) {
              nextCollapsedFolders[id] = true
            }
          }

          set({
            sessions: nextSessions,
            folders: reconciled.folders,
            collapsedFolderIds: nextCollapsedFolders,
            activeSessionId: nextActiveId,
            unloadedSessionIds: reconciled.unloadedSessionIds,
            dirtySessionIds: reconciled.dirtySessionIds,
            pendingDeleteIds: reconciled.pendingDeleteIds,
            dirtyFolderIds: reconciled.dirtyFolderIds,
            pendingDeleteFolderIds: reconciled.pendingDeleteFolderIds,
          })
          schedulePersist(get)

          const activeLoadPromise = reconciled.unloadedSessionIds[nextActiveId]
            ? get().ensureSessionLoaded(nextActiveId)
            : Promise.resolve()

          let hadError = false
          let lastError: string | null = null

          // NOTE: Sync folder deletes and uploads before sessions so remote devices never see sessions pointing to unsynced folders.
          await runWithConcurrency(
            reconciled.deleteFolderIds,
            2,
            async (delFolderId) => {
              if (epoch !== activeAccountEpoch) return
              try {
                await deleteRemotePlaygroundFolder(delFolderId)
                if (epoch !== activeAccountEpoch) return
                set((s) => ({
                  pendingDeleteFolderIds: removeKey(
                    s.pendingDeleteFolderIds,
                    delFolderId
                  ),
                }))
                schedulePersist(get)
              } catch (err: unknown) {
                hadError = true
                lastError =
                  err instanceof Error
                    ? err.message
                    : 'Failed to delete synced folder'
              }
            }
          )

          await runWithConcurrency(
            reconciled.uploadFolderIds,
            2,
            async (uploadFolderId) => {
              if (epoch !== activeAccountEpoch) return
              const ok = await pushFolderNow(uploadFolderId, epoch)
              if (!ok) {
                hadError = true
                lastError = get().syncError ?? lastError
              }
            }
          )

          await runWithConcurrency(reconciled.deleteIds, 2, async (delId) => {
            if (epoch !== activeAccountEpoch) return
            try {
              await deleteRemotePlaygroundSession(delId)
              if (epoch !== activeAccountEpoch) return
              set((s) => ({
                pendingDeleteIds: removeKey(s.pendingDeleteIds, delId),
              }))
              schedulePersist(get)
            } catch (err: unknown) {
              hadError = true
              lastError =
                err instanceof Error
                  ? err.message
                  : 'Failed to delete synced conversation'
            }
          })

          await runWithConcurrency(reconciled.uploadIds, 2, async (uploadId) => {
            if (epoch !== activeAccountEpoch) return
            const ok = await pushSessionNow(uploadId, epoch)
            if (!ok) {
              hadError = true
              lastError = get().syncError ?? lastError
            }
          })

          await activeLoadPromise
          if (epoch !== activeAccountEpoch) return

          if (hadError) {
            set({
              syncStatus: isBrowserOffline() ? 'offline' : 'error',
              syncError: lastError ?? get().syncError,
            })
          } else {
            set({
              syncStatus: 'synced',
              lastSyncedAt: Date.now(),
              syncError: null,
            })
          }
        } catch (err: unknown) {
          if (epoch !== activeAccountEpoch) return
          const message =
            err instanceof Error ? err.message : 'Failed to sync conversations'
          set({
            syncStatus: isBrowserOffline() ? 'offline' : 'error',
            syncError: message,
          })
        } finally {
          if (epoch === activeAccountEpoch) {
            syncInFlightPromise = null
            if (syncQueued) {
              syncQueued = false
              void get().syncWithServer()
            }
          }
        }
      })()

      syncInFlightPromise = run
      await run
    },

    setSidebarOpen: (open) => set({ sidebarOpen: open }),
    toggleSidebar: () => set((s) => ({ sidebarOpen: !s.sidebarOpen })),

    openStudioSettings: (section = 'general') =>
      set({ studioSettingsOpen: true, studioSettingsSection: section }),
    setStudioSettingsOpen: (open) => set({ studioSettingsOpen: open }),

    enqueueComposerAttachment: (attachment) =>
      set((s) => ({
        pendingComposerAttachments: [
          ...s.pendingComposerAttachments,
          attachment,
        ],
      })),

    consumeComposerAttachments: () => {
      const items = get().pendingComposerAttachments
      if (items.length > 0) {
        set({ pendingComposerAttachments: [] })
      }
      return items
    },

    setSessionDraft: (sessionId, text) =>
      set((s) => {
        if (s.draftsBySession[sessionId] === text) return s
        if (!text) {
          if (!(sessionId in s.draftsBySession)) return s
          return { draftsBySession: removeKey(s.draftsBySession, sessionId) }
        }
        return {
          draftsBySession: { ...s.draftsBySession, [sessionId]: text },
        }
      }),

    setSessionAttachments: (sessionId, updater) =>
      set((s) => {
        const current = s.attachmentsBySession[sessionId] ?? []
        const next = typeof updater === 'function' ? updater(current) : updater
        if (next.length === 0) {
          if (!(sessionId in s.attachmentsBySession)) return s
          return {
            attachmentsBySession: removeKey(s.attachmentsBySession, sessionId),
          }
        }
        return {
          attachmentsBySession: {
            ...s.attachmentsBySession,
            [sessionId]: next,
          },
        }
      }),

    createSession: (overrides, options) => {
      const state = get()
      const current = state.sessions.find((s) => s.id === state.activeSessionId)
      const nextConfig: Partial<SessionConfig> = {
        model: current?.config.model ?? '',
        group: current?.config.group ?? 'default',
        ...overrides,
      }
      const targetFolderId =
        options?.folderId &&
        state.folders.some((f) => f.id === options.folderId)
          ? options.folderId
          : null
      const created = createEmptySession(nextConfig, targetFolderId)
      set((s) => ({
        sessions: [created, ...s.sessions],
        activeSessionId: created.id,
        collapsedFolderIds: targetFolderId
          ? removeKey(s.collapsedFolderIds, targetFolderId)
          : s.collapsedFolderIds,
      }))
      schedulePersist(get)
      return created.id
    },

    selectSession: (sessionId) => {
      set({ activeSessionId: sessionId })
      schedulePersist(get)
      if (get().unloadedSessionIds[sessionId]) {
        void get().ensureSessionLoaded(sessionId)
      }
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
      if (get().unloadedSessionIds[sessionId]) {
        void get().ensureSessionLoaded(sessionId)
      } else {
        scheduleRemoteSessionPush(sessionId)
      }
    },

    togglePinSession: (sessionId) => {
      set((s) => ({
        sessions: s.sessions.map((session) =>
          session.id === sessionId
            ? { ...session, pinned: !session.pinned, updatedAt: Date.now() }
            : session
        ),
      }))
      schedulePersist(get)
      if (get().unloadedSessionIds[sessionId]) {
        void get().ensureSessionLoaded(sessionId)
      } else {
        scheduleRemoteSessionPush(sessionId)
      }
    },

    deleteSession: (sessionId) => {
      const target = get().sessions.find((s) => s.id === sessionId)
      const wasUnloaded = Boolean(get().unloadedSessionIds[sessionId])
      const shouldSyncDelete =
        get().currentUserId != null &&
        (wasUnloaded || (target != null && !isUntouchedEmptySession(target)))

      const pendingTimer = remotePushTimers.get(sessionId)
      if (pendingTimer) {
        clearTimeout(pendingTimer)
        remotePushTimers.delete(sessionId)
      }

      const deletedAt = Date.now()
      removeLocalSessionSafely(sessionId)

      if (shouldSyncDelete) {
        set((s) => ({
          pendingDeleteIds: { ...s.pendingDeleteIds, [sessionId]: deletedAt },
        }))
        schedulePersist(get)

        if (!isBrowserOffline()) {
          const epoch = activeAccountEpoch
          void deleteRemotePlaygroundSession(sessionId)
            .then(() => {
              if (epoch !== activeAccountEpoch) return
              set((s) => ({
                pendingDeleteIds: removeKey(s.pendingDeleteIds, sessionId),
              }))
              schedulePersist(get)
            })
            .catch((err: unknown) => {
              if (epoch !== activeAccountEpoch) return
              const message =
                err instanceof Error
                  ? err.message
                  : 'Failed to delete synced conversation'
              set({
                syncStatus: isBrowserOffline() ? 'offline' : 'error',
                syncError: message,
              })
            })
        } else {
          set({ syncStatus: 'offline' })
        }
      }
    },

    createFolder: (name) => {
      const trimmed = name.trim().slice(0, 100)
      if (!trimmed) return null
      const now = Date.now()
      const folder: PlaygroundFolder = {
        id: nanoid(),
        name: trimmed,
        createdAt: now,
        updatedAt: now,
      }
      set((s) => ({
        folders: [...s.folders, folder],
      }))
      schedulePersist(get)
      scheduleRemoteFolderPush(folder.id, 300)
      return folder
    },

    renameFolder: (folderId, name) => {
      const trimmed = name.trim().slice(0, 100)
      if (!trimmed) return
      const existing = get().folders.find((f) => f.id === folderId)
      if (!existing || existing.name === trimmed) return
      set((s) => ({
        folders: s.folders.map((folder) =>
          folder.id === folderId
            ? { ...folder, name: trimmed, updatedAt: Date.now() }
            : folder
        ),
      }))
      schedulePersist(get)
      scheduleRemoteFolderPush(folderId, 300)
    },

    deleteFolder: (folderId) => {
      const exists = get().folders.some((f) => f.id === folderId)
      if (!exists) return

      const pendingTimer = remoteFolderPushTimers.get(folderId)
      if (pendingTimer) {
        clearTimeout(pendingTimer)
        remoteFolderPushTimers.delete(folderId)
      }

      const deletedAt = Date.now()
      const shouldSyncDelete = get().currentUserId != null

      set((s) => ({
        folders: s.folders.filter((f) => f.id !== folderId),
        collapsedFolderIds: removeKey(s.collapsedFolderIds, folderId),
        dirtyFolderIds: removeKey(s.dirtyFolderIds, folderId),
        sessions: s.sessions.map((session) =>
          session.folderId === folderId
            ? { ...session, folderId: null }
            : session
        ),
        pendingDeleteFolderIds: shouldSyncDelete
          ? { ...s.pendingDeleteFolderIds, [folderId]: deletedAt }
          : s.pendingDeleteFolderIds,
      }))
      schedulePersist(get)

      if (shouldSyncDelete) {
        if (!isBrowserOffline()) {
          const epoch = activeAccountEpoch
          void deleteRemotePlaygroundFolder(folderId)
            .then(() => {
              if (epoch !== activeAccountEpoch) return
              set((s) => ({
                pendingDeleteFolderIds: removeKey(
                  s.pendingDeleteFolderIds,
                  folderId
                ),
              }))
              schedulePersist(get)
            })
            .catch((err: unknown) => {
              if (epoch !== activeAccountEpoch) return
              const message =
                err instanceof Error
                  ? err.message
                  : 'Failed to delete synced folder'
              set({
                syncStatus: isBrowserOffline() ? 'offline' : 'error',
                syncError: message,
              })
            })
        } else {
          set({ syncStatus: 'offline' })
        }
      }
    },

    toggleFolderCollapsed: (folderId) => {
      set((s) => ({
        collapsedFolderIds: s.collapsedFolderIds[folderId]
          ? removeKey(s.collapsedFolderIds, folderId)
          : { ...s.collapsedFolderIds, [folderId]: true },
      }))
      schedulePersist(get)
    },

    moveSessionToFolder: (sessionId, folderId) => {
      const state = get()
      const session = state.sessions.find((s) => s.id === sessionId)
      if (!session) return
      const targetFolderId =
        folderId && state.folders.some((f) => f.id === folderId)
          ? folderId
          : null
      if ((session.folderId ?? null) === targetFolderId) return

      set((s) => ({
        sessions: s.sessions.map((item) =>
          item.id === sessionId
            ? { ...item, folderId: targetFolderId, updatedAt: Date.now() }
            : item
        ),
        collapsedFolderIds: targetFolderId
          ? removeKey(s.collapsedFolderIds, targetFolderId)
          : s.collapsedFolderIds,
      }))
      schedulePersist(get)
      if (get().unloadedSessionIds[sessionId]) {
        void get().ensureSessionLoaded(sessionId)
      } else {
        scheduleRemoteSessionPush(sessionId, 300)
      }
    },

    importSessions: (imported, importedFolders = []) => {
      if (imported.length === 0 && importedFolders.length === 0) {
        return { importedCount: 0, skippedCount: 0, importedFoldersCount: 0 }
      }
      let importedCount = 0
      let skippedCount = 0
      let importedFoldersCount = 0
      const foldersToPush: string[] = []
      const toPush: string[] = []
      set((s) => {
        const existingFoldersById = new Map(
          s.folders.map((folder) => [folder.id, folder])
        )
        const nextFolders = [...s.folders]
        const nextDirtyFolders = { ...s.dirtyFolderIds }

        for (const folder of importedFolders) {
          const existing = existingFoldersById.get(folder.id)
          if (existing) {
            if (folder.updatedAt > existing.updatedAt) {
              const idx = nextFolders.findIndex((f) => f.id === folder.id)
              if (idx !== -1) {
                nextFolders[idx] = folder
              }
              existingFoldersById.set(folder.id, folder)
              nextDirtyFolders[folder.id] = true
              foldersToPush.push(folder.id)
              importedFoldersCount += 1
            }
          } else {
            nextFolders.push(folder)
            existingFoldersById.set(folder.id, folder)
            nextDirtyFolders[folder.id] = true
            foldersToPush.push(folder.id)
            importedFoldersCount += 1
          }
        }

        const existingById = new Map(s.sessions.map((item) => [item.id, item]))
        const nextSessions = [...s.sessions]
        const nextDirty = { ...s.dirtySessionIds }
        const nextUnloaded = { ...s.unloadedSessionIds }
        let firstImportedId: string | null = null

        for (const rawItem of imported) {
          const validFolderId =
            rawItem.folderId && existingFoldersById.has(rawItem.folderId)
              ? rawItem.folderId
              : null
          const item: PlaygroundSession = {
            ...rawItem,
            folderId: validFolderId,
          }
          const existing = existingById.get(item.id)
          if (existing) {
            if (item.updatedAt > existing.updatedAt || nextUnloaded[item.id]) {
              const idx = nextSessions.findIndex((sItem) => sItem.id === item.id)
              if (idx !== -1) {
                nextSessions[idx] = item
              }
              delete nextUnloaded[item.id]
              if (isSessionSyncable(item)) {
                nextDirty[item.id] = true
                toPush.push(item.id)
              }
              importedCount += 1
              firstImportedId ??= item.id
            } else {
              skippedCount += 1
            }
          } else {
            nextSessions.unshift(item)
            existingById.set(item.id, item)
            if (isSessionSyncable(item)) {
              nextDirty[item.id] = true
              toPush.push(item.id)
            }
            importedCount += 1
            firstImportedId ??= item.id
          }
        }

        return {
          sessions: nextSessions,
          folders: nextFolders,
          activeSessionId: firstImportedId ?? s.activeSessionId,
          unloadedSessionIds: nextUnloaded,
          dirtySessionIds: nextDirty,
          dirtyFolderIds: nextDirtyFolders,
        }
      })
      if (importedCount > 0 || importedFoldersCount > 0) {
        schedulePersist(get)
        for (const folderId of foldersToPush) {
          scheduleRemoteFolderPush(folderId, 300)
        }
        for (const id of toPush) {
          scheduleRemoteSessionPush(id, 600)
        }
      }
      return { importedCount, skippedCount, importedFoldersCount }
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
      scheduleRemoteSessionPush(activeId)
    },

    updateSessionConfig: (updater) => {
      const activeId = get().activeSessionId
      if (get().unloadedSessionIds[activeId]) return
      let shouldPush = false
      set((s) => ({
        sessions: s.sessions.map((session) => {
          if (session.id !== activeId) return session
          const nextConfig =
            typeof updater === 'function'
              ? updater(session.config)
              : { ...session.config, ...updater }
          const nextSession: PlaygroundSession = {
            ...session,
            config: nextConfig,
          }
          if (isSessionSyncable(nextSession)) {
            shouldPush = true
            return { ...nextSession, updatedAt: Date.now() }
          }
          return nextSession
        }),
      }))
      schedulePersist(get)
      if (shouldPush) {
        scheduleRemoteSessionPush(activeId)
      }
    },

    resetSessionConfig: () => {
      const activeId = get().activeSessionId
      if (get().unloadedSessionIds[activeId]) return
      let shouldPush = false
      set((s) => ({
        sessions: s.sessions.map((session) => {
          if (session.id !== activeId) return session
          const nextSession: PlaygroundSession = {
            ...session,
            config: createDefaultSessionConfig({
              model: session.config.model,
              group: session.config.group,
            }),
          }
          if (isSessionSyncable(nextSession)) {
            shouldPush = true
            return { ...nextSession, updatedAt: Date.now() }
          }
          return nextSession
        }),
      }))
      schedulePersist(get)
      if (shouldPush) {
        scheduleRemoteSessionPush(activeId)
      }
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
            updatedAt: Date.now(),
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
      scheduleRemoteSessionPush(sessionId)
    },

    updateVersion: (sessionId, messageId, versionId, updater) => {
      let found = false
      let finalized = false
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
                  // NOTE: Keep sidebar order stable and defer remote push until streaming finishes.
                  if (
                    next.status !== MESSAGE_STATUS.STREAMING &&
                    next.status !== MESSAGE_STATUS.LOADING
                  ) {
                    shouldTouchUpdatedAt = true
                    finalized = true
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
        if (finalized) {
          scheduleRemoteSessionPush(sessionId, 300)
        }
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
      scheduleRemoteSessionPush(sessionId)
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
      scheduleRemoteSessionPush(sessionId)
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
      scheduleRemoteSessionPush(sessionId)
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
      scheduleRemoteSessionPush(sessionId)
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
                      tc.id === toolCallId ? { ...tc, status: 'ignored' } : tc
                    ),
                  }
                }),
              }
            }),
          }
        }),
      }))
      schedulePersist(get)
      scheduleRemoteSessionPush(sessionId)
    },
  }
})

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
