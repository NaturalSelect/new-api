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
import { api, getCommonHeaders } from '@/lib/api'
import { DEFAULT_IMAGE_MODEL_KEYWORDS } from './lib/model-capabilities'
import { API_ENDPOINTS } from './constants'
import type {
  ChatCompletionChunkWire,
  ChatCompletionRequestWire,
  ChatCompletionResponseWire,
  GeneratedImageItem,
  GroupOption,
  ImageEditJsonRequestWire,
  ImageGenerationRequestWire,
  ImageGenerationResponseWire,
  PlaygroundFolder,
  PlaygroundMessage,
  PlaygroundModelMeta,
  PlaygroundSession,
  SessionConfig,
} from './types'
import { normalizeFolderId, normalizeSession } from './lib/session-storage'

export class PlaygroundApiError extends Error {
  code?: string | null
  status?: number

  constructor(message: string, code?: string | null, status?: number) {
    super(message)
    this.name = 'PlaygroundApiError'
    this.code = code
    this.status = status
  }
}

async function compressPlaygroundJson(
  json: string,
  signal?: AbortSignal
): Promise<Uint8Array<ArrayBuffer> | null> {
  signal?.throwIfAborted()
  let worker: Worker
  try {
    worker = new Worker(new URL('./lib/brotli.worker.ts', import.meta.url), {
      type: 'module',
    })
  } catch {
    return null
  }

  return new Promise((resolve, reject) => {
    const cleanup = () => {
      worker.terminate()
      signal?.removeEventListener('abort', abort)
    }
    const abort = () => {
      cleanup()
      reject(signal?.reason)
    }
    signal?.addEventListener('abort', abort)
    const finish = (body: Uint8Array<ArrayBuffer> | null) => {
      cleanup()
      resolve(body)
    }
    worker.onmessage = (event) => finish(event.data)
    worker.onerror = () => finish(null)
    worker.postMessage(json)
  })
}

async function postPlaygroundRequest(
  url: string,
  payload:
    | ChatCompletionRequestWire
    | ImageGenerationRequestWire
    | ImageEditJsonRequestWire
    | FormData,
  group: string,
  signal?: AbortSignal,
  accept?: string
): Promise<Response> {
  const base = getCommonHeaders()
  const headers: Record<string, string> = {}
  if (base['New-Api-User']) {
    headers['New-Api-User'] = base['New-Api-User']
  }
  if (group) {
    headers['New-Api-Group'] = group
  }
  if (accept) {
    headers.Accept = accept
  }

  let body: BodyInit
  if (payload instanceof FormData) {
    // NOTE: Let the browser supply the multipart boundary.
    body = payload
  } else {
    const json = JSON.stringify(payload)
    const compressed = await compressPlaygroundJson(json, signal)
    headers['Content-Type'] = 'application/json'
    if (compressed) {
      headers['Content-Encoding'] = 'br'
    }
    body = compressed ?? json
  }
  return fetch(url, {
    method: 'POST',
    credentials: 'include',
    headers,
    body,
    signal,
  })
}

function extractApiError(
  rawText: string,
  fallbackStatus: number
): PlaygroundApiError {
  try {
    const parsed = JSON.parse(rawText) as {
      error?: { message?: string; code?: string }
      message?: string
    }
    const msg =
      parsed.error?.message ||
      parsed.message ||
      rawText ||
      `HTTP ${fallbackStatus}`
    return new PlaygroundApiError(msg, parsed.error?.code ?? null, fallbackStatus)
  } catch {
    return new PlaygroundApiError(
      rawText || `HTTP ${fallbackStatus}`,
      null,
      fallbackStatus
    )
  }
}

export interface PlaygroundModelsResult {
  models: PlaygroundModelMeta[]
  imageModelKeywords: string[]
}

export async function getPlaygroundModels(): Promise<PlaygroundModelsResult> {
  try {
    const res = await api.get(API_ENDPOINTS.USER_MODELS_META, {
      skipErrorHandler: true,
      skipBusinessError: true,
    })
    if (res.data?.success && Array.isArray(res.data.data)) {
      const imageModelKeywords = Array.isArray(res.data.image_model_keywords)
        ? (res.data.image_model_keywords as string[])
        : [...DEFAULT_IMAGE_MODEL_KEYWORDS]
      return {
        models: res.data.data as PlaygroundModelMeta[],
        imageModelKeywords,
      }
    }
  } catch {
    // Fallback to plain model names if metadata endpoint is unavailable
  }

  const res = await api.get(API_ENDPOINTS.USER_MODELS)
  if (!res.data?.success || !Array.isArray(res.data.data)) {
    return { models: [], imageModelKeywords: [...DEFAULT_IMAGE_MODEL_KEYWORDS] }
  }
  return {
    models: (res.data.data as string[]).map((name) => ({ model_name: name })),
    imageModelKeywords: [...DEFAULT_IMAGE_MODEL_KEYWORDS],
  }
}

export async function getUserGroups(): Promise<GroupOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_GROUPS)
  const { data } = res

  if (!data?.success || !data.data) {
    return []
  }

  const groupData = data.data as Record<string, { desc: string; ratio: number }>
  return Object.entries(groupData).map(([group, info]) => ({
    label: group,
    value: group,
    ratio: info.ratio,
    desc: info.desc,
  }))
}

export async function sendChatCompletion(
  payload: ChatCompletionRequestWire,
  group: string,
  signal?: AbortSignal
): Promise<ChatCompletionResponseWire> {
  const res = await postPlaygroundRequest(
    API_ENDPOINTS.CHAT_COMPLETIONS,
    payload,
    group,
    signal
  )

  const rawText = await res.text()
  if (!res.ok) {
    throw extractApiError(rawText, res.status)
  }

  const parsed = JSON.parse(rawText) as ChatCompletionResponseWire
  if (parsed.error?.message) {
    throw new PlaygroundApiError(
      parsed.error.message,
      parsed.error.code ?? null,
      res.status
    )
  }
  return parsed
}

export async function streamChatCompletion(
  payload: ChatCompletionRequestWire,
  group: string,
  onChunk: (chunk: ChatCompletionChunkWire) => void,
  signal?: AbortSignal
): Promise<void> {
  const res = await postPlaygroundRequest(
    API_ENDPOINTS.CHAT_COMPLETIONS,
    payload,
    group,
    signal,
    'text/event-stream'
  )

  if (!res.ok) {
    const rawText = await res.text()
    throw extractApiError(rawText, res.status)
  }

  const contentType = res.headers.get('content-type') ?? ''
  if (contentType.includes('application/json')) {
    const rawText = await res.text()
    const parsed = JSON.parse(rawText) as ChatCompletionResponseWire
    if (parsed.error?.message) {
      throw new PlaygroundApiError(
        parsed.error.message,
        parsed.error.code ?? null,
        res.status
      )
    }
    // Some upstreams return non-stream JSON even when stream=true
    const choice = parsed.choices?.[0]
    if (choice?.message) {
      onChunk({
        id: parsed.id,
        model: parsed.model,
        choices: [
          {
            index: 0,
            delta: {
              role: choice.message.role,
              content: choice.message.content,
              reasoning_content: choice.message.reasoning_content,
              reasoning: choice.message.reasoning,
              annotations: choice.message.annotations,
              extra_content: choice.message.extra_content,
              tool_calls: choice.message.tool_calls?.map((tc, i) => ({
                index: i,
                id: tc.id,
                type: tc.type,
                function: tc.function,
                extra_content: tc.extra_content,
              })),
            },
            finish_reason: choice.finish_reason,
          },
        ],
        usage: parsed.usage,
      })
    }
    return
  }

  const reader = res.body?.getReader()
  if (!reader) {
    throw new PlaygroundApiError('Empty response stream')
  }

  const decoder = new TextDecoder('utf-8')
  let buffer = ''

  const processLine = (rawLine: string) => {
    const line = rawLine.trim()
    if (!line || line.startsWith(':')) return
    if (!line.startsWith('data:')) return

    const data = line.slice(5).trim()
    if (!data || data === '[DONE]') return

    let parsed: ChatCompletionChunkWire & {
      error?: { message?: string; code?: string }
    }
    try {
      parsed = JSON.parse(data)
    } catch {
      return
    }

    if (parsed.error?.message) {
      throw new PlaygroundApiError(
        parsed.error.message,
        parsed.error.code ?? null
      )
    }
    onChunk(parsed)
  }

  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) {
        buffer += decoder.decode()
        break
      }

      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split(/\r?\n/)
      buffer = lines.pop() ?? ''

      for (const line of lines) {
        processLine(line)
      }
    }

    if (buffer.trim()) {
      for (const line of buffer.split(/\r?\n/)) {
        processLine(line)
      }
    }
  } finally {
    reader.releaseLock()
  }
}

interface ImageStreamEventWire {
  type?: string
  b64_json?: string
  url?: string
  output_format?: string
  size?: string
  revised_prompt?: string
  image_index?: number
  partial_image_index?: number
  data?: Array<{
    b64_json?: string
    url?: string
    revised_prompt?: string
    size?: string
    output_format?: string
  }>
  error?: {
    message?: string
    code?: string
  }
}

function resolveImageMimeType(outputFormat?: string): string {
  const normalized = outputFormat?.trim().toLowerCase()
  if (normalized === 'jpeg' || normalized === 'jpg') return 'image/jpeg'
  if (normalized === 'webp') return 'image/webp'
  return 'image/png'
}

function buildGeneratedImageItem(
  entry: {
    b64_json?: string
    url?: string
    revised_prompt?: string
    size?: string
    output_format?: string
  },
  fallbackSize?: string,
  existingId?: string
): GeneratedImageItem | null {
  if (entry.b64_json) {
    const mimeType = resolveImageMimeType(entry.output_format)
    return {
      id: existingId ?? nanoid(),
      url: `data:${mimeType};base64,${entry.b64_json}`,
      mimeType,
      revisedPrompt: entry.revised_prompt,
      size: entry.size ?? fallbackSize,
    }
  }
  if (entry.url) {
    return {
      id: existingId ?? nanoid(),
      url: entry.url,
      revisedPrompt: entry.revised_prompt,
      size: entry.size ?? fallbackSize,
    }
  }
  return null
}

function normalizeImageResponse(
  parsed: ImageGenerationResponseWire,
  size?: string
): GeneratedImageItem[] {
  const list = parsed.data ?? []
  const items: GeneratedImageItem[] = []
  for (const entry of list) {
    const item = buildGeneratedImageItem(entry, size)
    if (item) {
      items.push(item)
    }
  }
  return items
}

export function createImageStreamAccumulator(fallbackSize?: string) {
  const slots = new Map<number, GeneratedImageItem>()
  let nextSlot = 0
  let lastPartialError: { message: string; code: string | null } | null = null

  const toArray = () =>
    [...slots.entries()]
      .sort(([a], [b]) => a - b)
      .map(([, item]) => item)

  return {
    applyEvent(event: ImageStreamEventWire): GeneratedImageItem[] | null {
      const eventType = event.type ?? ''
      if (eventType.endsWith('.partial_failed')) {
        lastPartialError = {
          message: event.error?.message || 'Image generation failed',
          code: event.error?.code ?? null,
        }
        return null
      }
      if (
        eventType === 'error' ||
        eventType.endsWith('.failed') ||
        (event.error?.message &&
          !event.b64_json &&
          !event.url &&
          !event.data?.length)
      ) {
        throw new PlaygroundApiError(
          event.error?.message || 'Image generation failed',
          event.error?.code ?? null
        )
      }

      if (Array.isArray(event.data) && event.data.length > 0) {
        slots.clear()
        let idx = 0
        for (const entry of event.data) {
          const item = buildGeneratedImageItem(entry, fallbackSize)
          if (item) {
            slots.set(idx++, item)
          }
        }
        nextSlot = slots.size
        return toArray()
      }

      if (event.b64_json || event.url) {
        const slotIndex =
          typeof event.image_index === 'number' ? event.image_index : nextSlot
        const item = buildGeneratedImageItem(
          event,
          fallbackSize,
          slots.get(slotIndex)?.id
        )
        if (!item) return null
        slots.set(slotIndex, item)
        // NOTE: OpenAI partial_image events refine the same image slot until completed arrives.
        if (!eventType.endsWith('.partial_image')) {
          nextSlot = Math.max(nextSlot, slotIndex + 1)
        }
        return toArray()
      }

      return null
    },
    finalize(): GeneratedImageItem[] {
      const items = toArray()
      if (items.length === 0 && lastPartialError) {
        throw new PlaygroundApiError(
          lastPartialError.message,
          lastPartialError.code
        )
      }
      return items
    },
  }
}

async function readImageResponse(
  res: Response,
  fallbackSize?: string,
  onProgress?: (images: GeneratedImageItem[]) => void
): Promise<GeneratedImageItem[]> {
  const contentType = res.headers.get('content-type')?.toLowerCase() ?? ''
  if (contentType.includes('text/event-stream') && res.body) {
    const accumulator = createImageStreamAccumulator(fallbackSize)
    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''

    const processLine = (rawLine: string) => {
      const line = rawLine.trim()
      if (!line || !line.startsWith('data:')) return
      const data = line.slice(5).trim()
      if (!data || data === '[DONE]') return

      let parsed: ImageStreamEventWire
      try {
        parsed = JSON.parse(data) as ImageStreamEventWire
      } catch {
        return
      }
      const nextImages = accumulator.applyEvent(parsed)
      if (nextImages) {
        onProgress?.(nextImages)
      }
    }

    try {
      while (true) {
        const { value, done } = await reader.read()
        if (done) {
          buffer += decoder.decode()
          break
        }
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split(/\r?\n/)
        buffer = lines.pop() ?? ''
        for (const line of lines) {
          processLine(line)
        }
      }

      if (buffer.trim()) {
        for (const line of buffer.split(/\r?\n/)) {
          processLine(line)
        }
      }
    } finally {
      reader.releaseLock()
    }

    return accumulator.finalize()
  }

  const rawText = await res.text()
  const parsed = JSON.parse(rawText) as ImageGenerationResponseWire
  if (parsed.error?.message) {
    throw new PlaygroundApiError(
      parsed.error.message,
      parsed.error.code ?? null,
      res.status
    )
  }
  return normalizeImageResponse(parsed, fallbackSize)
}

export async function generateImages(
  payload: ImageGenerationRequestWire,
  group: string,
  signal?: AbortSignal,
  onProgress?: (images: GeneratedImageItem[]) => void
): Promise<GeneratedImageItem[]> {
  const res = await postPlaygroundRequest(
    API_ENDPOINTS.IMAGES_GENERATIONS,
    payload,
    group,
    signal
  )

  if (!res.ok) {
    const rawText = await res.text()
    throw extractApiError(rawText, res.status)
  }

  return readImageResponse(res, payload.size, onProgress)
}

export async function editImages(
  payload: FormData | ImageEditJsonRequestWire,
  group: string,
  size?: string,
  signal?: AbortSignal,
  onProgress?: (images: GeneratedImageItem[]) => void
): Promise<GeneratedImageItem[]> {
  const res = await postPlaygroundRequest(
    API_ENDPOINTS.IMAGES_EDITS,
    payload,
    group,
    signal
  )

  if (!res.ok) {
    const rawText = await res.text()
    throw extractApiError(rawText, res.status)
  }

  return readImageResponse(res, size, onProgress)
}

export interface RemotePlaygroundSessionSummary {
  id: string
  title: string
  folderId: string | null
  pinned: boolean
  model: string
  messageCount: number
  createdAt: number
  updatedAt: number
}

export interface RemotePlaygroundDeletedSession {
  id: string
  deletedAt: number
}

export interface RemotePlaygroundFolderSummary {
  id: string
  name: string
  createdAt: number
  updatedAt: number
}

export interface RemotePlaygroundDeletedFolder {
  id: string
  deletedAt: number
}

export interface RemotePlaygroundSessionList {
  sessions: RemotePlaygroundSessionSummary[]
  deleted: RemotePlaygroundDeletedSession[]
  folders: RemotePlaygroundFolderSummary[]
  deletedFolders: RemotePlaygroundDeletedFolder[]
  serverTime: number
}

export interface RemotePlaygroundUpsertResult {
  id: string
  updatedAt: number
  applied: boolean
  deleted: boolean
}

interface WireSessionSummary {
  id: string
  title: string
  folder_id?: string
  pinned: boolean
  model: string
  message_count: number
  created_at: number
  updated_at: number
}

interface WireDeletedSession {
  id: string
  deleted_at: number
}

interface WireFolderSummary {
  id: string
  name: string
  created_at: number
  updated_at: number
}

interface WireDeletedFolder {
  id: string
  deleted_at: number
}

interface WireSessionDetail {
  id: string
  title: string
  folder_id?: string
  pinned: boolean
  created_at: number
  updated_at: number
  config?: Partial<SessionConfig>
  messages?: PlaygroundMessage[]
}

interface WireUpsertResult {
  id: string
  updated_at: number
  applied: boolean
  deleted?: boolean
}

function toSyncApiError(err: unknown, fallback: string): PlaygroundApiError {
  if (err instanceof PlaygroundApiError) return err
  const maybeAxios = err as {
    response?: { status?: number; data?: { message?: string } }
    message?: string
  }
  const status = maybeAxios?.response?.status
  const msg =
    maybeAxios?.response?.data?.message || maybeAxios?.message || fallback
  return new PlaygroundApiError(msg, null, status)
}

export async function listRemotePlaygroundSessions(): Promise<RemotePlaygroundSessionList> {
  try {
    const res = await api.get(API_ENDPOINTS.PLAYGROUND_SESSIONS, {
      skipErrorHandler: true,
      skipBusinessError: true,
    })
    if (!res.data?.success || !res.data?.data) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to list synced conversations',
        null,
        res.status
      )
    }
    const payload = res.data.data as {
      sessions?: WireSessionSummary[]
      deleted?: WireDeletedSession[]
      folders?: WireFolderSummary[]
      deleted_folders?: WireDeletedFolder[]
      server_time?: number
    }
    return {
      sessions: (payload.sessions ?? []).map((s) => ({
        id: s.id,
        title: s.title ?? '',
        folderId: normalizeFolderId(s.folder_id),
        pinned: Boolean(s.pinned),
        model: s.model ?? '',
        messageCount: s.message_count ?? 0,
        createdAt: s.created_at ?? 0,
        updatedAt: s.updated_at ?? 0,
      })),
      deleted: (payload.deleted ?? []).map((d) => ({
        id: d.id,
        deletedAt: d.deleted_at ?? 0,
      })),
      folders: (payload.folders ?? [])
        .filter((f) => typeof f.id === 'string' && f.id.trim() !== '')
        .map((f) => ({
          id: f.id.trim(),
          name: (f.name ?? '').trim(),
          createdAt: f.created_at ?? 0,
          updatedAt: f.updated_at ?? 0,
        }))
        .filter((f) => f.name.length > 0),
      deletedFolders: (payload.deleted_folders ?? []).map((d) => ({
        id: d.id,
        deletedAt: d.deleted_at ?? 0,
      })),
      serverTime: payload.server_time ?? Date.now(),
    }
  } catch (err) {
    throw toSyncApiError(err, 'Failed to list synced conversations')
  }
}

export async function getRemotePlaygroundSession(
  sessionId: string
): Promise<PlaygroundSession | null> {
  try {
    const res = await api.get(
      `${API_ENDPOINTS.PLAYGROUND_SESSIONS}/${encodeURIComponent(sessionId)}`,
      {
        skipErrorHandler: true,
        skipBusinessError: true,
      }
    )
    if (!res.data?.success || !res.data?.data) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to load conversation',
        null,
        res.status
      )
    }
    const detail = res.data.data as WireSessionDetail
    return normalizeSession({
      id: detail.id,
      title: detail.title ?? '',
      folderId: normalizeFolderId(detail.folder_id),
      pinned: Boolean(detail.pinned),
      createdAt: detail.created_at,
      updatedAt: detail.updated_at,
      config: detail.config as SessionConfig | undefined,
      messages: detail.messages,
    })
  } catch (err) {
    const apiErr = toSyncApiError(err, 'Failed to load conversation')
    if (apiErr.status === 404) {
      return null
    }
    throw apiErr
  }
}

export async function upsertRemotePlaygroundSession(
  session: PlaygroundSession
): Promise<RemotePlaygroundUpsertResult> {
  try {
    const res = await api.put(
      `${API_ENDPOINTS.PLAYGROUND_SESSIONS}/${encodeURIComponent(session.id)}`,
      {
        title: session.title,
        folder_id: session.folderId ?? '',
        pinned: session.pinned,
        created_at: session.createdAt,
        updated_at: session.updatedAt,
        config: session.config,
        messages: session.messages,
      },
      {
        skipErrorHandler: true,
        skipBusinessError: true,
      }
    )
    if (!res.data?.success || !res.data?.data) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to sync conversation',
        null,
        res.status
      )
    }
    const result = res.data.data as WireUpsertResult
    return {
      id: result.id,
      updatedAt: result.updated_at,
      applied: Boolean(result.applied),
      deleted: Boolean(result.deleted),
    }
  } catch (err) {
    throw toSyncApiError(err, 'Failed to sync conversation')
  }
}

export async function deleteRemotePlaygroundSession(
  sessionId: string
): Promise<{ id: string; deletedAt: number }> {
  try {
    const res = await api.delete(
      `${API_ENDPOINTS.PLAYGROUND_SESSIONS}/${encodeURIComponent(sessionId)}`,
      {
        skipErrorHandler: true,
        skipBusinessError: true,
      }
    )
    if (!res.data?.success) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to delete synced conversation',
        null,
        res.status
      )
    }
    const data = (res.data.data ?? {}) as { id?: string; deleted_at?: number }
    return {
      id: data.id ?? sessionId,
      deletedAt: data.deleted_at ?? Date.now(),
    }
  } catch (err) {
    throw toSyncApiError(err, 'Failed to delete synced conversation')
  }
}

export async function upsertRemotePlaygroundFolder(
  folder: PlaygroundFolder
): Promise<RemotePlaygroundUpsertResult> {
  try {
    const res = await api.put(
      `${API_ENDPOINTS.PLAYGROUND_FOLDERS}/${encodeURIComponent(folder.id)}`,
      {
        name: folder.name,
        created_at: folder.createdAt,
        updated_at: folder.updatedAt,
      },
      {
        skipErrorHandler: true,
        skipBusinessError: true,
      }
    )
    if (!res.data?.success || !res.data?.data) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to sync folder',
        null,
        res.status
      )
    }
    const result = res.data.data as WireUpsertResult
    return {
      id: result.id,
      updatedAt: result.updated_at,
      applied: Boolean(result.applied),
      deleted: Boolean(result.deleted),
    }
  } catch (err) {
    throw toSyncApiError(err, 'Failed to sync folder')
  }
}

export async function deleteRemotePlaygroundFolder(
  folderId: string
): Promise<{ id: string; deletedAt: number }> {
  try {
    const res = await api.delete(
      `${API_ENDPOINTS.PLAYGROUND_FOLDERS}/${encodeURIComponent(folderId)}`,
      {
        skipErrorHandler: true,
        skipBusinessError: true,
      }
    )
    if (!res.data?.success) {
      throw new PlaygroundApiError(
        res.data?.message || 'Failed to delete synced folder',
        null,
        res.status
      )
    }
    const data = (res.data.data ?? {}) as { id?: string; deleted_at?: number }
    return {
      id: data.id ?? folderId,
      deletedAt: data.deleted_at ?? Date.now(),
    }
  } catch (err) {
    throw toSyncApiError(err, 'Failed to delete synced folder')
  }
}
