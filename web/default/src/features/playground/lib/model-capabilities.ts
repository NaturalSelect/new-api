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
import { resolveModelProvider } from '@/lib/model-provider'
import type {
  ModelCapabilities,
  PlaygroundModelMeta,
  PlaygroundRequestMode,
  ProviderFamily,
} from '../types'

export const DEFAULT_IMAGE_MODEL_KEYWORDS: readonly string[] = [
  'dall-e',
  'gpt-image',
  'imagen',
  'flux',
  'stable-diffusion',
  'sdxl',
  'sd3',
  'ideogram',
  'recraft',
  'cogview',
  'wanx',
  'wan2.6-t2i',
  'wan2.6-image',
  'wan2.7-image',
  'seedream',
  'kolors',
  'midjourney',
  'mj_',
  'playground-v',
  'grok-2-image',
  'grok-imagine',
  'nai-diffusion',
  'qwen-image',
  'z-image',
  'jimeng',
  'kling-image',
  'hunyuan-image',
  'doubao-image',
  'hidream',
  'step-1x',
  'nano-banana',
  'sora-image',
  'sora_image',
  'ernie-irag',
  'luma-photon',
  'bria-',
]

const CHAT_ENDPOINT_TYPES = new Set([
  'openai',
  'openai-response',
  'gemini',
  'anthropic',
])

const IMAGE_ENDPOINT_TYPES = new Set([
  'image-generation',
  'openai-image',
  'images',
])

export function matchesImageModelKeyword(
  modelId: string,
  keywords: readonly string[] = DEFAULT_IMAGE_MODEL_KEYWORDS
): boolean {
  const lower = modelId.trim().toLowerCase()
  if (!lower) return false
  for (const raw of keywords) {
    const pattern = raw.trim().toLowerCase()
    if (!pattern) continue
    if (pattern.startsWith('prefix:')) {
      const prefix = pattern.slice('prefix:'.length).trim()
      if (prefix && lower.startsWith(prefix)) return true
      continue
    }
    if (lower.includes(pattern)) return true
  }
  return false
}

// NOTE: GPT image models always return base64 and do not support the response_format parameter.
const IMAGE_MODEL_KEYWORDS_WITHOUT_RESPONSE_FORMAT = [
  'gpt-image',
  'chatgpt-image',
]

export function supportsImageResponseFormat(modelId: string): boolean {
  return !matchesImageModelKeyword(
    modelId,
    IMAGE_MODEL_KEYWORDS_WITHOUT_RESPONSE_FORMAT
  )
}

const THINKING_PATTERNS = [
  'gemini-2.5',
  'gemini-3',
  'gemini-2.0-flash-thinking',
  'thinking',
  'deepseek-r1',
  'deepseek-reasoner',
  'qwq',
  'qwen3',
  'claude-3-7',
  'claude-3.7',
  'claude-sonnet-4',
  'claude-opus-4',
  'claude-haiku-4',
  'claude-4',
  'gpt-5',
  'grok-3',
  'grok-4',
]

export function detectProviderFamily(
  modelId: string,
  meta?: PlaygroundModelMeta | null
): ProviderFamily {
  const lower = modelId.toLowerCase()
  const vendorLower = (meta?.vendor_name ?? '').toLowerCase()
  const iconLower = (meta?.icon ?? meta?.vendor_icon ?? '').toLowerCase()

  if (
    lower.includes('gemini') ||
    lower.includes('learnlm') ||
    lower.includes('imagen') ||
    lower.includes('gemma') ||
    vendorLower.includes('google') ||
    vendorLower.includes('gemini') ||
    iconLower.includes('gemini') ||
    iconLower.includes('google')
  ) {
    return 'gemini'
  }

  if (
    lower.includes('claude') ||
    lower.includes('anthropic') ||
    vendorLower.includes('anthropic') ||
    vendorLower.includes('claude') ||
    iconLower.includes('claude') ||
    iconLower.includes('anthropic')
  ) {
    return 'claude'
  }

  if (
    lower.includes('gpt-') ||
    lower.includes('chatgpt-') ||
    lower.includes('dall-e') ||
    /\bo[134](?:-|$)/.test(lower) ||
    vendorLower.includes('openai') ||
    iconLower.includes('openai')
  ) {
    return 'openai'
  }

  return 'other'
}

export function resolveModelIcon(
  modelId: string,
  meta?: PlaygroundModelMeta | null
): { icon: string | null; label: string } {
  if (meta?.icon) {
    return { icon: meta.icon, label: meta.vendor_name || modelId }
  }
  if (meta?.vendor_icon) {
    return { icon: meta.vendor_icon, label: meta.vendor_name || modelId }
  }
  const provider = resolveModelProvider(modelId)
  if (provider) {
    return { icon: provider.icon, label: meta?.vendor_name || provider.label }
  }
  return { icon: null, label: meta?.vendor_name || 'Other' }
}

export function resolveModelCapabilities(
  meta: PlaygroundModelMeta | null | undefined,
  modelId: string,
  imageModelKeywords: readonly string[] = DEFAULT_IMAGE_MODEL_KEYWORDS
): ModelCapabilities {
  const lower = modelId.toLowerCase()
  const providerFamily = detectProviderFamily(modelId, meta)

  const endpoints = (meta?.supported_endpoint_types ?? []).map((e) =>
    e.toLowerCase()
  )
  const inputs = (meta?.input_modalities ?? []).map((m) => m.toLowerCase())
  const outputs = (meta?.output_modalities ?? []).map((m) => m.toLowerCase())
  const caps = (meta?.capabilities ?? []).map((c) => c.toLowerCase())

  const hasChatEndpoint = endpoints.some((e) => CHAT_ENDPOINT_TYPES.has(e))
  const hasImageEndpoint = endpoints.some((e) => IMAGE_ENDPOINT_TYPES.has(e))
  const matchesImageKeyword = matchesImageModelKeyword(
    modelId,
    imageModelKeywords
  )

  const outputsImage = outputs.includes('image')
  const outputsText = outputs.includes('text')

  const supportsNativeImageOutput = Boolean(
    meta?.supports_native_image ||
      (lower.includes('gemini') && lower.includes('image')) ||
      (!matchesImageKeyword && outputsImage && outputsText)
  )

  const isPureImageModality =
    outputsImage && !outputsText && !supportsNativeImageOutput

  const supportsImageApi =
    hasImageEndpoint ||
    (!supportsNativeImageOutput && (matchesImageKeyword || isPureImageModality))

  const supportsChat =
    hasChatEndpoint ||
    supportsNativeImageOutput ||
    (!hasImageEndpoint && !supportsImageApi)

  const supportsDualMode = supportsChat && supportsImageApi
  const isDedicatedImageModel = supportsImageApi && !supportsChat
  const supportsImageGeneration = supportsImageApi || supportsNativeImageOutput

  const firstEndpoint = endpoints[0]
  const firstIsImageEndpoint = firstEndpoint
    ? IMAGE_ENDPOINT_TYPES.has(firstEndpoint)
    : false

  let defaultRequestMode: 'chat' | 'image' = 'chat'
  if (isDedicatedImageModel) {
    defaultRequestMode = 'image'
  } else if (supportsDualMode && !supportsNativeImageOutput) {
    if (firstIsImageEndpoint || matchesImageKeyword || isPureImageModality) {
      defaultRequestMode = 'image'
    }
  }

  // NOTE: Imagen and DALL-E 3 only support text-to-image generation, whereas gpt-image / dall-e-2 / Flux / Gemini native image models support image editing.
  const supportsImageEdits = supportsNativeImageOutput
    ? true
    : supportsImageApi &&
      !lower.includes('imagen') &&
      !lower.includes('dall-e-3')

  const supportsVision =
    inputs.includes('image') ||
    supportsNativeImageOutput ||
    supportsImageEdits ||
    providerFamily === 'gemini' ||
    providerFamily === 'claude' ||
    (providerFamily === 'openai' && !lower.includes('dall-e')) ||
    lower.includes('vision') ||
    lower.includes('vl') ||
    lower.includes('pixtral') ||
    lower.includes('4o')

  const supportsAudioInput =
    inputs.includes('audio') ||
    providerFamily === 'gemini' ||
    lower.includes('audio')

  const supportsVideoInput =
    inputs.includes('video') ||
    (providerFamily === 'gemini' && !isDedicatedImageModel)

  const supportsPdfInput =
    inputs.includes('file') ||
    inputs.includes('pdf') ||
    inputs.includes('document') ||
    (!isDedicatedImageModel &&
      (providerFamily === 'gemini' ||
        providerFamily === 'claude' ||
        providerFamily === 'openai'))

  const supportsGoogleTools =
    providerFamily === 'gemini' && !isDedicatedImageModel

  const supportsThinking =
    !isDedicatedImageModel &&
    (caps.some((c) => c.includes('reason') || c.includes('think')) ||
      THINKING_PATTERNS.some((p) => lower.includes(p)) ||
      /\bo[134](?:-|$)/.test(lower))

  return {
    providerFamily,
    supportsChat,
    supportsImageApi,
    supportsDualMode,
    defaultRequestMode,
    isDedicatedImageModel,
    supportsNativeImageOutput,
    supportsImageGeneration,
    supportsImageEdits,
    supportsVision,
    supportsAudioInput,
    supportsVideoInput,
    supportsPdfInput,
    supportsGoogleTools,
    supportsThinking,
    contextLength: meta?.context_length || undefined,
    maxOutputTokens: meta?.max_output_tokens || undefined,
  }
}

export function resolveEffectiveRequestMode(
  capabilities: ModelCapabilities,
  configuredMode?: PlaygroundRequestMode
): 'chat' | 'image' {
  if (capabilities.isDedicatedImageModel) return 'image'
  if (!capabilities.supportsImageApi) return 'chat'
  if (configuredMode === 'chat' && capabilities.supportsChat) return 'chat'
  if (configuredMode === 'image' && capabilities.supportsImageApi) {
    return 'image'
  }
  return capabilities.defaultRequestMode
}

export function formatContextLength(tokens?: number): string | null {
  if (!tokens || tokens <= 0) return null
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000
    return `${Number.isInteger(m) ? m : m.toFixed(1)}M`
  }
  if (tokens >= 1_000) {
    return `${Math.round(tokens / 1_000)}K`
  }
  return String(tokens)
}
