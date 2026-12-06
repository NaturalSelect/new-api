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
  Layers,
  PanelLeftOpen,
  SlidersHorizontal,
  SquarePen,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useIsMobile } from '@/hooks/use-mobile'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { usePlaygroundStore } from '../store/use-playground-store'
import type {
  GroupOption,
  PlaygroundModelMeta,
  PlaygroundRequestMode,
  SessionConfig,
} from '../types'
import { type ModelCategoryFilter, ModelPicker } from './model-picker'

interface PlaygroundHeaderProps {
  models: PlaygroundModelMeta[]
  imageModelKeywords?: readonly string[]
  groups: GroupOption[]
  config: SessionConfig
  hasMessages: boolean
  isGenerating: boolean
  runningCount?: number
  modelPickerOpen: boolean
  onModelPickerOpenChange: (open: boolean) => void
  modelPickerCategory: ModelCategoryFilter
  onModelPickerCategoryChange: (cat: ModelCategoryFilter) => void
  onSelectModel: (
    modelName: string,
    preferredMode?: PlaygroundRequestMode
  ) => void
  onSelectGroup: (group: string) => void
  onNewChat: () => void
}

function countActiveStudioControls(config: SessionConfig): number {
  let count = 0
  if (config.systemInstruction.trim()) count++
  if (config.thinking.mode !== 'default') count++
  if (config.tools.webSearch) count++
  if (config.tools.codeExecution) count++
  if (config.tools.urlContext) count++
  if (config.tools.functions.some((f) => f.enabled && f.name.trim())) count++
  if (config.structuredOutput.mode !== 'off') count++
  if (Object.values(config.parameterEnabled).some(Boolean)) count++
  return count
}

export function PlaygroundHeader({
  models,
  imageModelKeywords,
  groups,
  config,
  hasMessages,
  isGenerating,
  runningCount = 0,
  modelPickerOpen,
  onModelPickerOpenChange,
  modelPickerCategory,
  onModelPickerCategoryChange,
  onSelectModel,
  onSelectGroup,
  onNewChat,
}: PlaygroundHeaderProps) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()
  const sidebarOpen = usePlaygroundStore((s) => s.sidebarOpen)
  const setSidebarOpen = usePlaygroundStore((s) => s.setSidebarOpen)
  const openStudioSettings = usePlaygroundStore((s) => s.openStudioSettings)

  const activeSettingsCount = countActiveStudioControls(config)
  const showSidebarToggle = isMobile || !sidebarOpen

  return (
    <header className='border-border/50 bg-background/85 flex h-13 shrink-0 items-center justify-between gap-2 border-b px-3 backdrop-blur-sm sm:px-4'>
      <div className='flex min-w-0 items-center gap-1.5'>
        <TooltipProvider delay={300}>
          {showSidebarToggle && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    onClick={() => setSidebarOpen(true)}
                    aria-label={t('Open sidebar')}
                    className='text-muted-foreground hover:text-foreground relative rounded-full'
                  />
                }
              >
                <PanelLeftOpen className='size-4' />
                {runningCount > 0 && (
                  <span className='bg-primary text-primary-foreground absolute -top-0.5 -right-0.5 inline-flex size-4 items-center justify-center rounded-full text-[10px] font-semibold'>
                    {runningCount}
                  </span>
                )}
              </TooltipTrigger>
              <TooltipContent>{t('Conversations')}</TooltipContent>
            </Tooltip>
          )}
        </TooltipProvider>

        <ModelPicker
          models={models}
          imageModelKeywords={imageModelKeywords}
          selectedModel={config.model}
          requestMode={config.requestMode}
          onSelectModel={onSelectModel}
          open={modelPickerOpen}
          onOpenChange={onModelPickerOpenChange}
          categoryFilter={modelPickerCategory}
          onCategoryFilterChange={onModelPickerCategoryChange}
          disabled={isGenerating}
        />

        {groups.length > 1 && (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  variant='ghost'
                  size='sm'
                  disabled={isGenerating}
                  className='text-muted-foreground hover:text-foreground hidden h-8 gap-1.5 rounded-full px-2.5 text-xs sm:inline-flex'
                />
              }
            >
              <Layers className='size-3.5' />
              <span className='max-w-[100px] truncate'>{config.group}</span>
            </DropdownMenuTrigger>
            <DropdownMenuContent align='start' className='w-56'>
              {groups.map((g) => {
                const isSelected = g.value === config.group
                return (
                  <DropdownMenuItem
                    key={g.value}
                    onClick={() => onSelectGroup(g.value)}
                    className='flex items-center justify-between gap-2'
                  >
                    <div className='flex min-w-0 items-center gap-2'>
                      <Check
                        className={
                          isSelected
                            ? 'text-primary size-3.5 shrink-0'
                            : 'size-3.5 shrink-0 opacity-0'
                        }
                      />
                      <div className='min-w-0'>
                        <div className='truncate text-xs font-medium'>
                          {g.label}
                        </div>
                        {g.desc && (
                          <div className='text-muted-foreground truncate text-[11px]'>
                            {g.desc}
                          </div>
                        )}
                      </div>
                    </div>
                    {typeof g.ratio === 'number' && (
                      <Badge
                        variant='secondary'
                        className='shrink-0 text-[10px]'
                      >
                        {g.ratio}x
                      </Badge>
                    )}
                  </DropdownMenuItem>
                )
              })}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      <div className='flex shrink-0 items-center gap-1.5'>
        <TooltipProvider delay={300}>
          {hasMessages && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    onClick={onNewChat}
                    aria-label={t('New Chat')}
                    className='text-muted-foreground hover:text-foreground rounded-full'
                  />
                }
              >
                <SquarePen className='size-4' />
              </TooltipTrigger>
              <TooltipContent>{t('New Chat')}</TooltipContent>
            </Tooltip>
          )}
        </TooltipProvider>

        <Button
          variant='outline'
          size='sm'
          onClick={() => openStudioSettings('general')}
          className='border-border/70 h-8 gap-1.5 rounded-full px-3 text-xs font-medium'
        >
          <SlidersHorizontal className='size-3.5' />
          <span className='hidden sm:inline'>{t('Studio Settings')}</span>
          {activeSettingsCount > 0 && (
            <span className='bg-primary text-primary-foreground inline-flex size-4 items-center justify-center rounded-full text-[10px] font-semibold'>
              {activeSettingsCount}
            </span>
          )}
        </Button>
      </div>
    </header>
  )
}
