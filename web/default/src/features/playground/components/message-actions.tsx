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
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Edit,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { Button } from '@/components/ui/button'
import { TooltipProvider } from '@/components/ui/tooltip'
import { MESSAGE_STATUS } from '../constants'
import { useMessageActionGuard } from '../hooks/use-message-action-guard'
import { getActiveVersion } from '../store/use-playground-store'
import type { PlaygroundMessage } from '../types'
import { MessageActionButton } from './message-action-button'

interface MessageActionsProps {
  message: PlaygroundMessage
  onRegenerate?: () => void
  onEdit?: () => void
  onDelete?: () => void
  onSelectVersion?: (index: number) => void
  isGenerating?: boolean
  alwaysVisible?: boolean
  className?: string
}

export function MessageActions({
  message,
  onRegenerate,
  onEdit,
  onDelete,
  onSelectVersion,
  isGenerating = false,
  alwaysVisible = false,
  className = '',
}: MessageActionsProps) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard()
  const { guardAction } = useMessageActionGuard(isGenerating)

  const version = getActiveVersion(message)
  const isAssistant = message.role === 'assistant'
  const isLoading =
    version.status === MESSAGE_STATUS.LOADING ||
    version.status === MESSAGE_STATUS.STREAMING
  const content = version.content || ''
  const isCopied = Boolean(content) && copiedText === content
  const versionCount = message.versions.length

  const handleCopy = () => {
    if (!content) {
      toast.warning(t('No content to copy'))
      return
    }
    copyToClipboard(content)
  }

  const handleRegenerate = guardAction(() => onRegenerate?.())
  const handleEdit = guardAction(() => onEdit?.())
  const handleDelete = guardAction(() => onDelete?.())

  const visibilityClass = alwaysVisible
    ? 'opacity-100'
    : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-md:opacity-100'

  return (
    <TooltipProvider delay={300}>
      <div
        className={`flex items-center gap-0.5 transition-opacity ${visibilityClass} ${className}`}
      >
        {versionCount > 1 && onSelectVersion && (
          <div className='text-muted-foreground mr-1 flex items-center gap-0.5 text-xs'>
            <Button
              type='button'
              variant='ghost'
              size='icon-xs'
              disabled={message.activeVersionIndex <= 0}
              onClick={() => onSelectVersion(message.activeVersionIndex - 1)}
              aria-label={t('Previous version')}
              className='size-6 rounded-full'
            >
              <ChevronLeft className='size-3.5' />
            </Button>
            <span className='min-w-8 text-center tabular-nums'>
              {message.activeVersionIndex + 1} / {versionCount}
            </span>
            <Button
              type='button'
              variant='ghost'
              size='icon-xs'
              disabled={message.activeVersionIndex >= versionCount - 1}
              onClick={() => onSelectVersion(message.activeVersionIndex + 1)}
              aria-label={t('Next version')}
              className='size-6 rounded-full'
            >
              <ChevronRight className='size-3.5' />
            </Button>
          </div>
        )}

        {content && (
          <MessageActionButton
            icon={isCopied ? Check : Copy}
            label={isCopied ? t('Copied!') : t('Copy')}
            onClick={handleCopy}
            className={isCopied ? 'text-green-600' : ''}
          />
        )}

        {isAssistant && !isLoading && onRegenerate && (
          <MessageActionButton
            icon={RefreshCw}
            label={t('Regenerate')}
            onClick={handleRegenerate}
            disabled={isGenerating}
          />
        )}

        {!isLoading && onEdit && (
          <MessageActionButton
            icon={Edit}
            label={t('Edit')}
            onClick={handleEdit}
            disabled={isGenerating}
          />
        )}

        {onDelete && (
          <MessageActionButton
            icon={Trash2}
            label={t('Delete')}
            onClick={handleDelete}
            disabled={isGenerating}
            variant='destructive'
          />
        )}
      </div>
    </TooltipProvider>
  )
}
