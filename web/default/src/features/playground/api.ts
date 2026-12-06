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
import { API_ENDPOINTS } from './constants'
import type {
  ChatCompletionChunkWire,
  ChatCompletionRequestWire,
  ChatCompletionResponseWire,
  GeneratedImageItem,
  GroupOption,
  ImageGenerationRequestWire,
  ImageGenerationResponseWire,
  PlaygroundModelMeta,
} from './types'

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

function buildPlaygroundHeaders(
  group: string,
  includeJsonContentType = true
): Record<string, string> {
  const base = getCommonHeaders()
  const headers: Record<string, string> = {}

  if (includeJsonContentType) {
    headers['Content-Type'] = 'application/json'
  }
  if (base['New-Api-User']) {
    headers['New-Api-User'] = base['New-Api-User']
  }
  if (group) {
    headers['New-Api-Group'] = group
  }
  return headers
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

export async function getPlaygroundModels(): Promise<PlaygroundModelMeta[]> {
  try {
    const res = await api.get(API_ENDPOINTS.USER_MODELS_META, {
      skipErrorHandler: true,
      skipBusinessError: true,
    })
    if (res.data?.success && Array.isArray(res.data.data)) {
      return res.data.data as PlaygroundModelMeta[]
    }
  } catch {
    // Fallback to plain model names if metadata endpoint is unavailable
  }

  const res = await api.get(API_ENDPOINTS.USER_MODELS)
  if (!res.data?.success || !Array.isArray(res.data.data)) {
    return []
  }
  return (res.data.data as string[]).map((name) => ({ model_name: name }))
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
  const res = await fetch(API_ENDPOINTS.CHAT_COMPLETIONS, {
    method: 'POST',
    credentials: 'include',
    headers: buildPlaygroundHeaders(group, true),
    body: JSON.stringify(payload),
    signal,
  })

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
  const res = await fetch(API_ENDPOINTS.CHAT_COMPLETIONS, {
    method: 'POST',
    credentials: 'include',
    headers: {
      ...buildPlaygroundHeaders(group, true),
      Accept: 'text/event-stream',
    },
    body: JSON.stringify(payload),
    signal,
  })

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

function normalizeImageResponse(
  parsed: ImageGenerationResponseWire,
  size?: string
): GeneratedImageItem[] {
  const list = parsed.data ?? []
  const items: GeneratedImageItem[] = []
  for (const entry of list) {
    if (entry.b64_json) {
      items.push({
        id: nanoid(),
        url: `data:image/png;base64,${entry.b64_json}`,
        mimeType: 'image/png',
        revisedPrompt: entry.revised_prompt,
        size,
      })
    } else if (entry.url) {
      items.push({
        id: nanoid(),
        url: entry.url,
        revisedPrompt: entry.revised_prompt,
        size,
      })
    }
  }
  return items
}

export async function generateImages(
  payload: ImageGenerationRequestWire,
  group: string,
  signal?: AbortSignal
): Promise<GeneratedImageItem[]> {
  const res = await fetch(API_ENDPOINTS.IMAGES_GENERATIONS, {
    method: 'POST',
    credentials: 'include',
    headers: buildPlaygroundHeaders(group, true),
    body: JSON.stringify(payload),
    signal,
  })

  const rawText = await res.text()
  if (!res.ok) {
    throw extractApiError(rawText, res.status)
  }

  const parsed = JSON.parse(rawText) as ImageGenerationResponseWire
  if (parsed.error?.message) {
    throw new PlaygroundApiError(
      parsed.error.message,
      parsed.error.code ?? null,
      res.status
    )
  }
  return normalizeImageResponse(parsed, payload.size)
}

export async function editImages(
  formData: FormData,
  group: string,
  size?: string,
  signal?: AbortSignal
): Promise<GeneratedImageItem[]> {
  // NOTE: Omit Content-Type so the browser generates the multipart boundary automatically.
  const res = await fetch(API_ENDPOINTS.IMAGES_EDITS, {
    method: 'POST',
    credentials: 'include',
    headers: buildPlaygroundHeaders(group, false),
    body: formData,
    signal,
  })

  const rawText = await res.text()
  if (!res.ok) {
    throw extractApiError(rawText, res.status)
  }

  const parsed = JSON.parse(rawText) as ImageGenerationResponseWire
  if (parsed.error?.message) {
    throw new PlaygroundApiError(
      parsed.error.message,
      parsed.error.code ?? null,
      res.status
    )
  }
  return normalizeImageResponse(parsed, size)
}
