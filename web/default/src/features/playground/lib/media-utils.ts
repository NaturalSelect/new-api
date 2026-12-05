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
import { MAX_ATTACHMENT_SIZE_BYTES } from '../constants'
import type { AttachmentKind, PlaygroundAttachment } from '../types'

const AUDIO_EXT_MAP: Record<string, string> = {
  mp3: 'mp3',
  wav: 'wav',
  ogg: 'ogg',
  flac: 'flac',
  aac: 'aac',
  m4a: 'm4a',
  webm: 'webm',
  opus: 'ogg',
}

export function classifyAttachmentKind(
  mimeType: string,
  fileName: string
): AttachmentKind {
  const mime = mimeType.toLowerCase()
  if (mime.startsWith('image/')) return 'image'
  if (mime.startsWith('audio/')) return 'audio'
  if (mime.startsWith('video/')) return 'video'

  const ext = fileName.split('.').pop()?.toLowerCase() ?? ''
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg'].includes(ext)) {
    return 'image'
  }
  if (ext in AUDIO_EXT_MAP) {
    return 'audio'
  }
  if (['mp4', 'webm', 'mov', 'avi', 'mkv'].includes(ext)) {
    return 'video'
  }
  return 'file'
}

export function getAudioFormatFromMime(
  mimeType: string,
  fileName: string
): string {
  const lower = mimeType.toLowerCase()
  if (lower.includes('wav')) return 'wav'
  if (lower.includes('mpeg') || lower.includes('mp3')) return 'mp3'
  if (lower.includes('ogg') || lower.includes('opus')) return 'ogg'
  if (lower.includes('flac')) return 'flac'
  if (lower.includes('aac')) return 'aac'
  if (lower.includes('mp4') || lower.includes('m4a')) return 'm4a'
  if (lower.includes('webm')) return 'webm'

  const ext = fileName.split('.').pop()?.toLowerCase() ?? ''
  return AUDIO_EXT_MAP[ext] ?? 'wav'
}

export function stripDataUrlPrefix(dataUrl: string): {
  mimeType: string
  base64: string
} {
  const match = dataUrl.match(/^data:([^;]+);base64,(.*)$/s)
  if (match) {
    return { mimeType: match[1], base64: match[2] }
  }
  return { mimeType: 'application/octet-stream', base64: dataUrl }
}

export function readFileAsDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        resolve(reader.result)
      } else {
        reject(new Error('Failed to read file as data URL'))
      }
    }
    reader.onerror = () =>
      reject(reader.error ?? new Error('Failed to read file'))
    reader.readAsDataURL(file)
  })
}

export async function fileToPlaygroundAttachment(
  file: File
): Promise<PlaygroundAttachment> {
  if (file.size > MAX_ATTACHMENT_SIZE_BYTES) {
    throw new Error(
      `File "${file.name}" exceeds the ${Math.round(MAX_ATTACHMENT_SIZE_BYTES / (1024 * 1024))}MB limit`
    )
  }

  const dataUrl = await readFileAsDataUrl(file)
  const mimeType =
    file.type || stripDataUrlPrefix(dataUrl).mimeType || 'application/octet-stream'

  return {
    id: nanoid(),
    kind: classifyAttachmentKind(mimeType, file.name),
    name: file.name || 'attachment',
    mimeType,
    size: file.size,
    dataUrl,
  }
}

export function createRemoteImageAttachment(url: string): PlaygroundAttachment {
  const trimmed = url.trim()
  let name = 'image'
  try {
    const parsed = new URL(trimmed)
    const lastSeg = parsed.pathname.split('/').filter(Boolean).pop()
    if (lastSeg) name = decodeURIComponent(lastSeg)
  } catch {
    // Keep default filename for non-standard URLs
  }
  return {
    id: nanoid(),
    kind: 'image',
    name,
    mimeType: 'image/png',
    size: 0,
    dataUrl: trimmed,
    isRemoteUrl: true,
  }
}

export async function dataUrlToFile(
  sourceUrl: string,
  filename = 'image.png'
): Promise<File> {
  if (sourceUrl.startsWith('data:')) {
    const { mimeType, base64 } = stripDataUrlPrefix(sourceUrl)
    const binary = atob(base64)
    const bytes = new Uint8Array(binary.length)
    for (let i = 0; i < binary.length; i++) {
      bytes[i] = binary.charCodeAt(i)
    }
    return new File([bytes], filename, { type: mimeType })
  }

  const res = await fetch(sourceUrl)
  if (!res.ok) {
    throw new Error(`Failed to fetch image (${res.status})`)
  }
  const blob = await res.blob()
  return new File([blob], filename, { type: blob.type || 'image/png' })
}

export function captureVideoFrameToAttachment(
  video: HTMLVideoElement,
  filename = 'capture.jpg'
): PlaygroundAttachment {
  const width = video.videoWidth || 1280
  const height = video.videoHeight || 720
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) {
    throw new Error('Canvas 2D context is unavailable')
  }
  ctx.drawImage(video, 0, 0, width, height)
  const dataUrl = canvas.toDataURL('image/jpeg', 0.92)
  const approxSize = Math.round((dataUrl.length * 3) / 4)

  return {
    id: nanoid(),
    kind: 'image',
    name: filename,
    mimeType: 'image/jpeg',
    size: approxSize,
    dataUrl,
  }
}

export async function downloadImage(
  url: string,
  filename?: string
): Promise<void> {
  const ext = url.startsWith('data:image/jpeg')
    ? 'jpg'
    : url.startsWith('data:image/webp')
      ? 'webp'
      : 'png'
  const resolvedName = filename || `playground-image-${Date.now()}.${ext}`

  if (url.startsWith('data:')) {
    const link = document.createElement('a')
    link.href = url
    link.download = resolvedName
    document.body.appendChild(link)
    link.click()
    link.remove()
    return
  }

  try {
    const res = await fetch(url)
    const blob = await res.blob()
    const objectUrl = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = objectUrl
    link.download = resolvedName
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(objectUrl)
  } catch {
    window.open(url, '_blank', 'noopener,noreferrer')
  }
}

export function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
