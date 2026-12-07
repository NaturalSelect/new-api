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
  ChevronDown,
  ChevronRight,
  Cloud,
  CloudOff,
  Download,
  Folder,
  FolderOpen,
  FolderPlus,
  Loader2,
  MoreHorizontal,
  PanelLeftClose,
  Pencil,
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
  importPlaygroundBackupJson,
} from '../lib/session-storage'
import { usePlaygroundStore } from '../store/use-playground-store'
import type { PlaygroundFolder, PlaygroundSession } from '../types'
import {
  PLAYGROUND_SESSION_DRAG_MIME,
  SidebarSessionRow,
} from './sidebar-session-row'

interface SessionSidebarProps {
  runningSessionIds: ReadonlySet<string>
  onStopSession: (sessionId: string) => void
  onStopAll: () => void
  onDeleteSession: (sessionId: string) => void
}

type SessionBucket = 'pinned' | 'today' | 'yesterday' | 'week' | 'older'

const ROOT_DROP_TARGET = '__root__'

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

function matchesSessionQuery(session: PlaygroundSession, q: string): boolean {
  return (
    session.title.toLowerCase().includes(q) ||
    session.config.model.toLowerCase().includes(q)
  )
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
  const folders = usePlaygroundStore((s) => s.folders)
  const collapsedFolderIds = usePlaygroundStore((s) => s.collapsedFolderIds)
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
  const createFolder = usePlaygroundStore((s) => s.createFolder)
  const renameFolder = usePlaygroundStore((s) => s.renameFolder)
  const deleteFolder = usePlaygroundStore((s) => s.deleteFolder)
  const toggleFolderCollapsed = usePlaygroundStore(
    (s) => s.toggleFolderCollapsed
  )
  const moveSessionToFolder = usePlaygroundStore((s) => s.moveSessionToFolder)
  const importSessions = usePlaygroundStore((s) => s.importSessions)

  const [query, setQuery] = useState('')
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editingTitle, setEditingTitle] = useState('')
  const [isCreatingFolder, setIsCreatingFolder] = useState(false)
  const [newFolderName, setNewFolderName] = useState('')
  const [editingFolderId, setEditingFolderId] = useState<string | null>(null)
  const [editingFolderName, setEditingFolderName] = useState('')
  const [draggingSessionId, setDraggingSessionId] = useState<string | null>(
    null
  )
  const [dragOverTarget, setDragOverTarget] = useState<string | null>(null)

  const fileInputRef = useRef<HTMLInputElement>(null)
  const renameInputRef = useRef<HTMLInputElement>(null)
  const newFolderInputRef = useRef<HTMLInputElement>(null)
  const folderRenameInputRef = useRef<HTMLInputElement>(null)
  const editingIdRef = useRef<string | null>(null)
  const editingFolderIdRef = useRef<string | null>(null)
  const creatingFolderRef = useRef(false)
  const suppressMenuReturnFocusRef = useRef(false)
  const frozenOrderRef = useRef<Map<
    string,
    { groupKey: string; index: number }
  > | null>(null)

  const bucketLabels: Record<SessionBucket, string> = {
    pinned: t('Pinned'),
    today: t('Today'),
    yesterday: t('Yesterday'),
    week: t('Previous 7 Days'),
    older: t('Older'),
  }

  const folderIdSet = useMemo(
    () => new Set(folders.map((folder) => folder.id)),
    [folders]
  )

  const trimmedQuery = query.trim().toLowerCase()

  const folderSections = useMemo(() => {
    const byFolder = new Map<string, PlaygroundSession[]>()
    for (const folder of folders) {
      byFolder.set(folder.id, [])
    }
    for (const session of sessions) {
      if (session.folderId && byFolder.has(session.folderId)) {
        byFolder.get(session.folderId)!.push(session)
      }
    }

    const frozenOrder = editingId ? frozenOrderRef.current : null
    const sections: Array<{
      folder: PlaygroundFolder
      items: PlaygroundSession[]
      totalCount: number
    }> = []

    for (const folder of folders) {
      const allItems = byFolder.get(folder.id) ?? []
      const folderMatches =
        trimmedQuery.length > 0 &&
        folder.name.toLowerCase().includes(trimmedQuery)
      const filtered =
        trimmedQuery.length > 0 && !folderMatches
          ? allItems.filter((s) => matchesSessionQuery(s, trimmedQuery))
          : allItems

      if (trimmedQuery.length > 0 && !folderMatches && filtered.length === 0) {
        continue
      }

      const ordered = [...filtered]
      if (frozenOrder) {
        ordered.sort((a, b) => {
          const posA = frozenOrder.get(a.id)
          const posB = frozenOrder.get(b.id)
          if (posA && posB) return posA.index - posB.index
          if (posA) return 1
          if (posB) return -1
          if (a.pinned !== b.pinned) return a.pinned ? -1 : 1
          return b.updatedAt - a.updatedAt
        })
      } else {
        ordered.sort((a, b) => {
          if (a.pinned !== b.pinned) return a.pinned ? -1 : 1
          return b.updatedAt - a.updatedAt
        })
      }

      sections.push({
        folder,
        items: ordered,
        totalCount: allItems.length,
      })
    }

    return sections
  }, [folders, sessions, trimmedQuery, editingId])

  const groupedUncategorizedSessions = useMemo(() => {
    const uncategorized = sessions.filter(
      (s) => !s.folderId || !folderIdSet.has(s.folderId)
    )
    const filtered = trimmedQuery
      ? uncategorized.filter((s) => matchesSessionQuery(s, trimmedQuery))
      : uncategorized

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
        const bucket =
          entry && entry.groupKey in buckets
            ? (entry.groupKey as SessionBucket)
            : getSessionBucket(session)
        buckets[bucket].push(session)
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
  }, [sessions, folderIdSet, trimmedQuery, editingId])

  const draggingSession = useMemo(
    () =>
      draggingSessionId
        ? (sessions.find((s) => s.id === draggingSessionId) ?? null)
        : null,
    [draggingSessionId, sessions]
  )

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

  useEffect(() => {
    if (!isCreatingFolder) return
    const rafId = requestAnimationFrame(() => {
      newFolderInputRef.current?.focus()
    })
    return () => cancelAnimationFrame(rafId)
  }, [isCreatingFolder])

  useEffect(() => {
    if (!editingFolderId) return
    const rafId = requestAnimationFrame(() => {
      const input = folderRenameInputRef.current
      if (!input) return
      input.focus()
      input.select()
    })
    return () => cancelAnimationFrame(rafId)
  }, [editingFolderId])

  const handleNewChat = (folderId?: string | null) => {
    createSession(undefined, folderId ? { folderId } : undefined)
    if (isMobile) setSidebarOpen(false)
  }

  const handleSelect = (id: string) => {
    selectSession(id)
    if (isMobile) setSidebarOpen(false)
  }

  const startRename = (session: PlaygroundSession) => {
    // NOTE: Freeze sidebar ordering while renaming so finishing streams cannot move and blur the input.
    const snapshot = new Map<string, { groupKey: string; index: number }>()
    for (const section of folderSections) {
      section.items.forEach((item, index) => {
        snapshot.set(item.id, { groupKey: `folder:${section.folder.id}`, index })
      })
    }
    for (const group of groupedUncategorizedSessions) {
      group.items.forEach((item, index) => {
        snapshot.set(item.id, { groupKey: group.key, index })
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

  const startCreateFolder = () => {
    creatingFolderRef.current = true
    setNewFolderName('')
    setIsCreatingFolder(true)
  }

  const cancelCreateFolder = () => {
    creatingFolderRef.current = false
    setIsCreatingFolder(false)
    setNewFolderName('')
  }

  const commitCreateFolder = () => {
    if (!creatingFolderRef.current) return
    creatingFolderRef.current = false
    const trimmed = newFolderName.trim()
    setIsCreatingFolder(false)
    setNewFolderName('')
    if (trimmed) {
      createFolder(trimmed)
    }
  }

  const startRenameFolder = (folder: PlaygroundFolder) => {
    suppressMenuReturnFocusRef.current = true
    editingFolderIdRef.current = folder.id
    setEditingFolderId(folder.id)
    setEditingFolderName(folder.name)
  }

  const cancelRenameFolder = () => {
    editingFolderIdRef.current = null
    setEditingFolderId(null)
  }

  const commitRenameFolder = () => {
    const targetId = editingFolderIdRef.current
    if (!targetId) return
    editingFolderIdRef.current = null
    renameFolder(targetId, editingFolderName)
    setEditingFolderId(null)
  }

  const handleDeleteFolder = (folderId: string) => {
    deleteFolder(folderId)
    toast.info(t('Folder deleted; conversations moved to uncategorized'))
  }

  const resolveDraggedSessionId = (e: React.DragEvent): string | null => {
    const fromTransfer = e.dataTransfer.getData(PLAYGROUND_SESSION_DRAG_MIME)
    return fromTransfer || draggingSessionId
  }

  const handleDragOverTarget = (e: React.DragEvent, targetKey: string) => {
    if (
      !draggingSessionId &&
      !e.dataTransfer.types.includes(PLAYGROUND_SESSION_DRAG_MIME)
    ) {
      return
    }
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    if (dragOverTarget !== targetKey) {
      setDragOverTarget(targetKey)
    }
  }

  const handleDropOnFolder = (e: React.DragEvent, folderId: string) => {
    e.preventDefault()
    e.stopPropagation()
    const sessionId = resolveDraggedSessionId(e)
    setDragOverTarget(null)
    setDraggingSessionId(null)
    if (sessionId) {
      moveSessionToFolder(sessionId, folderId)
    }
  }

  const handleDropOnRoot = (e: React.DragEvent) => {
    e.preventDefault()
    e.stopPropagation()
    const sessionId = resolveDraggedSessionId(e)
    setDragOverTarget(null)
    setDraggingSessionId(null)
    if (sessionId) {
      moveSessionToFolder(sessionId, null)
    }
  }

  const handleExport = async () => {
    try {
      if (currentUserId != null) {
        await ensureAllSessionsLoaded()
      }
      const storeState = usePlaygroundStore.getState()
      const unloadedCount = Object.keys(storeState.unloadedSessionIds).length
      const json = exportSessionsJson(storeState.sessions, storeState.folders)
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
      const imported = importPlaygroundBackupJson(raw)
      if (imported.sessions.length === 0 && imported.folders.length === 0) {
        toast.warning(t('No conversations found in file'))
        return
      }
      const { importedCount, skippedCount } = importSessions(
        imported.sessions,
        imported.folders
      )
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

  const renderSessionRow = (session: PlaygroundSession) => (
    <SidebarSessionRow
      key={session.id}
      session={session}
      folders={folders}
      isActive={session.id === activeSessionId}
      isRunning={runningSessionIds.has(session.id)}
      isEditing={editingId === session.id}
      isDragging={draggingSessionId === session.id}
      editingTitle={editingTitle}
      renameInputRef={renameInputRef}
      suppressMenuReturnFocusRef={suppressMenuReturnFocusRef}
      onSelect={handleSelect}
      onStop={onStopSession}
      onTogglePin={togglePinSession}
      onStartRename={startRename}
      onEditingTitleChange={setEditingTitle}
      onCommitRename={commitRename}
      onCancelRename={cancelRename}
      onMoveToFolder={moveSessionToFolder}
      onDelete={onDeleteSession}
      onDragSessionStart={(id) => setDraggingSessionId(id)}
      onDragSessionEnd={() => {
        setDraggingSessionId(null)
        setDragOverTarget(null)
      }}
    />
  )

  const showFoldersSection = folderSections.length > 0 || isCreatingFolder

  const sidebarBody = (
    <div className='bg-muted/20 flex h-full flex-col'>
      {/* Top action bar */}
      <div className='flex items-center justify-between gap-1.5 px-3 pt-3 pb-2'>
        <Button
          variant='secondary'
          size='sm'
          onClick={() => handleNewChat()}
          className='h-9 flex-1 justify-start gap-2 rounded-full px-3.5 text-sm font-medium'
        >
          <Plus className='size-4' />
          <span>{t('New Chat')}</span>
        </Button>
        <Button
          variant='ghost'
          size='icon-sm'
          onClick={startCreateFolder}
          title={t('New folder')}
          aria-label={t('New folder')}
          className='text-muted-foreground hover:text-foreground rounded-full'
        >
          <FolderPlus className='size-4' />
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
        <div className='border-primary/20 bg-primary/5 mx-3 mb-2 flex items-center justify-between gap-2 rounded-full border px-2.5 py-1 text-[11px]'>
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

      {/* Folders & Session List */}
      <ScrollArea className='min-h-0 flex-1 overflow-hidden px-2'>
        <div className='space-y-4 py-1 pb-4'>
          {/* Folders section */}
          {showFoldersSection && (
            <div className='space-y-1'>
              <div className='text-muted-foreground px-2.5 py-1 text-[11px] font-medium'>
                {t('Folders')}
              </div>

              {isCreatingFolder && (
                <div className='bg-accent/40 flex items-center gap-1.5 rounded-xl px-2.5 py-1.5'>
                  <Folder className='text-primary size-3.5 shrink-0' />
                  <Input
                    ref={newFolderInputRef}
                    autoFocus
                    value={newFolderName}
                    onChange={(e) => setNewFolderName(e.target.value)}
                    onBlur={commitCreateFolder}
                    onKeyDown={(e) => {
                      if (
                        e.key === 'Enter' &&
                        !e.nativeEvent.isComposing &&
                        e.keyCode !== 229
                      ) {
                        e.preventDefault()
                        commitCreateFolder()
                      }
                      if (e.key === 'Escape') {
                        e.preventDefault()
                        cancelCreateFolder()
                      }
                    }}
                    placeholder={t('Folder name...')}
                    className='h-6 flex-1 rounded px-1.5 text-xs'
                  />
                </div>
              )}

              {folderSections.map(({ folder, items, totalCount }) => {
                const isExpanded =
                  trimmedQuery.length > 0 || !collapsedFolderIds[folder.id]
                const isRenaming = editingFolderId === folder.id
                const isDropTarget = dragOverTarget === folder.id

                return (
                  <div
                    key={folder.id}
                    onDragOver={(e) => handleDragOverTarget(e, folder.id)}
                    onDragLeave={(e) => {
                      if (
                        !e.currentTarget.contains(
                          e.relatedTarget as Node | null
                        ) &&
                        dragOverTarget === folder.id
                      ) {
                        setDragOverTarget(null)
                      }
                    }}
                    onDrop={(e) => handleDropOnFolder(e, folder.id)}
                    className={cn(
                      'rounded-xl transition-colors',
                      isDropTarget && 'bg-primary/10 ring-primary/50 ring-1'
                    )}
                  >
                    <div className='group text-foreground/85 hover:bg-accent/50 flex items-center gap-1 rounded-xl px-2 py-1.5 text-sm transition-colors'>
                      {isRenaming ? (
                        <div className='flex flex-1 items-center gap-1.5'>
                          <Folder className='text-primary size-3.5 shrink-0' />
                          <Input
                            ref={folderRenameInputRef}
                            autoFocus
                            value={editingFolderName}
                            onChange={(e) =>
                              setEditingFolderName(e.target.value)
                            }
                            onBlur={commitRenameFolder}
                            onKeyDown={(e) => {
                              if (
                                e.key === 'Enter' &&
                                !e.nativeEvent.isComposing &&
                                e.keyCode !== 229
                              ) {
                                e.preventDefault()
                                commitRenameFolder()
                              }
                              if (e.key === 'Escape') {
                                e.preventDefault()
                                cancelRenameFolder()
                              }
                            }}
                            className='h-6 flex-1 rounded px-1.5 text-xs'
                          />
                        </div>
                      ) : (
                        <>
                          <button
                            type='button'
                            onClick={() => toggleFolderCollapsed(folder.id)}
                            className='flex min-w-0 flex-1 items-center gap-1.5 text-left'
                          >
                            {isExpanded ? (
                              <ChevronDown className='text-muted-foreground size-3.5 shrink-0' />
                            ) : (
                              <ChevronRight className='text-muted-foreground size-3.5 shrink-0' />
                            )}
                            {isExpanded ? (
                              <FolderOpen className='text-primary/80 size-3.5 shrink-0' />
                            ) : (
                              <Folder className='text-muted-foreground size-3.5 shrink-0' />
                            )}
                            <span className='truncate text-xs font-medium'>
                              {folder.name}
                            </span>
                            <span className='text-muted-foreground ml-0.5 text-[10px] tabular-nums'>
                              {totalCount}
                            </span>
                          </button>

                          <Button
                            variant='ghost'
                            size='icon-xs'
                            onClick={(e) => {
                              e.stopPropagation()
                              handleNewChat(folder.id)
                            }}
                            title={t('New chat in folder')}
                            aria-label={t('New chat in folder')}
                            className='size-6 shrink-0 rounded-full opacity-0 transition-opacity group-hover:opacity-100 focus:opacity-100'
                          >
                            <Plus className='size-3.5' />
                          </Button>

                          <DropdownMenu>
                            <DropdownMenuTrigger
                              render={
                                <Button
                                  variant='ghost'
                                  size='icon-xs'
                                  className='size-6 shrink-0 rounded-full opacity-0 transition-opacity group-hover:opacity-100 focus:opacity-100'
                                  aria-label={t('Folder actions')}
                                />
                              }
                            >
                              <MoreHorizontal className='size-3.5' />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent
                              align='end'
                              className='w-36'
                              finalFocus={() => {
                                if (suppressMenuReturnFocusRef.current) {
                                  suppressMenuReturnFocusRef.current = false
                                  return false
                                }
                                return true
                              }}
                            >
                              <DropdownMenuItem
                                onClick={() => startRenameFolder(folder)}
                              >
                                <Pencil className='size-3.5' />
                                <span>{t('Rename')}</span>
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                variant='destructive'
                                onClick={() => handleDeleteFolder(folder.id)}
                              >
                                <Trash2 className='size-3.5' />
                                <span>{t('Delete')}</span>
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </>
                      )}
                    </div>

                    {isExpanded && (
                      <div className='border-border/60 ml-3.5 space-y-0.5 border-l pl-1.5 pt-0.5 pb-1'>
                        {items.length > 0 ? (
                          items.map(renderSessionRow)
                        ) : (
                          <div className='text-muted-foreground/70 px-2.5 py-1 text-[11px]'>
                            {t('No chats in this folder')}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                )
              })}
            </div>
          )}

          {/* Uncategorized sessions */}
          <div
            onDragOver={(e) => {
              if (draggingSession?.folderId) {
                handleDragOverTarget(e, ROOT_DROP_TARGET)
              }
            }}
            onDragLeave={(e) => {
              if (
                !e.currentTarget.contains(e.relatedTarget as Node | null) &&
                dragOverTarget === ROOT_DROP_TARGET
              ) {
                setDragOverTarget(null)
              }
            }}
            onDrop={(e) => {
              if (draggingSession?.folderId) {
                handleDropOnRoot(e)
              }
            }}
            className={cn(
              'space-y-4 rounded-xl transition-colors',
              dragOverTarget === ROOT_DROP_TARGET &&
                'bg-primary/5 ring-primary/40 ring-1'
            )}
          >
            {draggingSession?.folderId && (
              <div
                className={cn(
                  'border-border/80 text-muted-foreground mx-1 rounded-xl border border-dashed px-3 py-2 text-center text-[11px] transition-colors',
                  dragOverTarget === ROOT_DROP_TARGET &&
                    'border-primary text-primary bg-primary/5'
                )}
              >
                {t('Drop here to remove from folder')}
              </div>
            )}

            {groupedUncategorizedSessions.map((group) => (
              <div key={group.key} className='space-y-0.5'>
                <div className='text-muted-foreground px-2.5 py-1 text-[11px] font-medium'>
                  {bucketLabels[group.key]}
                </div>
                {group.items.map(renderSessionRow)}
              </div>
            ))}
          </div>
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
          onClick={handleExport}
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
        <SheetContent side='left' className='w-72 p-0' showCloseButton={false}>
          <SheetHeader className='sr-only'>
            <SheetTitle>{t('Conversations')}</SheetTitle>
            <SheetDescription>
              {t('Manage your Playground conversations')}
            </SheetDescription>
          </SheetHeader>
          {sidebarBody}
        </SheetContent>
      </Sheet>
    )
  }

  return (
    <aside
      className={cn(
        'border-border/60 shrink-0 overflow-hidden border-r transition-[width] duration-200 ease-out',
        sidebarOpen ? 'w-64' : 'w-0 border-r-0'
      )}
    >
      <div className='h-full w-64'>{sidebarBody}</div>
    </aside>
  )
}
