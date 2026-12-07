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
export type MessageRole = 'user' | 'assistant' | 'system'

export type MessageStatus = 'loading' | 'streaming' | 'complete' | 'error'

export type ProviderFamily = 'gemini' | 'openai' | 'claude' | 'other'

export type AttachmentKind = 'image' | 'audio' | 'video' | 'file'

export interface PlaygroundAttachment {
  id: string
  kind: AttachmentKind
  name: string
  mimeType: string
  size: number
  /** Data URL (`data:...;base64,...`) or remote URL (`https://...`) */
  dataUrl: string
  /** Whether the attachment is a remote URL rather than local base64 */
  isRemoteUrl?: boolean
}

export interface GeneratedImageItem {
  id: string
  /** Data URL (`data:image/...;base64,...`) or remote URL */
  url: string
  mimeType?: string
  revisedPrompt?: string
  aspectRatio?: string
  size?: string
}

export interface MessageSource {
  href: string
  title: string
}

export interface MessageToolCall {
  id: string
  streamIndex?: number
  name: string
  arguments: string
  extraContent?: Record<string, unknown>
  status: 'streaming' | 'pending' | 'submitted' | 'ignored' | 'error'
  result?: string
}

export interface MessageUsage {
  promptTokens?: number
  completionTokens?: number
  totalTokens?: number
  reasoningTokens?: number
  durationMs?: number
}

export interface MessageVersion {
  id: string
  content: string
  attachments?: PlaygroundAttachment[]
  generatedImages?: GeneratedImageItem[]
  reasoning?: {
    content: string
    duration: number
  }
  sources?: MessageSource[]
  toolCalls?: MessageToolCall[]
  extraContent?: Record<string, unknown>
  usage?: MessageUsage
  model?: string
  status: MessageStatus
  errorCode?: string | null
  createdAt: number
}

export interface PlaygroundMessage {
  id: string
  role: MessageRole
  versions: MessageVersion[]
  activeVersionIndex: number
  createdAt: number
}

export interface ParameterEnabled {
  temperature: boolean
  top_p: boolean
  top_k: boolean
  max_tokens: boolean
  frequency_penalty: boolean
  presence_penalty: boolean
  seed: boolean
  stop: boolean
}

export type ThinkingMode = 'default' | 'off' | 'effort' | 'budget'
export type ThinkingEffort =
  | 'none'
  | 'minimal'
  | 'low'
  | 'medium'
  | 'high'
  | 'xhigh'
  | 'max'

export interface ThinkingConfig {
  mode: ThinkingMode
  effort: ThinkingEffort
  budget: number
  includeThoughts: boolean
}

export interface FunctionDeclaration {
  id: string
  name: string
  description: string
  parametersJson: string
  enabled: boolean
}

export type ToolChoiceMode = 'auto' | 'none' | 'required'

export interface ToolsConfig {
  webSearch: boolean
  searchContextSize: 'low' | 'medium' | 'high'
  codeExecution: boolean
  urlContext: boolean
  functions: FunctionDeclaration[]
  toolChoice: ToolChoiceMode
}

export type StructuredOutputMode = 'off' | 'json_object' | 'json_schema'

export interface StructuredOutputConfig {
  mode: StructuredOutputMode
  schemaName: string
  strict: boolean
  schemaJson: string
}

export interface ImageConfig {
  aspectRatio: string
  imageSize: '1K' | '2K' | '4K'
  size: string
  quality: 'auto' | 'low' | 'medium' | 'high' | 'standard' | 'hd'
  n: number
  stream: boolean
}

export type PlaygroundRequestMode = 'auto' | 'chat' | 'image'

export interface SessionConfig {
  model: string
  group: string
  requestMode?: PlaygroundRequestMode
  systemInstruction: string
  stream: boolean
  temperature: number
  top_p: number
  top_k: number
  max_tokens: number
  frequency_penalty: number
  presence_penalty: number
  seed: number | null
  stopSequences: string[]
  parameterEnabled: ParameterEnabled
  thinking: ThinkingConfig
  tools: ToolsConfig
  structuredOutput: StructuredOutputConfig
  imageConfig: ImageConfig
}

export interface PlaygroundFolder {
  id: string
  name: string
  createdAt: number
  updatedAt: number
}

export interface PlaygroundSession {
  id: string
  title: string
  folderId?: string | null
  pinned: boolean
  createdAt: number
  updatedAt: number
  config: SessionConfig
  messages: PlaygroundMessage[]
}

export interface PlaygroundModelMeta {
  model_name: string
  description?: string
  icon?: string
  vendor_id?: number
  vendor_name?: string
  vendor_icon?: string
  tags?: string
  enable_groups?: string[]
  supported_endpoint_types?: string[]
  context_length?: number
  max_output_tokens?: number
  input_modalities?: string[]
  output_modalities?: string[]
  capabilities?: string[]
  supports_native_image?: boolean
}

export interface ModelCapabilities {
  providerFamily: ProviderFamily
  supportsChat: boolean
  supportsImageApi: boolean
  supportsDualMode: boolean
  defaultRequestMode: 'chat' | 'image'
  isDedicatedImageModel: boolean
  supportsNativeImageOutput: boolean
  supportsImageGeneration: boolean
  supportsImageEdits: boolean
  supportsVision: boolean
  supportsAudioInput: boolean
  supportsVideoInput: boolean
  supportsPdfInput: boolean
  supportsGoogleTools: boolean
  supportsThinking: boolean
  contextLength?: number
  maxOutputTokens?: number
}

export interface GroupOption {
  label: string
  value: string
  ratio?: number
  desc?: string
}

// Wire protocol types

export interface ChatContentPart {
  type: 'text' | 'image_url' | 'input_audio' | 'video_url' | 'file'
  text?: string
  image_url?: {
    url: string
    detail?: 'auto' | 'low' | 'high'
  }
  input_audio?: {
    data: string
    format: string
  }
  video_url?: {
    url: string
  }
  file?: {
    filename?: string
    file_data?: string
  }
}

export interface ChatToolCallWire {
  id: string
  type: 'function'
  function: {
    name: string
    arguments: string
  }
  extra_content?: Record<string, unknown>
}

export interface ChatCompletionMessageWire {
  role: 'system' | 'user' | 'assistant' | 'tool'
  content: string | ChatContentPart[] | null
  tool_calls?: ChatToolCallWire[]
  tool_call_id?: string
  extra_content?: Record<string, unknown>
}

export interface ChatAnnotationWire {
  type: string
  url_citation?: {
    url: string
    title?: string
    start_index?: number
    end_index?: number
  }
}

export interface ChatCompletionRequestWire {
  model: string
  messages: ChatCompletionMessageWire[]
  stream: boolean
  stream_options?: {
    include_usage?: boolean
  }
  temperature?: number
  top_p?: number
  top_k?: number
  max_tokens?: number
  frequency_penalty?: number
  presence_penalty?: number
  seed?: number
  stop?: string[]
  reasoning_effort?: string
  reasoning?: {
    max_tokens?: number
    effort?: string
  }
  thinking?: {
    type: 'enabled' | 'disabled'
    budget_tokens?: number
  }
  tools?: Array<{
    type: 'function'
    function: {
      name: string
      description?: string
      parameters?: Record<string, unknown>
    }
  }>
  tool_choice?: string | Record<string, unknown>
  web_search_options?: {
    search_context_size?: 'low' | 'medium' | 'high'
  }
  response_format?: {
    type: 'json_object' | 'json_schema'
    json_schema?: {
      name: string
      strict?: boolean
      schema: Record<string, unknown>
    }
  }
  extra_body?: {
    google?: {
      thinking_config?: {
        include_thoughts?: boolean
        thinking_budget?: number
        thinking_level?: string
      }
      image_config?: {
        aspect_ratio?: string
        image_size?: string
      }
    }
  }
}

export interface ChatCompletionUsageWire {
  prompt_tokens?: number
  completion_tokens?: number
  total_tokens?: number
  completion_tokens_details?: {
    reasoning_tokens?: number
  }
}

export interface ChatCompletionChunkWire {
  id?: string
  object?: string
  created?: number
  model?: string
  choices?: Array<{
    index: number
    delta?: {
      role?: string
      content?: string | null
      reasoning_content?: string | null
      reasoning?: string | null
      tool_calls?: Array<{
        index?: number
        id?: string
        type?: string
        function?: {
          name?: string
          arguments?: string
        }
        extra_content?: Record<string, unknown>
      }>
      annotations?: ChatAnnotationWire[]
      extra_content?: Record<string, unknown>
    }
    finish_reason?: string | null
  }>
  usage?: ChatCompletionUsageWire | null
}

export interface ChatCompletionResponseWire {
  id?: string
  object?: string
  created?: number
  model?: string
  choices?: Array<{
    index: number
    message?: {
      role?: string
      content?: string | null
      reasoning_content?: string | null
      reasoning?: string | null
      tool_calls?: ChatToolCallWire[]
      annotations?: ChatAnnotationWire[]
      extra_content?: Record<string, unknown>
    }
    finish_reason?: string | null
  }>
  usage?: ChatCompletionUsageWire
  error?: {
    message?: string
    code?: string
    type?: string
  }
}

export interface ImageGenerationRequestWire {
  model: string
  prompt: string
  n?: number
  size?: string
  quality?: string
  stream?: boolean
  response_format?: 'b64_json' | 'url'
}

export interface ImageEditJsonRequestWire extends ImageGenerationRequestWire {
  image?: string | string[]
}

export interface ImageGenerationResponseWire {
  created?: number
  data?: Array<{
    b64_json?: string
    url?: string
    revised_prompt?: string
  }>
  error?: {
    message?: string
    code?: string
    type?: string
  }
}
