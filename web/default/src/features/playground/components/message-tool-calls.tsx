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
import { useMemo, useState } from 'react'
import { AlertTriangle, Ban, Play } from 'lucide-react'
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
  declaredToolNames?: string[]
  isGenerating: boolean
  isLastMessage?: boolean
  onSubmitResult: (toolCallId: string, result: string) => void
  onDismissToolCall?: (toolCallId: string) => void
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
  declaredToolNames,
  isGenerating,
  isLastMessage = true,
  onSubmitResult,
  onDismissToolCall,
  onContinue,
}: MessageToolCallsProps) {
  const { t } = useTranslation()
  const [drafts, setDrafts] = useState<Record<string, string>>({})

  const declaredSet = useMemo(
    () =>
      new Set(
        (declaredToolNames ?? []).map((n) => n.trim()).filter(Boolean)
      ),
    [declaredToolNames]
  )

  if (!toolCalls || toolCalls.length === 0) {
    return null
  }

  const isUndeclaredCall = (tc: MessageToolCall) => {
    if (tc.status === 'streaming') return false
    const trimmed = tc.name.trim()
    return !trimmed || !declaredSet.has(trimmed)
  }

  const hasPendingDeclared = toolCalls.some(
    (tc) => tc.status === 'pending' && !isUndeclaredCall(tc)
  )
  const pendingUndeclaredCalls = toolCalls.filter(
    (tc) => tc.status === 'pending' && isUndeclaredCall(tc)
  )
  const hasSubmitted = toolCalls.some((tc) => tc.status === 'submitted')

  return (
    <div className='my-2 space-y-2'>
      {toolCalls.map((tc) => {
        const undeclared = isUndeclaredCall(tc)
        const state =
          tc.status === 'streaming'
            ? 'input-streaming'
            : tc.status === 'submitted'
              ? 'output-available'
              : tc.status === 'ignored'
                ? 'output-denied'
                : tc.status === 'error'
                  ? 'output-error'
                  : undeclared
                    ? 'output-denied'
                    : 'approval-requested'

        const defaultResponse = undeclared
          ? '{"error": "Tool is not available"}'
          : '{"status": "ok"}'
        const draftValue = drafts[tc.id] ?? tc.result ?? defaultResponse

        return (
          <Tool
            key={tc.id}
            defaultOpen={tc.status === 'pending' && !undeclared}
          >
            <ToolHeader
              title={
                undeclared
                  ? `${tc.name || t('Function Call')} (${t('Undeclared tool')})`
                  : tc.name || t('Function Call')
              }
              type={`tool-${tc.name || 'function'}`}
              state={state}
            />
            <ToolContent>
              {undeclared && tc.status === 'pending' && (
                <div className='border-border/50 bg-amber-500/10 text-amber-700 dark:text-amber-300 flex items-start gap-2 border-b px-4 py-2.5 text-xs'>
                  <AlertTriangle className='mt-0.5 size-3.5 shrink-0' />
                  <span>
                    {t(
                      'This tool was not defined in Studio Settings. Dismiss it or continue chatting normally.'
                    )}
                  </span>
                </div>
              )}

              <ToolInput input={safeParseJson(tc.arguments)} />

              {tc.status === 'pending' && (
                <div className='border-border/50 space-y-2 border-t p-4'>
                  <label className='text-muted-foreground block text-xs font-medium tracking-wide uppercase'>
                    {undeclared
                      ? t('Mock Tool Response (optional)')
                      : t('Mock Tool Response (JSON or Text)')}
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
                  <div className='flex items-center justify-end gap-2'>
                    {undeclared && onDismissToolCall && (
                      <Button
                        size='sm'
                        variant='ghost'
                        disabled={isGenerating}
                        onClick={() => onDismissToolCall(tc.id)}
                        className='h-7 gap-1 text-xs'
                      >
                        <Ban className='size-3.5' />
                        <span>{t('Dismiss')}</span>
                      </Button>
                    )}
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

              {tc.status === 'ignored' && (
                <div className='border-border/50 text-muted-foreground border-t px-4 py-2.5 text-xs'>
                  {t(
                    'Ignored undeclared tool call. It will not be sent in future turns.'
                  )}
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

      {!hasPendingDeclared &&
        !hasSubmitted &&
        pendingUndeclaredCalls.length > 0 &&
        onDismissToolCall && (
          <div className='flex items-center justify-between gap-2 rounded-lg border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-xs'>
            <div className='flex items-center gap-2 text-amber-700 dark:text-amber-300'>
              <AlertTriangle className='size-3.5 shrink-0' />
              <span>
                {t(
                  'Model called an undeclared tool. You can ignore it and continue chatting.'
                )}
              </span>
            </div>
            <Button
              size='sm'
              variant='outline'
              disabled={isGenerating}
              onClick={() => {
                for (const tc of pendingUndeclaredCalls) {
                  onDismissToolCall(tc.id)
                }
              }}
              className='h-7 shrink-0 gap-1 rounded-full text-xs'
            >
              <Ban className='size-3' />
              <span>{t('Dismiss')}</span>
            </Button>
          </div>
        )}

      {(hasPendingDeclared || (hasSubmitted && isLastMessage)) && (
        <div className='flex justify-end'>
          <Button
            size='sm'
            disabled={isGenerating}
            onClick={() => {
              // Auto-save any unsaved pending declared drafts before continuing
              for (const tc of toolCalls) {
                if (tc.status === 'pending' && !isUndeclaredCall(tc)) {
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
