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
import { z } from 'zod'
import {
  createDefaultSessionConfig,
  LEGACY_STORAGE_KEYS,
  MESSAGE_STATUS,
} from '../constants'
import type {
  MessageVersion,
  PlaygroundMessage,
  PlaygroundSession,
  SessionConfig,
} from '../types'

const IDB_NAME = 'new_api_playground_v2'
const IDB_STORE = 'kv'
const IDB_VERSION = 1
const KEY_STATE = 'playground_state_v2'
const FALLBACK_LS_KEY = 'playground_state_v2_fallback'

export interface PersistedPlaygroundState {
  version: 2
  activeSessionId: string | null
  sessions: PlaygroundSession[]
}

function openDatabase(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') {
    return Promise.resolve(null)
  }
  return new Promise((resolve) => {
    try {
      const request = indexedDB.open(IDB_NAME, IDB_VERSION)
      request.onupgradeneeded = () => {
        const db = request.result
        if (!db.objectStoreNames.contains(IDB_STORE)) {
          db.createObjectStore(IDB_STORE)
        }
      }
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
}

async function idbGet<T>(key: string): Promise<T | null> {
  const db = await openDatabase()
  if (!db) {
    try {
      const raw = localStorage.getItem(FALLBACK_LS_KEY)
      return raw ? (JSON.parse(raw) as T) : null
    } catch {
      return null
    }
  }
  return new Promise((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readonly')
      const store = tx.objectStore(IDB_STORE)
      const req = store.get(key)
      req.onsuccess = () => resolve((req.result as T | undefined) ?? null)
      req.onerror = () => resolve(null)
    } catch {
      resolve(null)
    }
  })
}

async function idbSet<T>(key: string, value: T): Promise<void> {
  const db = await openDatabase()
  if (!db) {
    localStorage.setItem(FALLBACK_LS_KEY, JSON.stringify(value))
    return
  }
  return new Promise((resolve, reject) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite')
      const store = tx.objectStore(IDB_STORE)
      const req = store.put(value, key)
      req.onsuccess = () => resolve()
      req.onerror = () => reject(req.error ?? new Error('IndexedDB write failed'))
    } catch (err) {
      reject(err)
    }
  })
}

export function sanitizeMessagesOnLoad(
  messages: PlaygroundMessage[]
): PlaygroundMessage[] {
  return messages.map((msg) => {
    const versions: MessageVersion[] = (msg.versions ?? []).map((v) => {
      const isPending =
        v.status === MESSAGE_STATUS.LOADING ||
        v.status === MESSAGE_STATUS.STREAMING
      if (!isPending) return v

      const hasOutput = Boolean(
        v.content ||
          v.reasoning?.content ||
          (v.generatedImages && v.generatedImages.length > 0) ||
          (v.toolCalls && v.toolCalls.length > 0)
      )
      return {
        ...v,
        status: hasOutput ? MESSAGE_STATUS.COMPLETE : MESSAGE_STATUS.ERROR,
        content: hasOutput ? v.content : 'Generation was interrupted',
      }
    })

    const safeIndex = Math.min(
      Math.max(0, msg.activeVersionIndex ?? 0),
      Math.max(0, versions.length - 1)
    )

    return {
      ...msg,
      versions,
      activeVersionIndex: safeIndex,
    }
  })
}

function normalizeSessionConfig(
  partial?: Partial<SessionConfig> | null
): SessionConfig {
  const base = createDefaultSessionConfig()
  if (!partial) return base
  return {
    ...base,
    ...partial,
    parameterEnabled: {
      ...base.parameterEnabled,
      ...(partial.parameterEnabled ?? {}),
    },
    thinking: {
      ...base.thinking,
      ...(partial.thinking ?? {}),
    },
    tools: {
      ...base.tools,
      ...(partial.tools ?? {}),
      functions: Array.isArray(partial.tools?.functions)
        ? partial.tools.functions
        : base.tools.functions,
    },
    structuredOutput: {
      ...base.structuredOutput,
      ...(partial.structuredOutput ?? {}),
    },
    imageConfig: {
      ...base.imageConfig,
      ...(partial.imageConfig ?? {}),
    },
    stopSequences: Array.isArray(partial.stopSequences)
      ? partial.stopSequences
      : base.stopSequences,
  }
}

interface LegacyMessage {
  key?: string
  from?: 'user' | 'assistant' | 'system'
  versions?: Array<{ id?: string; content?: string }>
  sources?: Array<{ href: string; title: string }>
  reasoning?: { content: string; duration: number }
  status?: 'loading' | 'streaming' | 'complete' | 'error'
  errorCode?: string | null
}

function migrateLegacyLocalStorage(): PlaygroundSession | null {
  try {
    const rawMessages = localStorage.getItem(LEGACY_STORAGE_KEYS.MESSAGES)
    const rawConfig = localStorage.getItem(LEGACY_STORAGE_KEYS.CONFIG)
    const rawParamEnabled = localStorage.getItem(
      LEGACY_STORAGE_KEYS.PARAMETER_ENABLED
    )

    if (!rawMessages && !rawConfig) {
      return null
    }

    const legacyConfig = rawConfig ? JSON.parse(rawConfig) : {}
    const legacyParamEnabled = rawParamEnabled
      ? JSON.parse(rawParamEnabled)
      : {}
    const legacyMessages: LegacyMessage[] = rawMessages
      ? JSON.parse(rawMessages)
      : []

    const config = normalizeSessionConfig({
      model: typeof legacyConfig.model === 'string' ? legacyConfig.model : '',
      group:
        typeof legacyConfig.group === 'string' ? legacyConfig.group : 'default',
      stream:
        typeof legacyConfig.stream === 'boolean' ? legacyConfig.stream : true,
      temperature:
        typeof legacyConfig.temperature === 'number'
          ? legacyConfig.temperature
          : 1.0,
      top_p: typeof legacyConfig.top_p === 'number' ? legacyConfig.top_p : 0.95,
      max_tokens:
        typeof legacyConfig.max_tokens === 'number'
          ? legacyConfig.max_tokens
          : 8192,
      frequency_penalty:
        typeof legacyConfig.frequency_penalty === 'number'
          ? legacyConfig.frequency_penalty
          : 0,
      presence_penalty:
        typeof legacyConfig.presence_penalty === 'number'
          ? legacyConfig.presence_penalty
          : 0,
      seed:
        typeof legacyConfig.seed === 'number' ? legacyConfig.seed : null,
      parameterEnabled: {
        ...createDefaultSessionConfig().parameterEnabled,
        ...legacyParamEnabled,
      },
    })

    const now = Date.now()
    const migratedMessages: PlaygroundMessage[] = Array.isArray(legacyMessages)
      ? legacyMessages
          .filter((m) => m && (m.from === 'user' || m.from === 'assistant'))
          .map((m, idx) => ({
            id: m.key || nanoid(),
            role: m.from as 'user' | 'assistant',
            createdAt: now - (legacyMessages.length - idx) * 1000,
            activeVersionIndex: 0,
            versions: (m.versions && m.versions.length > 0
              ? m.versions
              : [{ id: nanoid(), content: '' }]
            ).map((v) => ({
              id: v.id || nanoid(),
              content: v.content ?? '',
              reasoning: m.reasoning,
              sources: m.sources,
              status: m.status ?? MESSAGE_STATUS.COMPLETE,
              errorCode: m.errorCode ?? null,
              createdAt: now,
            })),
          }))
      : []

    const firstUser = migratedMessages.find((m) => m.role === 'user')
    const rawTitle = firstUser?.versions[0]?.content?.trim() ?? ''
    const title = rawTitle ? rawTitle.slice(0, 40) : ''

    return {
      id: nanoid(),
      title,
      pinned: false,
      createdAt: now,
      updatedAt: now,
      config,
      messages: sanitizeMessagesOnLoad(migratedMessages),
    }
  } catch {
    return null
  }
}

export async function loadPlaygroundState(): Promise<PersistedPlaygroundState | null> {
  const existing = await idbGet<PersistedPlaygroundState>(KEY_STATE)
  if (existing && Array.isArray(existing.sessions)) {
    const normalizedSessions = existing.sessions.map((s) => ({
      ...s,
      config: normalizeSessionConfig(s.config),
      messages: sanitizeMessagesOnLoad(s.messages ?? []),
    }))
    return {
      version: 2,
      activeSessionId: existing.activeSessionId,
      sessions: normalizedSessions,
    }
  }

  const migrated = migrateLegacyLocalStorage()
  if (migrated) {
    const state: PersistedPlaygroundState = {
      version: 2,
      activeSessionId: migrated.id,
      sessions: [migrated],
    }
    try {
      await savePlaygroundState(state)
    } catch {
      // Ignore storage error during initial migration
    }
    return state
  }

  return null
}

export async function savePlaygroundState(
  state: PersistedPlaygroundState
): Promise<void> {
  await idbSet(KEY_STATE, state)
}

const exportedSessionSchema = z.object({
  id: z.string().optional(),
  title: z.string().optional(),
  pinned: z.boolean().optional(),
  createdAt: z.number().optional(),
  updatedAt: z.number().optional(),
  config: z.record(z.string(), z.unknown()).optional(),
  messages: z.array(z.record(z.string(), z.unknown())).optional(),
})

const exportEnvelopeSchema = z.object({
  version: z.number().optional(),
  exportedAt: z.string().optional(),
  sessions: z.array(exportedSessionSchema),
})

export function exportSessionsJson(sessions: PlaygroundSession[]): string {
  return JSON.stringify(
    {
      version: 2,
      exportedAt: new Date().toISOString(),
      sessions,
    },
    null,
    2
  )
}

export function importSessionsJson(rawJson: string): PlaygroundSession[] {
  const parsed: unknown = JSON.parse(rawJson)
  const validated = exportEnvelopeSchema.parse(parsed)
  const now = Date.now()

  return validated.sessions.map((raw) => {
    const messages = Array.isArray(raw.messages)
      ? sanitizeMessagesOnLoad(raw.messages as unknown as PlaygroundMessage[])
      : []

    return {
      id: nanoid(),
      title: raw.title ?? '',
      pinned: Boolean(raw.pinned),
      createdAt: raw.createdAt ?? now,
      updatedAt: raw.updatedAt ?? now,
      config: normalizeSessionConfig(
        raw.config as Partial<SessionConfig> | undefined
      ),
      messages,
    }
  })
}
