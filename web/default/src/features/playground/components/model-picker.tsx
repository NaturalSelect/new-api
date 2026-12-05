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
  Check,
  ChevronDown,
  Eye,
  ImageIcon,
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
  resolveModelCapabilities,
  resolveModelIcon,
} from '../lib/model-capabilities'
import type { PlaygroundModelMeta } from '../types'

export type ModelCategoryFilter = 'all' | 'chat' | 'image'

interface ModelPickerProps {
  models: PlaygroundModelMeta[]
  selectedModel: string
  onSelectModel: (modelName: string) => void
  open?: boolean
  onOpenChange?: (open: boolean) => void
  categoryFilter?: ModelCategoryFilter
  onCategoryFilterChange?: (filter: ModelCategoryFilter) => void
  disabled?: boolean
}

export function ModelPicker({
  models,
  selectedModel,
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

  const open = controlledOpen ?? internalOpen
  const setOpen = controlledOnOpenChange ?? setInternalOpen
  const category = controlledCategory ?? internalCategory
  const setCategory = controlledOnCategoryChange ?? setInternalCategory

  const selectedMeta = useMemo(
    () => models.find((m) => m.model_name === selectedModel) ?? null,
    [models, selectedModel]
  )

  const selectedCaps = useMemo(
    () => resolveModelCapabilities(selectedMeta, selectedModel),
    [selectedMeta, selectedModel]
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
      const caps = resolveModelCapabilities(meta, meta.model_name)
      if (category === 'image' && !caps.supportsImageGeneration) continue
      if (category === 'chat' && caps.isDedicatedImageModel) continue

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
  }, [models, category])

  return (
    <Popover open={open} onOpenChange={setOpen}>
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
            <ImageIcon className='size-2.5' />
            {selectedCaps.isDedicatedImageModel ? t('Image') : t('Native')}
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

        <Command className='rounded-t-none'>
          <CommandInput placeholder={t('Search models...')} />
          <CommandList className='max-h-[340px]'>
            <CommandEmpty>{t('No models found')}</CommandEmpty>
            {groupedModels.map(([groupName, entries]) => (
              <CommandGroup key={groupName} heading={groupName}>
                {entries.map(({ meta, caps, icon }) => {
                  const isSelected = meta.model_name === selectedModel
                  const ctxLabel = formatContextLength(caps.contextLength)
                  return (
                    <CommandItem
                      key={meta.model_name}
                      value={`${meta.model_name} ${groupName} ${meta.tags ?? ''}`}
                      onSelect={() => {
                        onSelectModel(meta.model_name)
                        setOpen(false)
                      }}
                      className='flex items-center justify-between gap-2 py-2'
                    >
                      <div className='flex min-w-0 items-center gap-2'>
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
                        {isSelected && (
                          <Check className='text-primary ml-0.5 size-4' />
                        )}
                      </div>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            ))}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
