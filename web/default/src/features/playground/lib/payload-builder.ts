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
import { MESSAGE_STATUS } from '../constants'
import { getActiveVersion } from '../store/use-playground-store'
import type {
  ChatCompletionMessageWire,
  ChatCompletionRequestWire,
  ChatContentPart,
  ChatToolCallWire,
  ImageEditJsonRequestWire,
  ImageGenerationRequestWire,
  ModelCapabilities,
  PlaygroundAttachment,
  PlaygroundMessage,
  SessionConfig,
  ThinkingEffort,
} from '../types'
import {
  dataUrlToFile,
  getAudioFormatFromMime,
  stripDataUrlPrefix,
} from './media-utils'
import { supportsImageResponseFormat } from './model-capabilities'

function attachmentToContentPart(att: PlaygroundAttachment): ChatContentPart {
  switch (att.kind) {
    case 'image':
      return {
        type: 'image_url',
        image_url: { url: att.dataUrl },
      }
    case 'audio': {
      const { base64 } = stripDataUrlPrefix(att.dataUrl)
      return {
        type: 'input_audio',
        input_audio: {
          data: base64,
          format: getAudioFormatFromMime(att.mimeType, att.name),
        },
      }
    }
    case 'video':
      return {
        type: 'video_url',
        video_url: { url: att.dataUrl },
      }
    case 'file':
    default:
      return {
        type: 'file',
        file: {
          filename: att.name,
          file_data: att.dataUrl,
        },
      }
  }
}

export function buildChatCompletionPayload(
  messages: PlaygroundMessage[],
  config: SessionConfig,
  capabilities: ModelCapabilities
): ChatCompletionRequestWire {
  const historyToolNames = new Set<string>()
  const wireMessages: ChatCompletionMessageWire[] = []

  const systemInstruction = config.systemInstruction.trim()
  if (systemInstruction) {
    wireMessages.push({
      role: 'system',
      content: systemInstruction,
    })
  }

  for (const msg of messages) {
    const version = getActiveVersion(msg)
    if (
      version.status === MESSAGE_STATUS.ERROR ||
      version.status === MESSAGE_STATUS.LOADING
    ) {
      continue
    }

    if (msg.role === 'user') {
      const attachments = version.attachments ?? []
      if (attachments.length > 0) {
        const parts: ChatContentPart[] = []
        if (version.content.trim()) {
          parts.push({ type: 'text', text: version.content })
        }
        for (const att of attachments) {
          parts.push(attachmentToContentPart(att))
        }
        wireMessages.push({
          role: 'user',
          content: parts,
        })
      } else if (version.content.trim()) {
        wireMessages.push({
          role: 'user',
          content: version.content,
        })
      }
      continue
    }

    if (msg.role === 'assistant') {
      const textParts: string[] = []
      if (version.content) {
        textParts.push(version.content)
      }
      // NOTE: Re-embed inline images so Gemini native multi-turn editing sees prior turns' output.
      if (
        capabilities.supportsNativeImageOutput &&
        version.generatedImages &&
        version.generatedImages.length > 0
      ) {
        for (const img of version.generatedImages) {
          if (img.url) {
            textParts.push(`![image](${img.url})`)
          }
        }
      }

      const contentStr = textParts.join('\n')
      const submittedToolCalls = (version.toolCalls ?? []).filter(
        (tc) => tc.status === 'submitted'
      )

      if (submittedToolCalls.length > 0) {
        const wireToolCalls: ChatToolCallWire[] = submittedToolCalls.map(
          (tc) => {
            const safeName = tc.name.trim() || 'unknown_tool'
            historyToolNames.add(safeName)
            return {
              id: tc.id,
              type: 'function',
              function: {
                name: safeName,
                arguments: tc.arguments,
              },
              ...(tc.extraContent ? { extra_content: tc.extraContent } : {}),
            }
          }
        )

        wireMessages.push({
          role: 'assistant',
          content: contentStr || null,
          tool_calls: wireToolCalls,
          ...(version.extraContent
            ? { extra_content: version.extraContent }
            : {}),
        })

        for (const tc of submittedToolCalls) {
          wireMessages.push({
            role: 'tool',
            tool_call_id: tc.id,
            content: tc.result ?? '{}',
          })
        }
      } else if (contentStr) {
        wireMessages.push({
          role: 'assistant',
          content: contentStr,
          ...(version.extraContent
            ? { extra_content: version.extraContent }
            : {}),
        })
      }
    }
  }

  const payload: ChatCompletionRequestWire = {
    model: config.model,
    messages: wireMessages,
    stream: config.stream,
  }

  if (config.stream) {
    payload.stream_options = { include_usage: true }
  }

  const enabled = config.parameterEnabled
  if (enabled.temperature) {
    payload.temperature = config.temperature
  }
  if (enabled.top_p) {
    payload.top_p = config.top_p
  }
  if (enabled.top_k) {
    payload.top_k = config.top_k
  }
  if (enabled.max_tokens && config.max_tokens > 0) {
    payload.max_tokens = config.max_tokens
  }
  if (enabled.frequency_penalty) {
    payload.frequency_penalty = config.frequency_penalty
  }
  if (enabled.presence_penalty) {
    payload.presence_penalty = config.presence_penalty
  }
  if (enabled.seed && config.seed !== null && Number.isFinite(config.seed)) {
    payload.seed = config.seed
  }
  if (enabled.stop && config.stopSequences.length > 0) {
    const cleaned = config.stopSequences.map((s) => s.trim()).filter(Boolean)
    if (cleaned.length > 0) {
      payload.stop = cleaned
    }
  }

  const googleExtra: NonNullable<
    NonNullable<ChatCompletionRequestWire['extra_body']>['google']
  > = {}
  const lowerModel = config.model.toLowerCase()

  if (!capabilities.isDedicatedImageModel && config.thinking.mode !== 'default') {
    const { mode, effort, budget, includeThoughts } = config.thinking
    if (capabilities.providerFamily === 'gemini') {
      const isGemini3 = lowerModel.includes('gemini-3')
      const isGemini25Pro = lowerModel.includes('gemini-2.5-pro')
      const effortToBudget: Record<ThinkingEffort, number> = {
        none: isGemini25Pro ? 128 : 0,
        minimal: 1024,
        low: 2048,
        medium: 8192,
        high: 24576,
        xhigh: 28672,
        max: 32768,
      }
      if (mode === 'off') {
        payload.reasoning_effort = 'none'
        if (isGemini3) {
          googleExtra.thinking_config = {
            thinking_level: 'minimal',
            include_thoughts: false,
          }
        } else {
          googleExtra.thinking_config = {
            thinking_budget: isGemini25Pro ? 128 : 0,
            include_thoughts: false,
          }
        }
      } else if (mode === 'effort') {
        payload.reasoning_effort = effort
        if (effort === 'none') {
          if (isGemini3) {
            googleExtra.thinking_config = {
              thinking_level: 'minimal',
              include_thoughts: false,
            }
          } else {
            googleExtra.thinking_config = {
              thinking_budget: isGemini25Pro ? 128 : 0,
              include_thoughts: false,
            }
          }
        } else if (isGemini3) {
          const gemini3Level =
            effort === 'xhigh' || effort === 'max' ? 'high' : effort
          googleExtra.thinking_config = {
            thinking_level: gemini3Level,
            include_thoughts: includeThoughts,
          }
        } else {
          googleExtra.thinking_config = {
            thinking_budget: effortToBudget[effort] ?? 8192,
            include_thoughts: includeThoughts,
          }
        }
      } else if (mode === 'budget') {
        googleExtra.thinking_config = {
          thinking_budget: isGemini25Pro ? Math.max(128, budget) : budget,
          include_thoughts: includeThoughts,
        }
      }
    } else if (capabilities.providerFamily === 'claude') {
      if (mode === 'off') {
        payload.reasoning_effort = 'none'
      } else if (mode === 'budget') {
        payload.reasoning = {
          max_tokens: Math.max(1024, budget),
        }
      } else if (mode === 'effort') {
        payload.reasoning_effort = effort
      }
    } else {
      const isOSeries = /(^|[/:_-])o[134]($|[-._])/.test(lowerModel)
      if (mode === 'effort') {
        payload.reasoning_effort = effort
      } else if (mode === 'off') {
        payload.reasoning_effort = isOSeries ? 'low' : 'none'
      } else if (mode === 'budget') {
        payload.reasoning_effort =
          budget <= 0
            ? 'none'
            : budget <= 1024
              ? 'minimal'
              : budget <= 2048
                ? 'low'
                : budget <= 8192
                  ? 'medium'
                  : budget <= 16384
                    ? 'high'
                    : budget <= 24576
                      ? 'xhigh'
                      : 'max'
      }
    }
  }

  // NOTE: relay-gemini.go expects snake_case keys under extra_body.google.image_config.
  if (
    capabilities.supportsNativeImageOutput &&
    capabilities.providerFamily === 'gemini'
  ) {
    googleExtra.image_config = {
      aspect_ratio: config.imageConfig.aspectRatio,
      ...(lowerModel.includes('gemini-2.0')
        ? {}
        : { image_size: config.imageConfig.imageSize }),
    }
  }

  if (Object.keys(googleExtra).length > 0) {
    payload.extra_body = { google: googleExtra }
  }

  const wireTools: NonNullable<ChatCompletionRequestWire['tools']> = []

  // NOTE: Send standard web_search_options across all providers so Gemini, OpenAI, Claude, OpenRouter, xAI, Qwen, and Baidu translate it natively.
  if (config.tools.webSearch) {
    payload.web_search_options = {
      search_context_size: config.tools.searchContextSize,
    }
  }

  if (capabilities.supportsGoogleTools) {
    if (config.tools.codeExecution) {
      wireTools.push({
        type: 'function',
        function: { name: 'codeExecution' },
      })
    }
    if (config.tools.urlContext) {
      wireTools.push({
        type: 'function',
        function: { name: 'urlContext' },
      })
    }
  }

  let hasCustomFunctions = false
  const declaredFunctionNames = new Set<string>()
  for (const fn of config.tools.functions) {
    if (!fn.enabled || !fn.name.trim()) continue
    let parameters: Record<string, unknown> = {
      type: 'object',
      properties: {},
    }
    try {
      const parsed: unknown = JSON.parse(fn.parametersJson)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        parameters = parsed as Record<string, unknown>
      }
    } catch {
      // Keep default empty schema if JSON is invalid
    }
    const fnName = fn.name.trim()
    wireTools.push({
      type: 'function',
      function: {
        name: fnName,
        description: fn.description.trim() || undefined,
        parameters,
      },
    })
    declaredFunctionNames.add(fnName)
    hasCustomFunctions = true
  }

  // NOTE: If a user explicitly submitted output for an undeclared historical tool call, declare a minimal stub so strict providers (e.g. Claude) do not reject the tool_result turn.
  const hasGoogleBuiltinConflict =
    capabilities.providerFamily === 'gemini' &&
    lowerModel.includes('gemini-2.0') &&
    !hasCustomFunctions &&
    (config.tools.webSearch ||
      config.tools.codeExecution ||
      config.tools.urlContext)
  let addedFallbackToolDeclarations = false
  if (!hasGoogleBuiltinConflict) {
    for (const historyName of historyToolNames) {
      if (declaredFunctionNames.has(historyName)) continue
      wireTools.push({
        type: 'function',
        function: {
          name: historyName,
          description: 'Tool previously invoked in conversation history.',
          parameters: { type: 'object', properties: {} },
        },
      })
      declaredFunctionNames.add(historyName)
      addedFallbackToolDeclarations = true
    }
  }

  if (wireTools.length > 0) {
    payload.tools = wireTools
  }
  if (hasCustomFunctions) {
    payload.tool_choice = config.tools.toolChoice
  } else if (
    addedFallbackToolDeclarations &&
    !config.tools.webSearch &&
    !config.tools.codeExecution &&
    !config.tools.urlContext
  ) {
    payload.tool_choice = 'none'
  }

  if (config.structuredOutput.mode === 'json_object') {
    payload.response_format = { type: 'json_object' }
  } else if (config.structuredOutput.mode === 'json_schema') {
    try {
      const parsed: unknown = JSON.parse(config.structuredOutput.schemaJson)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        payload.response_format = {
          type: 'json_schema',
          json_schema: {
            name: config.structuredOutput.schemaName.trim() || 'response',
            strict: config.structuredOutput.strict,
            schema: parsed as Record<string, unknown>,
          },
        }
      }
    } catch {
      // Skip invalid JSON schema
    }
  }

  return payload
}

export function normalizeImageSizeParam(
  size: string | undefined
): string | undefined {
  const trimmed = (size ?? '').trim().replaceAll('×', 'x')
  if (!trimmed || trimmed.toLowerCase() === 'auto') {
    return undefined
  }
  return trimmed
}

const IMAGE_RESPONSE_FORMAT = 'b64_json'

export function buildImageGenerationPayload(
  prompt: string,
  config: SessionConfig
): ImageGenerationRequestWire {
  const payload: ImageGenerationRequestWire = {
    model: config.model,
    prompt,
    n: Math.min(Math.max(1, config.imageConfig.n), 4),
  }
  if (supportsImageResponseFormat(config.model)) {
    payload.response_format = IMAGE_RESPONSE_FORMAT
  }
  const size = normalizeImageSizeParam(config.imageConfig.size)
  if (size) {
    payload.size = size
  }
  if (config.imageConfig.quality && config.imageConfig.quality !== 'auto') {
    payload.quality = config.imageConfig.quality
  }
  if (config.imageConfig.stream) {
    payload.stream = true
  }
  return payload
}

export async function buildImageEditFormData(
  prompt: string,
  referenceImages: PlaygroundAttachment[],
  config: SessionConfig
): Promise<FormData> {
  const formData = new FormData()
  formData.append('model', config.model)
  formData.append('prompt', prompt)
  formData.append(
    'n',
    String(Math.min(Math.max(1, config.imageConfig.n), 4))
  )
  if (supportsImageResponseFormat(config.model)) {
    formData.append('response_format', IMAGE_RESPONSE_FORMAT)
  }
  const size = normalizeImageSizeParam(config.imageConfig.size)
  if (size) {
    formData.append('size', size)
  }
  if (config.imageConfig.quality && config.imageConfig.quality !== 'auto') {
    formData.append('quality', config.imageConfig.quality)
  }
  if (config.imageConfig.stream) {
    formData.append('stream', 'true')
  }

  const fieldName = referenceImages.length > 1 ? 'image[]' : 'image'
  for (let i = 0; i < referenceImages.length; i++) {
    const att = referenceImages[i]
    const file = await dataUrlToFile(att.dataUrl, att.name || `image-${i}.png`)
    formData.append(fieldName, file)
  }

  return formData
}

export function buildImageEditJsonPayload(
  prompt: string,
  referenceImages: PlaygroundAttachment[],
  config: SessionConfig
): ImageEditJsonRequestWire {
  const base = buildImageGenerationPayload(prompt, config)
  const urls = referenceImages.map((att) => att.dataUrl).filter(Boolean)
  return {
    ...base,
    image: urls.length === 1 ? urls[0] : urls,
  }
}

export async function buildImageEditPayload(
  prompt: string,
  referenceImages: PlaygroundAttachment[],
  config: SessionConfig
): Promise<FormData | ImageEditJsonRequestWire> {
  try {
    return await buildImageEditFormData(prompt, referenceImages, config)
  } catch (err) {
    // NOTE: Fall back to JSON URL payload when browser CORS blocks fetching a remote reference image.
    const hasRemoteUrl = referenceImages.some((att) =>
      /^https?:\/\//i.test(att.dataUrl)
    )
    if (!hasRemoteUrl) {
      throw err
    }
    return buildImageEditJsonPayload(prompt, referenceImages, config)
  }
}
