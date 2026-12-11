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
import type { ParameterEnabled, SessionConfig, ThinkingEffort } from './types'

export const MESSAGE_STATUS = {
  LOADING: 'loading',
  STREAMING: 'streaming',
  COMPLETE: 'complete',
  ERROR: 'error',
} as const

export const API_ENDPOINTS = {
  CHAT_COMPLETIONS: '/pg/chat/completions',
  IMAGES_GENERATIONS: '/pg/images/generations',
  IMAGES_EDITS: '/pg/images/edits',
  USER_MODELS: '/api/user/models',
  USER_MODELS_META: '/api/user/models/meta',
  USER_GROUPS: '/api/user/self/groups',
  PLAYGROUND_SESSIONS: '/api/user/playground/sessions',
  PLAYGROUND_FOLDERS: '/api/user/playground/folders',
} as const

export const THINKING_EFFORT_OPTIONS: readonly ThinkingEffort[] = [
  'none',
  'minimal',
  'low',
  'medium',
  'high',
  'xhigh',
  'max',
] as const

export const DEFAULT_GROUP = 'default' as const

export const MAX_ATTACHMENT_SIZE_BYTES = 20 * 1024 * 1024 // 20 MB

export const DEFAULT_PARAMETER_ENABLED: ParameterEnabled = {
  temperature: false,
  top_p: false,
  top_k: false,
  max_tokens: false,
  frequency_penalty: false,
  presence_penalty: false,
  seed: false,
  stop: false,
}

export const DEFAULT_SCHEMA_TEMPLATE = JSON.stringify(
  {
    type: 'object',
    properties: {
      summary: { type: 'string', description: 'Short summary' },
      items: {
        type: 'array',
        items: { type: 'string' },
      },
    },
    required: ['summary', 'items'],
    additionalProperties: false,
  },
  null,
  2
)

export const DEFAULT_FUNCTION_PARAMETERS_TEMPLATE = JSON.stringify(
  {
    type: 'object',
    properties: {
      location: { type: 'string', description: 'City and country' },
    },
    required: ['location'],
  },
  null,
  2
)

export function createDefaultSessionConfig(
  overrides?: Partial<SessionConfig>
): SessionConfig {
  return {
    model: '',
    group: DEFAULT_GROUP,
    requestMode: 'auto',
    systemInstruction: '',
    stream: true,
    temperature: 1.0,
    top_p: 0.95,
    top_k: 40,
    max_tokens: 32000,
    frequency_penalty: 0,
    presence_penalty: 0,
    seed: null,
    stopSequences: [],
    parameterEnabled: { ...DEFAULT_PARAMETER_ENABLED },
    thinking: {
      mode: 'default',
      effort: 'medium',
      budget: 8192,
      includeThoughts: true,
    },
    tools: {
      webSearch: false,
      searchContextSize: 'medium',
      codeExecution: false,
      urlContext: false,
      functions: [],
      toolChoice: 'auto',
    },
    structuredOutput: {
      mode: 'off',
      schemaName: 'response',
      strict: true,
      schemaJson: DEFAULT_SCHEMA_TEMPLATE,
    },
    imageConfig: {
      aspectRatio: '1:1',
      imageSize: '1K',
      size: 'auto',
      quality: 'auto',
      n: 1,
      stream: false,
    },
    ...overrides,
  }
}

// Legacy localStorage keys for one-time migration into IndexedDB
export const LEGACY_STORAGE_KEYS = {
  CONFIG: 'playground_config',
  MESSAGES: 'playground_messages',
  PARAMETER_ENABLED: 'playground_parameter_enabled',
} as const

export const IMAGE_ASPECT_RATIOS = [
  '1:1',
  '16:9',
  '9:16',
  '4:3',
  '3:4',
  '3:2',
  '2:3',
  '21:9',
] as const

export const GEMINI_IMAGE_RESOLUTIONS = ['1K', '2K', '4K'] as const

export const DEDICATED_IMAGE_SIZES = [
  'auto',
  '1024x1024',
  '1536x1024',
  '1024x1536',
  '1792x1024',
  '1024x1792',
  '2048x2048',
  '2560x1440',
  '1440x2560',
  '2K',
  '4K',
] as const

export const DEDICATED_IMAGE_QUALITIES = [
  'auto',
  'low',
  'medium',
  'high',
  'standard',
  'hd',
] as const

export const MESSAGE_ACTION_BUTTON_STYLES = {
  BASE: 'size-7 text-muted-foreground hover:text-foreground',
  DELETE: 'size-7 text-muted-foreground hover:text-destructive',
  ICON: 'size-3.5',
} as const
