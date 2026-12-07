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
import { memo, useState } from 'react'
import {
  FileText,
  Film,
  Music,
  Sparkles,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Loader } from '@/components/ai-elements/loader'
import {
  Reasoning,
  ReasoningContent,
  ReasoningTrigger,
} from '@/components/ai-elements/reasoning'
import { Response } from '@/components/ai-elements/response'
import { Shimmer } from '@/components/ai-elements/shimmer'
import {
  Source,
  Sources,
  SourcesContent,
  SourcesTrigger,
} from '@/components/ai-elements/sources'
import { MESSAGE_STATUS } from '../constants'
import { formatFileSize } from '../lib/media-utils'
import { resolveModelIcon } from '../lib/model-capabilities'
import { getActiveVersion } from '../store/use-playground-store'
import type {
  PlaygroundAttachment,
  PlaygroundMessage,
  PlaygroundModelMeta,
} from '../types'
import type { LightboxImage } from './image-lightbox'
import { MessageActions } from './message-actions'
import { MessageError } from './message-error'
import { MessageImageGallery } from './message-image-gallery'
import { MessageToolCalls } from './message-tool-calls'

interface MessageItemProps {
  message: PlaygroundMessage
  modelMetaMap: Map<string, PlaygroundModelMeta>
  declaredToolNames: string[]
  isGenerating: boolean
  isLastMessage: boolean
  onRegenerate: (messageId: string) => void
  onSaveEdit: (messageId: string, content: string, resubmit: boolean) => void
  onDelete: (messageId: string) => void
  onSelectVersion: (messageId: string, versionIndex: number) => void
  onPreviewImage: (images: LightboxImage[], index: number) => void
  onRemixImage: (url: string) => void
  onSubmitToolResult: (
    messageId: string,
    versionId: string,
    toolCallId: string,
    result: string
  ) => void
  onDismissToolCall: (
    messageId: string,
    versionId: string,
    toolCallId: string
  ) => void
  onContinueToolCalls: (messageId: string) => void
}

function AttachmentList({
  attachments,
  onPreview,
}: {
  attachments: PlaygroundAttachment[]
  onPreview: (images: LightboxImage[], index: number) => void
}) {
  if (!attachments || attachments.length === 0) return null

  const imageAttachments = attachments.filter((att) => att.kind === 'image')
  const lightboxImages: LightboxImage[] = imageAttachments.map((att) => ({
    url: att.dataUrl,
    alt: att.name,
  }))
  let imageCursor = 0

  return (
    <div className='mb-2 flex flex-wrap justify-end gap-2'>
      {attachments.map((att) => {
        if (att.kind === 'image') {
          const currentImageIndex = imageCursor++
          return (
            <button
              key={att.id}
              type='button'
              onClick={() => onPreview(lightboxImages, currentImageIndex)}
              className='border-border/60 bg-background/60 group relative overflow-hidden rounded-xl border'
            >
              <img
                src={att.dataUrl}
                alt={att.name}
                className='h-24 w-24 object-cover transition-transform group-hover:scale-105'
              />
            </button>
          )
        }

        if (att.kind === 'audio') {
          return (
            <div
              key={att.id}
              className='border-border/60 bg-background/80 flex max-w-xs flex-col gap-1 rounded-xl border px-3 py-2 text-xs'
            >
              <div className='flex items-center gap-1.5 font-medium'>
                <Music className='text-primary size-3.5 shrink-0' />
                <span className='truncate'>{att.name}</span>
              </div>
              <audio controls src={att.dataUrl} className='h-7 w-52' />
            </div>
          )
        }

        const Icon = att.kind === 'video' ? Film : FileText
        return (
          <div
            key={att.id}
            className='border-border/60 bg-background/80 flex max-w-[220px] items-center gap-2 rounded-xl border px-3 py-2 text-xs'
          >
            <Icon className='text-primary size-4 shrink-0' />
            <div className='min-w-0'>
              <div className='truncate font-medium'>{att.name}</div>
              {att.size > 0 && (
                <div className='text-muted-foreground text-[10px]'>
                  {formatFileSize(att.size)}
                </div>
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}

export const MessageItem = memo(function MessageItem({
  message,
  modelMetaMap,
  declaredToolNames,
  isGenerating,
  isLastMessage,
  onRegenerate,
  onSaveEdit,
  onDelete,
  onSelectVersion,
  onPreviewImage,
  onRemixImage,
  onSubmitToolResult,
  onDismissToolCall,
  onContinueToolCalls,
}: MessageItemProps) {
  const { t } = useTranslation()
  const [isEditing, setIsEditing] = useState(false)
  const [draftContent, setDraftContent] = useState('')

  const version = getActiveVersion(message)
  const isUser = message.role === 'user'
  const isLoading = version.status === MESSAGE_STATUS.LOADING
  const isStreaming = version.status === MESSAGE_STATUS.STREAMING
  const isError = version.status === MESSAGE_STATUS.ERROR

  const startEdit = () => {
    setDraftContent(version.content)
    setIsEditing(true)
  }

  const cancelEdit = () => {
    setIsEditing(false)
    setDraftContent('')
  }

  const commitEdit = (resubmit: boolean) => {
    const trimmed = draftContent.trim()
    if (!trimmed && !(version.attachments?.length)) return
    setIsEditing(false)
    onSaveEdit(message.id, trimmed, resubmit)
  }

  const modelId = version.model || ''
  const modelMeta = modelId ? modelMetaMap.get(modelId) : undefined
  const modelIcon = modelId ? resolveModelIcon(modelId, modelMeta) : null

  const usageSummary = (() => {
    const u = version.usage
    if (!u) return null
    const parts: string[] = []
    if (u.totalTokens) {
      parts.push(`${u.totalTokens.toLocaleString()} ${t('tokens')}`)
    } else if (u.promptTokens || u.completionTokens) {
      parts.push(
        `${((u.promptTokens ?? 0) + (u.completionTokens ?? 0)).toLocaleString()} ${t('tokens')}`
      )
    }
    if (u.reasoningTokens) {
      parts.push(`${u.reasoningTokens.toLocaleString()} ${t('thought')}`)
    }
    if (u.durationMs && u.durationMs > 0) {
      parts.push(`${(u.durationMs / 1000).toFixed(1)}s`)
    }
    return parts.length > 0 ? parts.join(' · ') : null
  })()

  if (isUser) {
    return (
      <div className='group flex flex-col items-end gap-1'>
        {version.attachments && version.attachments.length > 0 && (
          <AttachmentList
            attachments={version.attachments}
            onPreview={onPreviewImage}
          />
        )}

        {isEditing ? (
          <div className='border-border bg-card w-full max-w-2xl space-y-2 rounded-2xl border p-3'>
            <Textarea
              autoFocus
              value={draftContent}
              onChange={(e) => setDraftContent(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault()
                  cancelEdit()
                } else if (
                  e.key === 'Enter' &&
                  (e.metaKey || e.ctrlKey) &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault()
                  commitEdit(!isGenerating)
                }
              }}
              rows={3}
              className='min-h-[72px] resize-y text-sm'
            />
            <div className='flex items-center justify-end gap-2'>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={cancelEdit}
                className='h-7 rounded-full text-xs'
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => commitEdit(false)}
                className='h-7 rounded-full text-xs'
              >
                {t('Save')}
              </Button>
              <Button
                type='button'
                size='sm'
                onClick={() => commitEdit(true)}
                className='h-7 rounded-full text-xs'
              >
                {t('Save & Submit')}
              </Button>
            </div>
          </div>
        ) : (
          version.content && (
            <div className='bg-secondary text-secondary-foreground max-w-[85%] rounded-3xl rounded-tr-md px-4 py-2.5 text-sm leading-relaxed whitespace-pre-wrap break-words sm:max-w-[78%]'>
              {version.content}
            </div>
          )
        )}

        {!isEditing && (
          <MessageActions
            message={message}
            onEdit={startEdit}
            onDelete={() => onDelete(message.id)}
            isGenerating={isGenerating}
            className='mr-1'
          />
        )}
      </div>
    )
  }

  // Assistant turn — open Gemini-style canvas with subtle vendor icon avatar
  return (
    <div className='group flex items-start gap-3'>
      <div className='border-border/70 bg-card mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full border'>
        {modelIcon?.icon ? (
          getLobeIcon(modelIcon.icon, 16)
        ) : (
          <Sparkles className='text-primary size-3.5' />
        )}
      </div>

      <div className='min-w-0 flex-1 space-y-2'>
        {/* Loading or empty-stream phase */}
        {(isLoading ||
          (isStreaming &&
            !version.content &&
            !version.reasoning?.content &&
            !(version.generatedImages && version.generatedImages.length > 0) &&
            !(version.toolCalls && version.toolCalls.length > 0))) && (
          <div className='text-muted-foreground flex items-center gap-2 py-1 text-sm'>
            <Loader size={14} />
            <Shimmer duration={1.5}>{t('Thinking...')}</Shimmer>
          </div>
        )}

        {/* Collapsible Reasoning */}
        {version.reasoning?.content && (
          <Reasoning
            className='mb-2'
            isStreaming={isStreaming && !version.content}
            defaultOpen={isStreaming}
            duration={version.reasoning.duration}
          >
            <ReasoningTrigger />
            <ReasoningContent>{version.reasoning.content}</ReasoningContent>
          </Reasoning>
        )}

        {/* Function Calls */}
        {version.toolCalls && version.toolCalls.length > 0 && (
          <MessageToolCalls
            toolCalls={version.toolCalls}
            declaredToolNames={declaredToolNames}
            isGenerating={isGenerating}
            isLastMessage={isLastMessage}
            onSubmitResult={(toolCallId, result) =>
              onSubmitToolResult(message.id, version.id, toolCallId, result)
            }
            onDismissToolCall={(toolCallId) =>
              onDismissToolCall(message.id, version.id, toolCallId)
            }
            onContinue={() => onContinueToolCalls(message.id)}
          />
        )}

        {/* Generated Images Gallery */}
        {version.generatedImages && version.generatedImages.length > 0 && (
          <div className='space-y-1.5'>
            <MessageImageGallery
              images={version.generatedImages}
              onPreview={onPreviewImage}
              onRemix={onRemixImage}
            />
            {isStreaming && !version.content && (
              <div className='text-muted-foreground flex items-center gap-2 text-xs'>
                <Loader size={12} />
                <Shimmer duration={1.5}>{t('Generating...')}</Shimmer>
              </div>
            )}
          </div>
        )}

        {/* Error Alert */}
        {isError && <MessageError version={version} />}

        {/* Text / Markdown Response */}
        {!isError && !isLoading && (
          <>
            {isEditing ? (
              <div className='border-border bg-card space-y-2 rounded-2xl border p-3'>
                <Textarea
                  autoFocus
                  value={draftContent}
                  onChange={(e) => setDraftContent(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault()
                      cancelEdit()
                    } else if (
                      e.key === 'Enter' &&
                      (e.metaKey || e.ctrlKey) &&
                      !e.nativeEvent.isComposing
                    ) {
                      e.preventDefault()
                      commitEdit(false)
                    }
                  }}
                  rows={5}
                  className='min-h-[100px] resize-y text-sm'
                />
                <div className='flex items-center justify-end gap-2'>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={cancelEdit}
                    className='h-7 rounded-full text-xs'
                  >
                    {t('Cancel')}
                  </Button>
                  <Button
                    type='button'
                    size='sm'
                    onClick={() => commitEdit(false)}
                    className='h-7 rounded-full text-xs'
                  >
                    {t('Save')}
                  </Button>
                </div>
              </div>
            ) : (
              version.content && (
                <div
                  className={cn(
                    'prose prose-sm dark:prose-invert max-w-none text-sm leading-relaxed'
                  )}
                >
                  <Response>{version.content}</Response>
                </div>
              )
            )}
          </>
        )}

        {/* Grounding / URL Context Citations */}
        {version.sources && version.sources.length > 0 && (
          <Sources className='mt-2 mb-1'>
            <SourcesTrigger count={version.sources.length} />
            <SourcesContent>
              {version.sources.map((src) => (
                <Source key={src.href} href={src.href} title={src.title} />
              ))}
            </SourcesContent>
          </Sources>
        )}

        {/* Footer: Actions + Usage / Latency metadata */}
        {!isLoading && !isEditing && (
          <div className='flex flex-wrap items-center justify-between gap-2 pt-0.5'>
            <MessageActions
              message={message}
              onRegenerate={() => onRegenerate(message.id)}
              onEdit={startEdit}
              onDelete={() => onDelete(message.id)}
              onSelectVersion={(idx) => onSelectVersion(message.id, idx)}
              isGenerating={isGenerating}
              alwaysVisible={isLastMessage || message.versions.length > 1}
            />
            {usageSummary && !isStreaming && (
              <span className='text-muted-foreground/80 text-[11px] tabular-nums'>
                {usageSummary}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  )
})
