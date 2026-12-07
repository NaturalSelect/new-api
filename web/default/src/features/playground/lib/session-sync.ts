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
import type {
  RemotePlaygroundDeletedFolder,
  RemotePlaygroundDeletedSession,
  RemotePlaygroundFolderSummary,
  RemotePlaygroundSessionSummary,
} from '../api'
import { createDefaultSessionConfig, MESSAGE_STATUS } from '../constants'
import type { PlaygroundFolder, PlaygroundSession } from '../types'

export type SyncStatus = 'idle' | 'syncing' | 'synced' | 'error' | 'offline'

export function isSessionStreaming(session: PlaygroundSession): boolean {
  return session.messages.some((msg) =>
    msg.versions.some(
      (v) =>
        v.status === MESSAGE_STATUS.LOADING ||
        v.status === MESSAGE_STATUS.STREAMING
    )
  )
}

export function isUntouchedEmptySession(session: PlaygroundSession): boolean {
  return (
    session.messages.length === 0 &&
    !session.title.trim() &&
    !session.pinned &&
    !session.config.systemInstruction.trim()
  )
}

export function isSessionSyncable(session: PlaygroundSession): boolean {
  if (isSessionStreaming(session)) return false
  if (isUntouchedEmptySession(session)) return false
  return true
}

function buildPlaceholderSession(
  summary: RemotePlaygroundSessionSummary,
  existing?: PlaygroundSession
): PlaygroundSession {
  const baseConfig =
    existing?.config ??
    createDefaultSessionConfig({
      model: summary.model,
    })
  return {
    id: summary.id,
    title: summary.title,
    folderId: summary.folderId,
    pinned: summary.pinned,
    createdAt: summary.createdAt || existing?.createdAt || Date.now(),
    updatedAt: summary.updatedAt || existing?.updatedAt || Date.now(),
    config: summary.model
      ? { ...baseConfig, model: summary.model }
      : baseConfig,
    messages: existing?.messages ?? [],
  }
}

export interface ReconcileRemoteStateParams {
  localSessions: PlaygroundSession[]
  localFolders?: PlaygroundFolder[]
  activeSessionId: string
  dirtySessionIds: Record<string, true>
  pendingDeleteIds: Record<string, number>
  dirtyFolderIds?: Record<string, true>
  pendingDeleteFolderIds?: Record<string, number>
  existingUnloadedIds: Record<string, true>
  remoteSummaries: RemotePlaygroundSessionSummary[]
  remoteDeleted: RemotePlaygroundDeletedSession[]
  remoteFolders?: RemotePlaygroundFolderSummary[]
  remoteDeletedFolders?: RemotePlaygroundDeletedFolder[]
}

export interface ReconcileRemoteStateResult {
  sessions: PlaygroundSession[]
  folders: PlaygroundFolder[]
  activeSessionId: string
  unloadedSessionIds: Record<string, true>
  dirtySessionIds: Record<string, true>
  pendingDeleteIds: Record<string, number>
  dirtyFolderIds: Record<string, true>
  pendingDeleteFolderIds: Record<string, number>
  uploadIds: string[]
  deleteIds: string[]
  uploadFolderIds: string[]
  deleteFolderIds: string[]
}

export function reconcileRemoteState({
  localSessions,
  localFolders = [],
  activeSessionId,
  dirtySessionIds,
  pendingDeleteIds,
  dirtyFolderIds = {},
  pendingDeleteFolderIds = {},
  existingUnloadedIds,
  remoteSummaries,
  remoteDeleted,
  remoteFolders = [],
  remoteDeletedFolders = [],
}: ReconcileRemoteStateParams): ReconcileRemoteStateResult {
  // 1. Reconcile folders with LWW + delete tombstones
  const remoteFolderById = new Map<string, RemotePlaygroundFolderSummary>()
  for (const folder of remoteFolders) {
    remoteFolderById.set(folder.id, folder)
  }

  const remoteDeletedFolderById = new Map<
    string,
    RemotePlaygroundDeletedFolder
  >()
  for (const tombstone of remoteDeletedFolders) {
    remoteDeletedFolderById.set(tombstone.id, tombstone)
  }

  const nextPendingDeleteFolders: Record<string, number> = {}
  const deleteFolderIds: string[] = []
  const deleteFolderIdSet = new Set<string>()

  for (const [id, deletedAt] of Object.entries(pendingDeleteFolderIds)) {
    const remote = remoteFolderById.get(id)
    if (!remote || remoteDeletedFolderById.has(id)) {
      continue
    }
    if (remote.updatedAt > deletedAt) {
      continue
    }
    nextPendingDeleteFolders[id] = deletedAt
    deleteFolderIds.push(id)
    deleteFolderIdSet.add(id)
  }

  const nextDirtyFolders: Record<string, true> = {}
  const mergedFolders = new Map<string, PlaygroundFolder>()

  for (const local of localFolders) {
    if (deleteFolderIdSet.has(local.id)) {
      continue
    }
    const tombstone = remoteDeletedFolderById.get(local.id)
    if (tombstone && tombstone.deletedAt >= local.updatedAt) {
      continue
    }
    mergedFolders.set(local.id, local)
    if (dirtyFolderIds[local.id]) {
      nextDirtyFolders[local.id] = true
    }
  }

  const uploadFolderIdSet = new Set<string>()

  for (const remote of remoteFolders) {
    if (deleteFolderIdSet.has(remote.id)) {
      continue
    }
    const local = mergedFolders.get(remote.id)
    if (!local || remote.updatedAt > local.updatedAt) {
      mergedFolders.set(remote.id, {
        id: remote.id,
        name: remote.name,
        createdAt: remote.createdAt || local?.createdAt || Date.now(),
        updatedAt: remote.updatedAt || local?.updatedAt || Date.now(),
      })
      delete nextDirtyFolders[remote.id]
    } else if (remote.updatedAt === local.updatedAt) {
      delete nextDirtyFolders[remote.id]
    } else {
      nextDirtyFolders[remote.id] = true
      uploadFolderIdSet.add(remote.id)
    }
  }

  for (const id of mergedFolders.keys()) {
    if (!remoteFolderById.has(id) || nextDirtyFolders[id]) {
      nextDirtyFolders[id] = true
      uploadFolderIdSet.add(id)
    }
  }

  const sortedFolders = Array.from(mergedFolders.values()).sort(
    (a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id)
  )
  const validFolderIds = new Set(sortedFolders.map((f) => f.id))

  // 2. Reconcile sessions with LWW + delete tombstones
  const remoteById = new Map<string, RemotePlaygroundSessionSummary>()
  for (const summary of remoteSummaries) {
    remoteById.set(summary.id, summary)
  }

  const remoteDeletedById = new Map<string, RemotePlaygroundDeletedSession>()
  for (const tombstone of remoteDeleted) {
    remoteDeletedById.set(tombstone.id, tombstone)
  }

  const nextPendingDeletes: Record<string, number> = {}
  const deleteIds: string[] = []
  const deleteIdSet = new Set<string>()

  for (const [id, deletedAt] of Object.entries(pendingDeleteIds)) {
    const remote = remoteById.get(id)
    if (!remote || remoteDeletedById.has(id)) {
      continue
    }
    if (remote.updatedAt > deletedAt) {
      continue
    }
    nextPendingDeletes[id] = deletedAt
    deleteIds.push(id)
    deleteIdSet.add(id)
  }

  const nextDirty: Record<string, true> = {}
  const nextUnloaded: Record<string, true> = {}
  const merged = new Map<string, PlaygroundSession>()

  for (const local of localSessions) {
    if (deleteIdSet.has(local.id)) {
      continue
    }
    const tombstone = remoteDeletedById.get(local.id)
    if (
      tombstone &&
      tombstone.deletedAt >= local.updatedAt &&
      !isSessionStreaming(local)
    ) {
      continue
    }
    merged.set(local.id, local)
    if (dirtySessionIds[local.id]) {
      nextDirty[local.id] = true
    }
    if (existingUnloadedIds[local.id]) {
      nextUnloaded[local.id] = true
    }
  }

  const uploadIdSet = new Set<string>()

  for (const summary of remoteSummaries) {
    if (deleteIdSet.has(summary.id)) {
      continue
    }
    const local = merged.get(summary.id)
    if (!local) {
      merged.set(summary.id, buildPlaceholderSession(summary))
      nextUnloaded[summary.id] = true
      delete nextDirty[summary.id]
      continue
    }
    if (isSessionStreaming(local)) {
      continue
    }
    if (summary.updatedAt > local.updatedAt) {
      merged.set(summary.id, buildPlaceholderSession(summary, local))
      nextUnloaded[summary.id] = true
      delete nextDirty[summary.id]
    } else if (summary.updatedAt === local.updatedAt) {
      delete nextDirty[summary.id]
    } else if (!nextUnloaded[summary.id] && isSessionSyncable(local)) {
      nextDirty[summary.id] = true
      uploadIdSet.add(summary.id)
    }
  }

  // NOTE: Clear dangling folder references after folder reconciliation so sessions never point to deleted folders.
  for (const [id, session] of merged.entries()) {
    if (session.folderId && !validFolderIds.has(session.folderId)) {
      const cleaned: PlaygroundSession = { ...session, folderId: null }
      merged.set(id, cleaned)
      const remoteSummary = remoteById.get(id)
      if (
        remoteSummary?.folderId &&
        !nextUnloaded[id] &&
        isSessionSyncable(cleaned)
      ) {
        nextDirty[id] = true
        uploadIdSet.add(id)
      }
    }
  }

  for (const [id, session] of merged.entries()) {
    if (!remoteById.has(id)) {
      if (!nextUnloaded[id] && isSessionSyncable(session)) {
        nextDirty[id] = true
        uploadIdSet.add(id)
      }
    } else if (
      nextDirty[id] &&
      !nextUnloaded[id] &&
      isSessionSyncable(session)
    ) {
      uploadIdSet.add(id)
    }
  }

  // NOTE: Drop the auto-created blank session on a fresh device once remote chats arrive, unless placed in a folder.
  if (
    localSessions.length === 1 &&
    !localSessions[0].folderId &&
    isUntouchedEmptySession(localSessions[0]) &&
    remoteSummaries.length > 0 &&
    merged.size > 1
  ) {
    const blankId = localSessions[0].id
    merged.delete(blankId)
    delete nextDirty[blankId]
    delete nextUnloaded[blankId]
    uploadIdSet.delete(blankId)
  }

  const sortedSessions = Array.from(merged.values()).sort(
    (a, b) => b.updatedAt - a.updatedAt
  )

  const nextActiveSessionId = sortedSessions.some(
    (s) => s.id === activeSessionId
  )
    ? activeSessionId
    : (sortedSessions[0]?.id ?? activeSessionId)

  return {
    sessions: sortedSessions,
    folders: sortedFolders,
    activeSessionId: nextActiveSessionId,
    unloadedSessionIds: nextUnloaded,
    dirtySessionIds: nextDirty,
    pendingDeleteIds: nextPendingDeletes,
    dirtyFolderIds: nextDirtyFolders,
    pendingDeleteFolderIds: nextPendingDeleteFolders,
    uploadIds: Array.from(uploadIdSet),
    deleteIds,
    uploadFolderIds: Array.from(uploadFolderIdSet),
    deleteFolderIds,
  }
}

export async function runWithConcurrency<T>(
  items: readonly T[],
  concurrency: number,
  worker: (item: T) => Promise<void>
): Promise<void> {
  if (items.length === 0) return
  let nextIndex = 0
  const workerCount = Math.min(Math.max(1, concurrency), items.length)
  await Promise.all(
    Array.from({ length: workerCount }, async () => {
      while (nextIndex < items.length) {
        const current = items[nextIndex]
        nextIndex += 1
        await worker(current)
      }
    })
  )
}
