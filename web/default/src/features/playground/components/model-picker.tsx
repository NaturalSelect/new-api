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
import {
  Brain,
  ChevronDown,
  CornerDownLeft,
  Eye,
  ImageIcon,
  MessageSquare,
  Sparkles,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  formatContextLength,
  resolveEffectiveRequestMode,
  resolveModelCapabilities,
  resolveModelIcon,
} from '../lib/model-capabilities'
import type { PlaygroundModelMeta, PlaygroundRequestMode } from '../types'

export type ModelCategoryFilter = 'all' | 'chat' | 'image'

interface ModelPickerProps {
  models: PlaygroundModelMeta[]
  imageModelKeywords?: readonly string[]
  selectedModel: string
  requestMode?: PlaygroundRequestMode
  onSelectModel: (
    modelName: string,
    preferredMode?: PlaygroundRequestMode
  ) => void
  open?: boolean
  onOpenChange?: (open: boolean) => void
  categoryFilter?: ModelCategoryFilter
  onCategoryFilterChange?: (filter: ModelCategoryFilter) => void
  disabled?: boolean
}

export function ModelPicker({
  models,
  imageModelKeywords,
  selectedModel,
  requestMode = 'auto',
  onSelectModel,
  open: controlledOpen,
  onOpenChange: controlledOnOpenChange,
  categoryFilter: controlledCategory,
  onCategoryFilterChange: controlledOnCategoryChange,
  disabled = false,
}: ModelPickerProps) {
  const { t } = useTranslation()
  const [internalOpen, setInternalOpen] = useState(false)
  const [internalCategory, setInternalCategory] =
    useState<ModelCategoryFilter>('all')
  const [search, setSearch] = useState('')

  const open = controlledOpen ?? internalOpen
  const setOpen = controlledOnOpenChange ?? setInternalOpen
  const category = controlledCategory ?? internalCategory
  const setCategory = controlledOnCategoryChange ?? setInternalCategory

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen)
    if (!nextOpen) {
      setSearch('')
    }
  }

  const selectModel = (
    modelName: string,
    caps?: ReturnType<typeof resolveModelCapabilities>
  ) => {
    const trimmed = modelName.trim()
    if (!trimmed) return
    const resolvedCaps =
      caps ??
      resolveModelCapabilities(
        models.find((m) => m.model_name === trimmed) ?? null,
        trimmed,
        imageModelKeywords
      )
    let preferredMode: PlaygroundRequestMode = 'auto'
    if (resolvedCaps.supportsDualMode) {
      if (category === 'image') preferredMode = 'image'
      else if (category === 'chat') preferredMode = 'chat'
    }
    onSelectModel(trimmed, preferredMode)
    setSearch('')
    setOpen(false)
  }

  const selectedMeta = useMemo(
    () => models.find((m) => m.model_name === selectedModel) ?? null,
    [models, selectedModel]
  )

  const isCustomSelected = Boolean(selectedModel && !selectedMeta)

  const selectedCaps = useMemo(
    () =>
      resolveModelCapabilities(
        selectedMeta,
        selectedModel,
        imageModelKeywords
      ),
    [selectedMeta, selectedModel, imageModelKeywords]
  )

  const selectedEffectiveMode = useMemo(
    () => resolveEffectiveRequestMode(selectedCaps, requestMode),
    [selectedCaps, requestMode]
  )

  const selectedIcon = useMemo(
    () => resolveModelIcon(selectedModel, selectedMeta),
    [selectedModel, selectedMeta]
  )

  const groupedModels = useMemo(() => {
    const groups = new Map<
      string,
      Array<{
        meta: PlaygroundModelMeta
        caps: ReturnType<typeof resolveModelCapabilities>
        icon: ReturnType<typeof resolveModelIcon>
      }>
    >()

    for (const meta of models) {
      const caps = resolveModelCapabilities(
        meta,
        meta.model_name,
        imageModelKeywords
      )
      if (category === 'image' && !caps.supportsImageGeneration) continue
      if (category === 'chat' && !caps.supportsChat) continue

      const icon = resolveModelIcon(meta.model_name, meta)
      const groupName = meta.vendor_name || icon.label || 'Other'
      const list = groups.get(groupName) ?? []
      list.push({ meta, caps, icon })
      groups.set(groupName, list)
    }

    const priority = ['Google', 'Gemini', 'OpenAI', 'Anthropic', 'Claude']
    return [...groups.entries()].sort(([a], [b]) => {
      const idxA = priority.findIndex((p) =>
        a.toLowerCase().includes(p.toLowerCase())
      )
      const idxB = priority.findIndex((p) =>
        b.toLowerCase().includes(p.toLowerCase())
      )
      if (idxA !== -1 && idxB !== -1) return idxA - idxB
      if (idxA !== -1) return -1
      if (idxB !== -1) return 1
      return a.localeCompare(b)
    })
  }, [models, category, imageModelKeywords])

  const trimmedSearch = search.trim()
  const searchQuery = trimmedSearch.toLowerCase()

  const filteredGroups = useMemo(() => {
    if (!searchQuery) return groupedModels
    const result: typeof groupedModels = []
    for (const [groupName, entries] of groupedModels) {
      const groupMatches = groupName.toLowerCase().includes(searchQuery)
      const matched = groupMatches
        ? entries
        : entries.filter(({ meta }) => {
            const nameMatch = meta.model_name
              .toLowerCase()
              .includes(searchQuery)
            const tagMatch = (meta.tags ?? '')
              .toLowerCase()
              .includes(searchQuery)
            return nameMatch || tagMatch
          })
      if (matched.length > 0) {
        result.push([groupName, matched])
      }
    }
    return result
  }, [groupedModels, searchQuery])

  const showSelectedCustom =
    isCustomSelected &&
    (!searchQuery || selectedModel.toLowerCase().includes(searchQuery))

  const hasVisibleExactMatch = useMemo(() => {
    if (!trimmedSearch) return false
    if (showSelectedCustom && selectedModel === trimmedSearch) return true
    return filteredGroups.some(([, entries]) =>
      entries.some(({ meta }) => meta.model_name === trimmedSearch)
    )
  }, [trimmedSearch, showSelectedCustom, selectedModel, filteredGroups])

  const showCustomOption = trimmedSearch.length > 0 && !hasVisibleExactMatch
  const hasAnyMatchedItems = filteredGroups.length > 0 || showSelectedCustom

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <Button
            variant='ghost'
            size='sm'
            disabled={disabled}
            className='hover:bg-accent/70 h-9 max-w-[260px] gap-2 rounded-full px-3 text-sm font-medium sm:max-w-[340px]'
          />
        }
      >
        <span className='flex size-4 shrink-0 items-center justify-center'>
          {selectedIcon.icon ? (
            getLobeIcon(selectedIcon.icon, 16)
          ) : (
            <Sparkles className='text-primary size-4' />
          )}
        </span>
        <span className='truncate'>
          {selectedModel || t('Select a model')}
        </span>
        {selectedCaps.supportsImageGeneration && (
          <Badge
            variant='secondary'
            className='hidden h-5 gap-1 rounded-full px-1.5 text-[10px] font-normal sm:inline-flex'
          >
            {selectedCaps.supportsDualMode ? (
              selectedEffectiveMode === 'image' ? (
                <>
                  <ImageIcon className='size-2.5' />
                  {t('Image')}
                </>
              ) : (
                <>
                  <MessageSquare className='size-2.5' />
                  {t('Chat')}
                </>
              )
            ) : (
              <>
                <ImageIcon className='size-2.5' />
                {selectedCaps.isDedicatedImageModel ? t('Image') : t('Native')}
              </>
            )}
          </Badge>
        )}
        <ChevronDown className='text-muted-foreground size-3.5 shrink-0' />
      </PopoverTrigger>

      <PopoverContent
        align='start'
        sideOffset={6}
        className='w-[min(92vw,400px)] p-0'
      >
        <div className='border-border/60 flex items-center gap-1 border-b px-2 py-1.5'>
          {(
            [
              { id: 'all', label: t('All') },
              { id: 'chat', label: t('Chat') },
              { id: 'image', label: t('Image') },
            ] as const
          ).map((tab) => (
            <button
              key={tab.id}
              type='button'
              onClick={() => setCategory(tab.id)}
              className={cn(
                'rounded-full px-2.5 py-1 text-xs font-medium transition-colors',
                category === tab.id
                  ? 'bg-primary text-primary-foreground'
                  : 'text-muted-foreground hover:bg-muted hover:text-foreground'
              )}
            >
              {tab.label}
            </button>
          ))}
        </div>

        <Command shouldFilter={false} className='rounded-t-none'>
          <CommandInput
            value={search}
            onValueChange={setSearch}
            placeholder={t('Search or enter model name...')}
          />
          <CommandList className='max-h-[340px]'>
            {!hasAnyMatchedItems && !showCustomOption && (
              <CommandEmpty>{t('No models found')}</CommandEmpty>
            )}

            {showSelectedCustom && (
              <CommandGroup heading={t('Custom Model')}>
                <CommandItem
                  key={`__selected_custom__:${selectedModel}`}
                  value={`__selected_custom__:${selectedModel}`}
                  data-checked={true}
                  onSelect={() => selectModel(selectedModel)}
                  className='flex items-center gap-2 py-2'
                >
                  <div className='flex min-w-0 flex-1 items-center gap-2'>
                    <span className='flex size-4 shrink-0 items-center justify-center'>
                      {selectedIcon.icon ? (
                        getLobeIcon(selectedIcon.icon, 16)
                      ) : (
                        <Sparkles className='text-muted-foreground size-3.5' />
                      )}
                    </span>
                    <span className='truncate font-mono text-sm'>
                      {selectedModel}
                    </span>
                  </div>
                  <Badge
                    variant='outline'
                    className='h-5 shrink-0 px-1.5 text-[10px] font-normal'
                  >
                    {t('Custom')}
                  </Badge>
                </CommandItem>
              </CommandGroup>
            )}

            {filteredGroups.map(([groupName, entries]) => (
              <CommandGroup key={groupName} heading={groupName}>
                {entries.map(({ meta, caps, icon }) => {
                  const isSelected = meta.model_name === selectedModel
                  const ctxLabel = formatContextLength(caps.contextLength)
                  return (
                    <CommandItem
                      key={meta.model_name}
                      value={`${meta.model_name} ${groupName} ${meta.tags ?? ''}`}
                      data-checked={isSelected}
                      onSelect={() => selectModel(meta.model_name, caps)}
                      className='flex items-center gap-2 py-2'
                    >
                      <div className='flex min-w-0 flex-1 items-center gap-2'>
                        <span className='flex size-4 shrink-0 items-center justify-center'>
                          {icon.icon ? (
                            getLobeIcon(icon.icon, 16)
                          ) : (
                            <Sparkles className='text-muted-foreground size-3.5' />
                          )}
                        </span>
                        <span className='truncate text-sm'>
                          {meta.model_name}
                        </span>
                      </div>
                      <div className='flex shrink-0 items-center gap-1'>
                        {caps.supportsDualMode && (
                          <span
                            title={t('Chat')}
                            className='bg-muted text-muted-foreground inline-flex size-5 items-center justify-center rounded'
                          >
                            <MessageSquare className='size-3' />
                          </span>
                        )}
                        {caps.supportsImageGeneration && (
                          <span
                            title={t('Image Generation')}
                            className='bg-muted text-muted-foreground inline-flex size-5 items-center justify-center rounded'
                          >
                            <ImageIcon className='size-3' />
                          </span>
                        )}
                        {caps.supportsVision && !caps.isDedicatedImageModel && (
                          <span
                            title={t('Vision')}
                            className='bg-muted text-muted-foreground inline-flex size-5 items-center justify-center rounded'
                          >
                            <Eye className='size-3' />
                          </span>
                        )}
                        {caps.supportsThinking && (
                          <span
                            title={t('Thinking')}
                            className='bg-muted text-muted-foreground inline-flex size-5 items-center justify-center rounded'
                          >
                            <Brain className='size-3' />
                          </span>
                        )}
                        {ctxLabel && (
                          <span className='bg-muted text-muted-foreground rounded px-1.5 py-0.5 text-[10px] font-medium'>
                            {ctxLabel}
                          </span>
                        )}
                      </div>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            ))}

            {showCustomOption && !hasAnyMatchedItems && (
              <CommandGroup heading={t('Custom Model')}>
                <CommandItem
                  key={`__custom__:${trimmedSearch}`}
                  value={`__custom__:${trimmedSearch}`}
                  onSelect={() => selectModel(trimmedSearch)}
                  className='flex items-center gap-2 py-2'
                >
                  <CornerDownLeft className='text-muted-foreground size-3.5 shrink-0' />
                  <span className='min-w-0 flex-1 truncate text-sm'>
                    {t('Use "{{model}}"', { model: trimmedSearch })}
                  </span>
                  <span
                    data-slot='command-shortcut'
                    className='bg-muted text-muted-foreground shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium'
                  >
                    {t('Custom')}
                  </span>
                </CommandItem>
              </CommandGroup>
            )}
          </CommandList>

          {showCustomOption && hasAnyMatchedItems && (
            <div className='border-border/60 border-t p-1'>
              <button
                type='button'
                onClick={() => selectModel(trimmedSearch)}
                className='hover:bg-muted flex w-full items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm transition-colors'
              >
                <CornerDownLeft className='text-muted-foreground size-3.5 shrink-0' />
                <span className='min-w-0 flex-1 truncate'>
                  {t('Use "{{model}}"', { model: trimmedSearch })}
                </span>
                <span className='bg-muted text-muted-foreground shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium'>
                  {t('Custom')}
                </span>
              </button>
            </div>
          )}
        </Command>
      </PopoverContent>
    </Popover>
  )
}
