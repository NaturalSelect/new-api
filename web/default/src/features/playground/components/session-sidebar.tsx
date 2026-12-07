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
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertCircle,
  Cloud,
  CloudOff,
  Download,
  Loader2,
  MessageSquare,
  MoreHorizontal,
  PanelLeftClose,
  Pencil,
  Pin,
  PinOff,
  Plus,
  RefreshCw,
  Search,
  Square,
  Trash2,
  Upload,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { useIsMobile } from '@/hooks/use-mobile'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  exportSessionsJson,
  importSessionsJson,
} from '../lib/session-storage'
import { usePlaygroundStore } from '../store/use-playground-store'
import type { PlaygroundSession } from '../types'

interface SessionSidebarProps {
  runningSessionIds: ReadonlySet<string>
  onStopSession: (sessionId: string) => void
  onStopAll: () => void
  onDeleteSession: (sessionId: string) => void
}

type SessionBucket = 'pinned' | 'today' | 'yesterday' | 'week' | 'older'

function getSessionBucket(session: PlaygroundSession): SessionBucket {
  if (session.pinned) return 'pinned'
  const now = new Date()
  const startOfToday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate()
  ).getTime()
  const oneDay = 24 * 60 * 60 * 1000
  if (session.updatedAt >= startOfToday) return 'today'
  if (session.updatedAt >= startOfToday - oneDay) return 'yesterday'
  if (session.updatedAt >= startOfToday - 7 * oneDay) return 'week'
  return 'older'
}

export function SessionSidebar({
  runningSessionIds,
  onStopSession,
  onStopAll,
  onDeleteSession,
}: SessionSidebarProps) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()

  const sessions = usePlaygroundStore((s) => s.sessions)
  const activeSessionId = usePlaygroundStore((s) => s.activeSessionId)
  const currentUserId = usePlaygroundStore((s) => s.currentUserId)
  const syncStatus = usePlaygroundStore((s) => s.syncStatus)
  const syncError = usePlaygroundStore((s) => s.syncError)
  const syncWithServer = usePlaygroundStore((s) => s.syncWithServer)
  const ensureAllSessionsLoaded = usePlaygroundStore(
    (s) => s.ensureAllSessionsLoaded
  )
  const sidebarOpen = usePlaygroundStore((s) => s.sidebarOpen)
  const setSidebarOpen = usePlaygroundStore((s) => s.setSidebarOpen)
  const createSession = usePlaygroundStore((s) => s.createSession)
  const selectSession = usePlaygroundStore((s) => s.selectSession)
  const renameSession = usePlaygroundStore((s) => s.renameSession)
  const togglePinSession = usePlaygroundStore((s) => s.togglePinSession)
  const importSessions = usePlaygroundStore((s) => s.importSessions)

  const [query, setQuery] = useState('')
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editingTitle, setEditingTitle] = useState('')
  const fileInputRef = useRef<HTMLInputElement>(null)
  const renameInputRef = useRef<HTMLInputElement>(null)
  const editingIdRef = useRef<string | null>(null)
  const suppressMenuReturnFocusRef = useRef(false)
  const frozenOrderRef = useRef<Map<
    string,
    { bucket: SessionBucket; index: number }
  > | null>(null)

  const bucketLabels: Record<SessionBucket, string> = {
    pinned: t('Pinned'),
    today: t('Today'),
    yesterday: t('Yesterday'),
    week: t('Previous 7 Days'),
    older: t('Older'),
  }

  const groupedSessions = useMemo(() => {
    const q = query.trim().toLowerCase()
    const filtered = q
      ? sessions.filter(
          (s) =>
            s.title.toLowerCase().includes(q) ||
            s.config.model.toLowerCase().includes(q)
        )
      : sessions

    const buckets: Record<SessionBucket, PlaygroundSession[]> = {
      pinned: [],
      today: [],
      yesterday: [],
      week: [],
      older: [],
    }
    const frozenOrder = editingId ? frozenOrderRef.current : null
    if (frozenOrder) {
      for (const session of filtered) {
        const entry = frozenOrder.get(session.id)
        buckets[entry ? entry.bucket : getSessionBucket(session)].push(session)
      }
      for (const key of Object.keys(buckets) as SessionBucket[]) {
        buckets[key].sort((a, b) => {
          const posA = frozenOrder.get(a.id)
          const posB = frozenOrder.get(b.id)
          if (posA && posB) return posA.index - posB.index
          if (posA) return 1
          if (posB) return -1
          return b.updatedAt - a.updatedAt
        })
      }
    } else {
      const sorted = [...filtered].sort((a, b) => b.updatedAt - a.updatedAt)
      for (const session of sorted) {
        buckets[getSessionBucket(session)].push(session)
      }
    }
    return (
      ['pinned', 'today', 'yesterday', 'week', 'older'] as SessionBucket[]
    )
      .filter((key) => buckets[key].length > 0)
      .map((key) => ({ key, items: buckets[key] }))
  }, [sessions, query, editingId])

  useEffect(() => {
    if (!editingId) return
    const rafId = requestAnimationFrame(() => {
      const input = renameInputRef.current
      if (!input) return
      input.focus()
      input.select()
    })
    return () => cancelAnimationFrame(rafId)
  }, [editingId])

  const handleNewChat = () => {
    createSession()
    if (isMobile) setSidebarOpen(false)
  }

  const handleSelect = (id: string) => {
    selectSession(id)
    if (isMobile) setSidebarOpen(false)
  }

  const startRename = (session: PlaygroundSession) => {
    // NOTE: Freeze sidebar ordering while renaming so finishing streams cannot move and blur the input.
    const snapshot = new Map<string, { bucket: SessionBucket; index: number }>()
    for (const group of groupedSessions) {
      group.items.forEach((item, index) => {
        snapshot.set(item.id, { bucket: group.key, index })
      })
    }
    frozenOrderRef.current = snapshot
    suppressMenuReturnFocusRef.current = true
    editingIdRef.current = session.id
    setEditingId(session.id)
    setEditingTitle(session.title || t('New Chat'))
  }

  const cancelRename = () => {
    editingIdRef.current = null
    frozenOrderRef.current = null
    setEditingId(null)
  }

  const commitRename = () => {
    const targetId = editingIdRef.current
    if (!targetId) return
    editingIdRef.current = null
    frozenOrderRef.current = null
    renameSession(targetId, editingTitle)
    setEditingId(null)
  }

  const handleExport = async () => {
    try {
      if (currentUserId != null) {
        await ensureAllSessionsLoaded()
      }
      const storeState = usePlaygroundStore.getState()
      const unloadedCount = Object.keys(storeState.unloadedSessionIds).length
      const json = exportSessionsJson(storeState.sessions)
      const blob = new Blob([json], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = `playground-chats-${new Date().toISOString().slice(0, 10)}.json`
      document.body.appendChild(link)
      link.click()
      link.remove()
      URL.revokeObjectURL(url)
      if (unloadedCount > 0) {
        toast.warning(
          t(
            'Exported conversations, but {{count}} remote conversations could not be loaded',
            { count: unloadedCount }
          )
        )
      } else {
        toast.success(t('Conversations exported'))
      }
    } catch {
      toast.error(t('Failed to export conversations'))
    }
  }

  const handleImportFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    try {
      const raw = await file.text()
      const imported = importSessionsJson(raw)
      if (imported.length === 0) {
        toast.warning(t('No conversations found in file'))
        return
      }
      const { importedCount, skippedCount } = importSessions(imported)
      if (importedCount === 0 && skippedCount > 0) {
        toast.info(t('All conversations already exist'))
      } else if (skippedCount > 0) {
        toast.success(
          t('Imported {{count}} conversations ({{skipped}} skipped)', {
            count: importedCount,
            skipped: skippedCount,
          })
        )
      } else {
        toast.success(
          t('Imported {{count}} conversations', { count: importedCount })
        )
      }
    } catch {
      toast.error(t('Invalid conversation backup file'))
    }
  }

  const sidebarBody = (
    <div className='bg-muted/20 flex h-full flex-col'>
      {/* Top action bar */}
      <div className='flex items-center justify-between gap-2 px-3 pt-3 pb-2'>
        <Button
          variant='secondary'
          size='sm'
          onClick={handleNewChat}
          className='h-9 flex-1 justify-start gap-2 rounded-full px-3.5 text-sm font-medium'
        >
          <Plus className='size-4' />
          <span>{t('New Chat')}</span>
        </Button>
        {!isMobile && (
          <Button
            variant='ghost'
            size='icon-sm'
            onClick={() => setSidebarOpen(false)}
            aria-label={t('Collapse sidebar')}
            className='text-muted-foreground hover:text-foreground rounded-full'
          >
            <PanelLeftClose className='size-4' />
          </Button>
        )}
      </div>

      {/* Search */}
      <div className='px-3 pb-2'>
        <div className='relative'>
          <Search className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2' />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t('Search chats...')}
            className='bg-background/70 h-8 rounded-full pl-8 text-xs'
          />
        </div>
      </div>

      {/* Active concurrent tasks bar */}
      {runningSessionIds.size > 0 && (
        <div className='mx-3 mb-2 flex items-center justify-between gap-2 rounded-full border border-primary/20 bg-primary/5 px-2.5 py-1 text-[11px]'>
          <div className='text-primary flex min-w-0 items-center gap-1.5 font-medium'>
            <Loader2 className='size-3 shrink-0 animate-spin' />
            <span className='truncate'>
              {t('{{count}} generating', { count: runningSessionIds.size })}
            </span>
          </div>
          {runningSessionIds.size > 1 && (
            <Button
              variant='ghost'
              size='xs'
              onClick={onStopAll}
              className='text-destructive hover:text-destructive h-5 shrink-0 gap-1 rounded-full px-1.5 text-[11px]'
            >
              <Square className='size-2.5 fill-current' />
              <span>{t('Stop all')}</span>
            </Button>
          )}
        </div>
      )}

      {/* Session List */}
      <ScrollArea className='min-h-0 flex-1 overflow-hidden px-2'>
        <div className='space-y-4 py-1 pb-4'>
          {groupedSessions.map((group) => (
            <div key={group.key} className='space-y-0.5'>
              <div className='text-muted-foreground px-2.5 py-1 text-[11px] font-medium'>
                {bucketLabels[group.key]}
              </div>
              {group.items.map((session) => {
                const isActive = session.id === activeSessionId
                const isRunning = runningSessionIds.has(session.id)
                const isEditing = editingId === session.id
                const displayTitle = session.title || t('New Chat')

                return (
                  <div
                    key={session.id}
                    className={cn(
                      'group relative flex items-center gap-1.5 rounded-full px-2.5 py-1.5 text-sm transition-colors',
                      isActive
                        ? 'bg-accent text-accent-foreground font-medium'
                        : 'text-foreground/80 hover:bg-accent/50'
                    )}
                  >
                    {isEditing ? (
                      <Input
                        ref={renameInputRef}
                        autoFocus
                        value={editingTitle}
                        onChange={(e) => setEditingTitle(e.target.value)}
                        onBlur={commitRename}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                            e.preventDefault()
                            commitRename()
                          }
                          if (e.key === 'Escape') {
                            e.preventDefault()
                            cancelRename()
                          }
                        }}
                        className='h-6 flex-1 rounded px-1.5 text-xs'
                      />
                    ) : (
                      <>
                        <button
                          type='button'
                          onClick={() => handleSelect(session.id)}
                          className='flex min-w-0 flex-1 items-center gap-2 text-left'
                        >
                          {isRunning ? (
                            <Loader2 className='text-primary size-3.5 shrink-0 animate-spin' />
                          ) : session.pinned ? (
                            <Pin className='text-primary size-3.5 shrink-0' />
                          ) : (
                            <MessageSquare className='text-muted-foreground size-3.5 shrink-0' />
                          )}
                          <span className='truncate text-xs'>
                            {displayTitle}
                          </span>
                        </button>
                        {isRunning && (
                          <Button
                            variant='ghost'
                            size='icon-xs'
                            onClick={(e) => {
                              e.stopPropagation()
                              onStopSession(session.id)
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
                            className='w-36'
                            finalFocus={() => {
                              // NOTE: Prevent menu unmount from returning focus to the composer and blurring the rename input.
                              if (suppressMenuReturnFocusRef.current) {
                                suppressMenuReturnFocusRef.current = false
                                return false
                              }
                              return true
                            }}
                          >
                            <DropdownMenuItem
                              onClick={() => togglePinSession(session.id)}
                            >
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
                            <DropdownMenuItem
                              onClick={() => startRename(session)}
                            >
                              <Pencil className='size-3.5' />
                              <span>{t('Rename')}</span>
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              variant='destructive'
                              onClick={() => onDeleteSession(session.id)}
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
              })}
            </div>
          ))}
        </div>
      </ScrollArea>

      {/* Account Sync Status */}
      {currentUserId != null && (
        <div className='border-border/50 flex items-center justify-between gap-2 border-t px-3 py-1.5 text-[11px]'>
          <div
            className={cn(
              'flex min-w-0 items-center gap-1.5',
              syncStatus === 'error'
                ? 'text-destructive'
                : 'text-muted-foreground'
            )}
            title={syncStatus === 'error' && syncError ? syncError : undefined}
          >
            {syncStatus === 'syncing' ? (
              <Loader2 className='text-primary size-3 shrink-0 animate-spin' />
            ) : syncStatus === 'error' ? (
              <AlertCircle className='size-3 shrink-0' />
            ) : syncStatus === 'offline' ? (
              <CloudOff className='size-3 shrink-0' />
            ) : (
              <Cloud className='size-3 shrink-0' />
            )}
            <span className='truncate'>
              {syncStatus === 'syncing'
                ? t('Syncing...')
                : syncStatus === 'error'
                  ? t('Sync failed')
                  : syncStatus === 'offline'
                    ? t('Offline')
                    : t('Synced')}
            </span>
          </div>
          <Button
            variant='ghost'
            size='icon-xs'
            disabled={syncStatus === 'syncing'}
            onClick={() => void syncWithServer()}
            title={t('Sync now')}
            aria-label={t('Sync now')}
            className='text-muted-foreground hover:text-foreground size-6 shrink-0 rounded-full'
          >
            <RefreshCw
              className={cn(
                'size-3',
                syncStatus === 'syncing' && 'animate-spin'
              )}
            />
          </Button>
        </div>
      )}

      {/* Footer Import / Export */}
      <div className='border-border/50 flex items-center gap-1 border-t px-2 py-2'>
        <input
          ref={fileInputRef}
          type='file'
          accept='application/json,.json'
          className='hidden'
          onChange={handleImportFile}
        />
        <Button
          variant='ghost'
          size='sm'
          onClick={() => fileInputRef.current?.click()}
          className='text-muted-foreground hover:text-foreground h-7 flex-1 gap-1.5 text-xs'
        >
          <Upload className='size-3.5' />
          <span>{t('Import')}</span>
        </Button>
        <Button
          variant='ghost'
          size='sm'
          onClick={() => void handleExport()}
          className='text-muted-foreground hover:text-foreground h-7 flex-1 gap-1.5 text-xs'
        >
          <Download className='size-3.5' />
          <span>{t('Export')}</span>
        </Button>
      </div>
    </div>
  )

  if (isMobile) {
    return (
      <Sheet open={sidebarOpen} onOpenChange={setSidebarOpen}>
        <SheetContent
          side='left'
          showCloseButton={false}
          className='w-[280px] gap-0 p-0'
        >
          <SheetHeader className='sr-only'>
            <SheetTitle>{t('Conversations')}</SheetTitle>
            <SheetDescription>
              {t('Manage your playground chat history')}
            </SheetDescription>
          </SheetHeader>
          {sidebarBody}
        </SheetContent>
      </Sheet>
    )
  }

  if (!sidebarOpen) {
    return null
  }

  return (
    <aside className='border-border/60 hidden h-full w-[260px] shrink-0 border-r md:block'>
      {sidebarBody}
    </aside>
  )
}
