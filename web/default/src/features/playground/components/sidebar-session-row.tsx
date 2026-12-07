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
import type { MutableRefObject, RefObject } from 'react'
import {
  Check,
  Folder,
  FolderInput,
  FolderOutput,
  Loader2,
  MessageSquare,
  MoreHorizontal,
  Pencil,
  Pin,
  PinOff,
  Square,
  Trash2,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import type { PlaygroundFolder, PlaygroundSession } from '../types'

export const PLAYGROUND_SESSION_DRAG_MIME = 'application/x-playground-session-id'

interface SidebarSessionRowProps {
  session: PlaygroundSession
  folders: PlaygroundFolder[]
  isActive: boolean
  isRunning: boolean
  isEditing: boolean
  isDragging?: boolean
  editingTitle: string
  renameInputRef: RefObject<HTMLInputElement | null>
  suppressMenuReturnFocusRef: MutableRefObject<boolean>
  onSelect: (sessionId: string) => void
  onStop: (sessionId: string) => void
  onTogglePin: (sessionId: string) => void
  onStartRename: (session: PlaygroundSession) => void
  onEditingTitleChange: (value: string) => void
  onCommitRename: () => void
  onCancelRename: () => void
  onMoveToFolder: (sessionId: string, folderId: string | null) => void
  onDelete: (sessionId: string) => void
  onDragSessionStart: (sessionId: string) => void
  onDragSessionEnd: () => void
}

export function SidebarSessionRow({
  session,
  folders,
  isActive,
  isRunning,
  isEditing,
  isDragging = false,
  editingTitle,
  renameInputRef,
  suppressMenuReturnFocusRef,
  onSelect,
  onStop,
  onTogglePin,
  onStartRename,
  onEditingTitleChange,
  onCommitRename,
  onCancelRename,
  onMoveToFolder,
  onDelete,
  onDragSessionStart,
  onDragSessionEnd,
}: SidebarSessionRowProps) {
  const { t } = useTranslation()
  const displayTitle = session.title || t('New Chat')
  const showMoveMenu = folders.length > 0 || Boolean(session.folderId)

  return (
    <div
      draggable={!isEditing}
      onDragStart={(e) => {
        if (isEditing) {
          e.preventDefault()
          return
        }
        e.dataTransfer.setData(PLAYGROUND_SESSION_DRAG_MIME, session.id)
        e.dataTransfer.setData('text/plain', session.id)
        e.dataTransfer.effectAllowed = 'move'
        onDragSessionStart(session.id)
      }}
      onDragEnd={onDragSessionEnd}
      className={cn(
        'group relative flex items-center gap-1.5 rounded-full px-2.5 py-1.5 text-sm transition-colors',
        isActive
          ? 'bg-accent text-accent-foreground font-medium'
          : 'text-foreground/80 hover:bg-accent/50',
        isDragging && 'opacity-50'
      )}
    >
      {isEditing ? (
        <Input
          ref={renameInputRef}
          autoFocus
          value={editingTitle}
          onChange={(e) => onEditingTitleChange(e.target.value)}
          onBlur={onCommitRename}
          onKeyDown={(e) => {
            if (
              e.key === 'Enter' &&
              !e.nativeEvent.isComposing &&
              e.keyCode !== 229
            ) {
              e.preventDefault()
              onCommitRename()
            }
            if (e.key === 'Escape') {
              e.preventDefault()
              onCancelRename()
            }
          }}
          className='h-6 flex-1 rounded px-1.5 text-xs'
        />
      ) : (
        <>
          <button
            type='button'
            onClick={() => onSelect(session.id)}
            className='flex min-w-0 flex-1 items-center gap-2 text-left'
          >
            {isRunning ? (
              <Loader2 className='text-primary size-3.5 shrink-0 animate-spin' />
            ) : session.pinned ? (
              <Pin className='text-primary size-3.5 shrink-0' />
            ) : (
              <MessageSquare className='text-muted-foreground size-3.5 shrink-0' />
            )}
            <span className='truncate text-xs'>{displayTitle}</span>
          </button>
          {isRunning && (
            <Button
              variant='ghost'
              size='icon-xs'
              onClick={(e) => {
                e.stopPropagation()
                onStop(session.id)
              }}
              title={t('Stop generation')}
              aria-label={t('Stop generation')}
              className='text-destructive hover:bg-destructive/10 hover:text-destructive size-6 shrink-0 rounded-full'
            >
              <Square className='size-3 fill-current' />
            </Button>
          )}
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon-xs'
                  className={cn(
                    'size-6 shrink-0 rounded-full opacity-0 transition-opacity group-hover:opacity-100 focus:opacity-100',
                    isActive && 'opacity-70'
                  )}
                  aria-label={t('Session actions')}
                />
              }
            >
              <MoreHorizontal className='size-3.5' />
            </DropdownMenuTrigger>
            <DropdownMenuContent
              align='end'
              className='w-40'
              finalFocus={() => {
                // NOTE: Prevent menu unmount from returning focus to the composer and blurring the rename input.
                if (suppressMenuReturnFocusRef.current) {
                  suppressMenuReturnFocusRef.current = false
                  return false
                }
                return true
              }}
            >
              <DropdownMenuItem onClick={() => onTogglePin(session.id)}>
                {session.pinned ? (
                  <>
                    <PinOff className='size-3.5' />
                    <span>{t('Unpin')}</span>
                  </>
                ) : (
                  <>
                    <Pin className='size-3.5' />
                    <span>{t('Pin')}</span>
                  </>
                )}
              </DropdownMenuItem>
              {showMoveMenu && (
                <DropdownMenuSub>
                  <DropdownMenuSubTrigger>
                    <FolderInput className='size-3.5' />
                    <span>{t('Move to folder')}</span>
                  </DropdownMenuSubTrigger>
                  <DropdownMenuSubContent className='w-44'>
                    {folders.map((folder) => {
                      const isCurrent = session.folderId === folder.id
                      return (
                        <DropdownMenuItem
                          key={folder.id}
                          onClick={() => onMoveToFolder(session.id, folder.id)}
                          className='flex items-center gap-2'
                        >
                          <Folder className='size-3.5 shrink-0' />
                          <span className='min-w-0 flex-1 truncate'>
                            {folder.name}
                          </span>
                          {isCurrent && (
                            <Check className='text-primary size-3.5 shrink-0' />
                          )}
                        </DropdownMenuItem>
                      )
                    })}
                    {session.folderId && (
                      <>
                        {folders.length > 0 && <DropdownMenuSeparator />}
                        <DropdownMenuItem
                          onClick={() => onMoveToFolder(session.id, null)}
                        >
                          <FolderOutput className='size-3.5 shrink-0' />
                          <span>{t('Remove from folder')}</span>
                        </DropdownMenuItem>
                      </>
                    )}
                  </DropdownMenuSubContent>
                </DropdownMenuSub>
              )}
              <DropdownMenuItem onClick={() => onStartRename(session)}>
                <Pencil className='size-3.5' />
                <span>{t('Rename')}</span>
              </DropdownMenuItem>
              <DropdownMenuItem
                variant='destructive'
                onClick={() => onDelete(session.id)}
              >
                <Trash2 className='size-3.5' />
                <span>{t('Delete')}</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </>
      )}
    </div>
  )
}
