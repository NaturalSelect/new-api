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
import { useState } from 'react'
import { Play } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import {
  Tool,
  ToolContent,
  ToolHeader,
  ToolInput,
  ToolOutput,
} from '@/components/ai-elements/tool'
import type { MessageToolCall } from '../types'

interface MessageToolCallsProps {
  toolCalls: MessageToolCall[]
  isGenerating: boolean
  isLastMessage?: boolean
  onSubmitResult: (toolCallId: string, result: string) => void
  onContinue: () => void
}

function safeParseJson(raw: string): unknown {
  if (!raw.trim()) return {}
  try {
    return JSON.parse(raw)
  } catch {
    return { raw }
  }
}

export function MessageToolCalls({
  toolCalls,
  isGenerating,
  isLastMessage = true,
  onSubmitResult,
  onContinue,
}: MessageToolCallsProps) {
  const { t } = useTranslation()
  const [drafts, setDrafts] = useState<Record<string, string>>({})

  if (!toolCalls || toolCalls.length === 0) {
    return null
  }

  const hasPending = toolCalls.some((tc) => tc.status === 'pending')
  const allSubmitted = toolCalls.every((tc) => tc.status === 'submitted')

  return (
    <div className='my-2 space-y-2'>
      {toolCalls.map((tc) => {
        const state =
          tc.status === 'streaming'
            ? 'input-streaming'
            : tc.status === 'submitted'
              ? 'output-available'
              : tc.status === 'error'
                ? 'output-error'
                : 'approval-requested'

        const draftValue = drafts[tc.id] ?? tc.result ?? '{"status": "ok"}'

        return (
          <Tool key={tc.id} defaultOpen={tc.status === 'pending'}>
            <ToolHeader
              title={tc.name || t('Function Call')}
              type={`tool-${tc.name || 'function'}`}
              state={state}
            />
            <ToolContent>
              <ToolInput input={safeParseJson(tc.arguments)} />

              {tc.status === 'pending' && (
                <div className='border-border/50 space-y-2 border-t p-4'>
                  <label className='text-muted-foreground block text-xs font-medium tracking-wide uppercase'>
                    {t('Mock Tool Response (JSON or Text)')}
                  </label>
                  <Textarea
                    value={draftValue}
                    onChange={(e) =>
                      setDrafts((prev) => ({
                        ...prev,
                        [tc.id]: e.target.value,
                      }))
                    }
                    rows={3}
                    className='font-mono text-xs'
                    placeholder='{"result": "..."}'
                  />
                  <div className='flex justify-end'>
                    <Button
                      size='sm'
                      variant='secondary'
                      disabled={isGenerating}
                      onClick={() => onSubmitResult(tc.id, draftValue)}
                      className='h-7 text-xs'
                    >
                      {t('Save Tool Output')}
                    </Button>
                  </div>
                </div>
              )}

              {tc.status === 'submitted' && (
                <ToolOutput
                  output={safeParseJson(tc.result ?? '{}')}
                  errorText={undefined}
                />
              )}
            </ToolContent>
          </Tool>
        )
      })}

      {(hasPending || (allSubmitted && isLastMessage)) && (
        <div className='flex justify-end'>
          <Button
            size='sm'
            disabled={isGenerating}
            onClick={() => {
              // Auto-save any unsaved pending drafts before continuing
              for (const tc of toolCalls) {
                if (tc.status === 'pending') {
                  onSubmitResult(
                    tc.id,
                    drafts[tc.id] ?? tc.result ?? '{"status": "ok"}'
                  )
                }
              }
              onContinue()
            }}
            className='gap-1.5 rounded-full text-xs'
          >
            <Play className='size-3.5' />
            <span>{t('Submit Tool Output & Continue')}</span>
          </Button>
        </div>
      )}
    </div>
  )
}
