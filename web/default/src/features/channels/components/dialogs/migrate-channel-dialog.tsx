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
import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Check, Loader2, Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { useDebounce } from '@/hooks'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { searchChannels } from '../../api'
import {
  getChannelTypeLabel,
  handleMigrateChannelConfig,
} from '../../lib'
import type { Channel } from '../../types'
import { useChannels } from '../channels-provider'

type MigrateChannelDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type MigrationDirection = 'as-source' | 'as-target'

export function MigrateChannelDialog({
  open,
  onOpenChange,
}: MigrateChannelDialogProps) {
  const { t } = useTranslation()
  const { currentRow } = useChannels()
  const queryClient = useQueryClient()

  const [direction, setDirection] = useState<MigrationDirection>('as-source')
  const [selectedChannel, setSelectedChannel] = useState<Channel | null>(null)
  const [searchKeyword, setSearchKeyword] = useState('')
  const [overwriteName, setOverwriteName] = useState(false)
  const [overwriteStatus, setOverwriteStatus] = useState(false)
  const [isMigrating, setIsMigrating] = useState(false)

  const debouncedKeyword = useDebounce(searchKeyword, 300)

  useEffect(() => {
    if (!open) {
      setDirection('as-source')
      setSelectedChannel(null)
      setSearchKeyword('')
      setOverwriteName(false)
      setOverwriteStatus(false)
    }
  }, [open, currentRow?.id])

  const { data: searchData, isFetching: isSearching } = useQuery({
    queryKey: ['channels', 'migrate-picker', debouncedKeyword],
    queryFn: () =>
      searchChannels({
        keyword: debouncedKeyword.trim() || undefined,
        page_size: 20,
      }),
    enabled: open && Boolean(currentRow),
  })

  const candidateChannels = useMemo(() => {
    const items = searchData?.data?.items || []
    if (!currentRow) return items
    return items.filter((item) => item.id !== currentRow.id)
  }, [searchData, currentRow])

  if (!currentRow) return null

  const sourceChannel =
    direction === 'as-source' ? currentRow : selectedChannel
  const targetChannel =
    direction === 'as-source' ? selectedChannel : currentRow

  const handleSwapDirection = () => {
    setDirection((prev) => (prev === 'as-source' ? 'as-target' : 'as-source'))
  }

  const handleMigrate = async () => {
    if (!sourceChannel || !targetChannel) return
    setIsMigrating(true)
    await handleMigrateChannelConfig(
      {
        source_channel_id: sourceChannel.id,
        target_channel_id: targetChannel.id,
        overwrite_name: overwriteName,
        overwrite_status: overwriteStatus,
      },
      queryClient,
      () => {
        onOpenChange(false)
      }
    )
    setIsMigrating(false)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-lg'>
        <DialogHeader>
          <DialogTitle>{t('Migrate Channel Configuration')}</DialogTitle>
          <DialogDescription>
            {t(
              'Overwrite all configuration fields on the target channel while preserving its Key, multi-key state, and usage statistics.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4 py-2'>
          {/* Source / Target Summary with Swap */}
          <div className='bg-muted/40 flex items-center gap-2 rounded-lg border p-3'>
            <div className='min-w-0 flex-1'>
              <div className='text-muted-foreground text-xs'>
                {t('Source Channel')}
              </div>
              <div className='truncate text-sm font-medium'>
                {sourceChannel
                  ? `#${sourceChannel.id} ${sourceChannel.name}`
                  : t('Not selected')}
              </div>
            </div>

            <Button
              type='button'
              variant='outline'
              size='icon'
              className='h-8 w-8 shrink-0'
              onClick={handleSwapDirection}
              disabled={isMigrating}
              title={t('Swap source and target')}
            >
              <ArrowLeftRight className='h-4 w-4' />
            </Button>

            <div className='min-w-0 flex-1 text-right'>
              <div className='text-muted-foreground text-xs'>
                {t('Target Channel')}
              </div>
              <div className='truncate text-sm font-medium'>
                {targetChannel
                  ? `#${targetChannel.id} ${targetChannel.name}`
                  : t('Not selected')}
              </div>
            </div>
          </div>

          {/* Channel Picker */}
          <div className='space-y-2'>
            <Label>
              {direction === 'as-source'
                ? t('Select Target Channel')
                : t('Select Source Channel')}
            </Label>
            <div className='relative'>
              <Search className='text-muted-foreground absolute top-2.5 left-2.5 h-4 w-4' />
              <Input
                placeholder={t('Search channel by name or ID...')}
                value={searchKeyword}
                onChange={(e) => setSearchKeyword(e.target.value)}
                className='pl-8'
                disabled={isMigrating}
              />
            </div>

            <div className='max-h-48 overflow-y-auto rounded-md border'>
              {isSearching ? (
                <div className='text-muted-foreground flex items-center justify-center gap-2 py-6 text-sm'>
                  <Loader2 className='h-4 w-4 animate-spin' />
                  {t('Searching...')}
                </div>
              ) : candidateChannels.length === 0 ? (
                <div className='text-muted-foreground py-6 text-center text-sm'>
                  {t('No matching channels found')}
                </div>
              ) : (
                <div className='divide-y'>
                  {candidateChannels.map((ch) => {
                    const isSelected = selectedChannel?.id === ch.id
                    return (
                      <button
                        key={ch.id}
                        type='button'
                        onClick={() => setSelectedChannel(ch)}
                        disabled={isMigrating}
                        className={cn(
                          'hover:bg-accent flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-sm transition-colors',
                          isSelected && 'bg-accent'
                        )}
                      >
                        <div className='min-w-0 flex-1'>
                          <div className='flex items-center gap-2'>
                            <span className='text-muted-foreground font-mono text-xs'>
                              #{ch.id}
                            </span>
                            <span className='truncate font-medium'>
                              {ch.name}
                            </span>
                          </div>
                          <div className='text-muted-foreground mt-0.5 flex items-center gap-2 text-xs'>
                            <Badge variant='outline' className='text-[10px]'>
                              {getChannelTypeLabel(ch.type)}
                            </Badge>
                            {ch.group && <span>{ch.group}</span>}
                          </div>
                        </div>
                        {isSelected && (
                          <Check className='text-primary h-4 w-4 shrink-0' />
                        )}
                      </button>
                    )
                  })}
                </div>
              )}
            </div>
          </div>

          {/* Optional Overrides */}
          <div className='space-y-2.5'>
            <div className='flex items-center space-x-2'>
              <Checkbox
                id='migrate-overwrite-name'
                checked={overwriteName}
                onCheckedChange={(checked) => setOverwriteName(!!checked)}
                disabled={isMigrating}
              />
              <Label
                htmlFor='migrate-overwrite-name'
                className='text-sm font-normal'
              >
                {t('Overwrite target channel name')}
              </Label>
            </div>

            <div className='flex items-center space-x-2'>
              <Checkbox
                id='migrate-overwrite-status'
                checked={overwriteStatus}
                onCheckedChange={(checked) => setOverwriteStatus(!!checked)}
                disabled={isMigrating}
              />
              <Label
                htmlFor='migrate-overwrite-status'
                className='text-sm font-normal'
              >
                {t('Overwrite target channel status')}
              </Label>
            </div>
          </div>

          <p className='text-muted-foreground text-xs'>
            {t(
              'Target channel Key, multi-key status, balance, and used quota will be preserved. The source channel will not be modified.'
            )}
          </p>
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={isMigrating}
          >
            {t('Cancel')}
          </Button>
          <Button
            onClick={handleMigrate}
            disabled={!sourceChannel || !targetChannel || isMigrating}
          >
            {isMigrating && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
            {isMigrating ? t('Migrating...') : t('Confirm Migration')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
