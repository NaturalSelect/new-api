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
import type {
  ChatAnnotationWire,
  ChatCompletionChunkWire,
  GeneratedImageItem,
  MessageSource,
  MessageToolCall,
} from '../types'

const THINK_OPEN = '<think>'
const THINK_CLOSE = '</think>'

export interface ParsedThinkContent {
  reasoning: string
  content: string
  inThinkBlock: boolean
}

/**
 * Streaming-safe parser for inline `<think>...</think>` tags.
 */
export function parseThinkTags(raw: string): ParsedThinkContent {
  if (!raw.includes('<think')) {
    return { reasoning: '', content: raw, inThinkBlock: false }
  }

  let reasoning = ''
  let content = ''
  let cursor = 0
  let inThinkBlock = false

  while (cursor < raw.length) {
    if (!inThinkBlock) {
      const openIdx = raw.indexOf(THINK_OPEN, cursor)
      if (openIdx === -1) {
        content += raw.slice(cursor)
        break
      }
      content += raw.slice(cursor, openIdx)
      cursor = openIdx + THINK_OPEN.length
      inThinkBlock = true
    } else {
      const closeIdx = raw.indexOf(THINK_CLOSE, cursor)
      if (closeIdx === -1) {
        reasoning += raw.slice(cursor)
        break
      }
      reasoning += raw.slice(cursor, closeIdx)
      cursor = closeIdx + THINK_CLOSE.length
      inThinkBlock = false
    }
  }

  return {
    reasoning: reasoning.trim(),
    content: content.trimStart(),
    inThinkBlock,
  }
}

const INLINE_DATA_IMAGE_RE =
  /!\[[^\]]*\]\((data:image\/[a-zA-Z0-9.+-]+;base64,[A-Za-z0-9+/=\s]+)\)/g

export interface ExtractedInlineImages {
  cleanedMarkdown: string
  images: GeneratedImageItem[]
}

/**
 * Splits inline markdown `![...](data:image/...;base64,...)` blocks out of text
 * so generated images render directly via `<img>` in the gallery without depending
 * on markdown sanitizer rules.
 */
export function extractInlineDataImages(
  markdown: string,
  existingImages: GeneratedImageItem[] = []
): ExtractedInlineImages {
  if (!markdown.includes('data:image/')) {
    return { cleanedMarkdown: markdown, images: existingImages }
  }

  const byUrl = new Map<string, GeneratedImageItem>()
  for (const img of existingImages) {
    byUrl.set(img.url, img)
  }

  const images: GeneratedImageItem[] = []
  const cleanedMarkdown = markdown
    .replace(INLINE_DATA_IMAGE_RE, (_full, rawDataUrl: string) => {
      const normalizedUrl = rawDataUrl.replace(/\s+/g, '')
      const mimeMatch = normalizedUrl.match(/^data:(image\/[a-zA-Z0-9.+-]+);/)
      const existing = byUrl.get(normalizedUrl)
      images.push(
        existing ?? {
          id: nanoid(),
          url: normalizedUrl,
          mimeType: mimeMatch?.[1] ?? 'image/png',
        }
      )
      return ''
    })
    .replace(/\n{3,}/g, '\n\n')
    .trim()

  return { cleanedMarkdown, images }
}

export function parseAnnotations(
  rawAnnotations: ChatAnnotationWire[] | undefined,
  existing: MessageSource[] = []
): MessageSource[] {
  if (!rawAnnotations || rawAnnotations.length === 0) {
    return existing
  }

  const seen = new Set(existing.map((s) => s.href))
  const merged = [...existing]

  for (const ann of rawAnnotations) {
    const citation = ann.url_citation
    if (!citation?.url) continue
    const href = citation.url.trim()
    if (!href || seen.has(href)) continue
    seen.add(href)

    let title = citation.title?.trim() || ''
    if (!title) {
      try {
        title = new URL(href).hostname
      } catch {
        title = href
      }
    }
    merged.push({ href, title })
  }

  return merged
}

type ToolCallDelta = NonNullable<
  NonNullable<NonNullable<ChatCompletionChunkWire['choices']>[number]['delta']>['tool_calls']
>[number]

export function mergeToolCallDeltas(
  existing: MessageToolCall[],
  deltas: ToolCallDelta[] | undefined
): MessageToolCall[] {
  if (!deltas || deltas.length === 0) {
    return existing
  }

  const next = [...existing]

  for (const delta of deltas) {
    const idx =
      typeof delta.index === 'number' && delta.index >= 0
        ? delta.index
        : next.length

    while (next.length <= idx) {
      next.push({
        id: nanoid(),
        name: '',
        arguments: '',
        status: 'streaming',
      })
    }

    const current = next[idx]
    next[idx] = {
      ...current,
      id: delta.id || current.id,
      name: delta.function?.name
        ? current.name
          ? `${current.name}${delta.function.name}`
          : delta.function.name
        : current.name,
      arguments: delta.function?.arguments
        ? `${current.arguments}${delta.function.arguments}`
        : current.arguments,
      extraContent: delta.extra_content ?? current.extraContent,
    }
  }

  return next
}
