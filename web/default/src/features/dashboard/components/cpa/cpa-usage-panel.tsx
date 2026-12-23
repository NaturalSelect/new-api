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
import { useMemo } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { KeyRound, RotateCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import { TruncatedText } from '@/components/truncated-text'
import { getCPAUsage, refreshCPAUsage } from '@/features/dashboard/api'
import type { CPAUsageItem } from '@/features/dashboard/types'
import { PanelWrapper } from '../ui/panel-wrapper'
import { CPAUsageBar } from './cpa-usage-bar'

const CPA_USAGE_QUERY_KEY = ['dashboard', 'cpa-usage']

function groupByType(items: CPAUsageItem[]) {
  const groups = new Map<string, CPAUsageItem[]>()
  for (const item of items) {
    const key = item.type || 'unknown'
    const list = groups.get(key) ?? []
    list.push(item)
    groups.set(key, list)
  }
  return groups
}

const TYPE_SORT_FALLBACK_PRIORITY = Infinity

function buildTypePriority(typeOrder: string[]): Record<string, number> {
  const priority: Record<string, number> = {}
  typeOrder.forEach((type, index) => {
    priority[type.toLowerCase()] = index
  })
  return priority
}

function sortGroupEntries(
  groups: Map<string, CPAUsageItem[]>,
  typeOrder: string[]
): [string, CPAUsageItem[]][] {
  const priorityByType = buildTypePriority(typeOrder)
  return Array.from(groups.entries()).sort(([typeA], [typeB]) => {
    const priorityA =
      priorityByType[typeA.toLowerCase()] ?? TYPE_SORT_FALLBACK_PRIORITY
    const priorityB =
      priorityByType[typeB.toLowerCase()] ?? TYPE_SORT_FALLBACK_PRIORITY
    if (priorityA !== priorityB) return priorityA - priorityB
    return typeA.localeCompare(typeB)
  })
}

function CredentialRow(props: { item: CPAUsageItem }) {
  const { t } = useTranslation()
  const observedDisplay = dayjs(props.item.observed_at).isValid()
    ? dayjs(props.item.observed_at).fromNow()
    : null
  const usageWindowCount = [
    props.item.usage_7d,
    props.item.usage_5h,
    props.item.usage_monthly,
  ].filter(Boolean).length
  const usageGridClass =
    usageWindowCount === 1
      ? 'sm:grid-cols-1'
      : usageWindowCount === 3
        ? 'sm:grid-cols-3'
        : 'sm:grid-cols-2'

  return (
    <div className='hover:bg-muted/40 flex flex-col gap-3 px-3 py-3 transition-colors sm:flex-row sm:items-center sm:gap-6 sm:px-5'>
      <div className='flex min-w-0 items-center gap-2 sm:w-40 sm:shrink-0 md:w-48'>
        <TruncatedText
          text={props.item.name}
          className='text-sm font-medium'
          maxWidth='max-w-full'
        />
      </div>
      <div className={cn('grid flex-1 grid-cols-1 gap-3', usageGridClass)}>
        {props.item.usage_7d && (
          <CPAUsageBar
            label={t('7-day')}
            percent={props.item.usage_7d.percent}
            resetAt={props.item.usage_7d.reset_at}
          />
        )}
        {props.item.usage_5h && (
          <CPAUsageBar
            label={t('5-hour')}
            percent={props.item.usage_5h.percent}
            resetAt={props.item.usage_5h.reset_at}
          />
        )}
        {props.item.usage_monthly && (
          <CPAUsageBar
            label={t('Monthly')}
            percent={props.item.usage_monthly.percent}
            resetAt={props.item.usage_monthly.reset_at}
          />
        )}
      </div>
      {observedDisplay && (
        <span className='text-muted-foreground/70 shrink-0 text-xs sm:w-28 sm:text-right md:w-32'>
          {t('Observed')} {observedDisplay}
        </span>
      )}
    </div>
  )
}

export function CPAUsagePanel() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const { data, isLoading } = useQuery({
    queryKey: CPA_USAGE_QUERY_KEY,
    queryFn: getCPAUsage,
    select: (res) =>
      res.success
        ? res.data
        : {
            usage: [] as CPAUsageItem[],
            updated_at: 0,
            configured: false,
            type_order: [] as string[],
          },
    staleTime: 60_000,
  })

  const refreshMutation = useMutation({
    mutationFn: refreshCPAUsage,
    onSuccess: (res) => {
      if (res.success && res.data) {
        queryClient.setQueryData(CPA_USAGE_QUERY_KEY, res)
      }
    },
  })

  const usage = data?.usage ?? []
  const updatedAt = data?.updated_at ?? 0
  const configured = data?.configured ?? false
  const typeOrder = data?.type_order ?? []
  const groups = useMemo(() => groupByType(usage), [usage])
  const sortedGroups = useMemo(
    () => sortGroupEntries(groups, typeOrder),
    [groups, typeOrder]
  )
  const updatedAtDisplay = updatedAt ? dayjs.unix(updatedAt).fromNow() : null

  const emptyMessage = configured
    ? t(
        'No usage data available. Data appears after CPA receives upstream responses.'
      )
    : t('CPA service is not configured. Go to Settings to set it up.')

  return (
    <PanelWrapper
      title={
        <span className='flex items-center gap-2'>
          <KeyRound className='text-muted-foreground/60 size-4' />
          {t('CPA Credential Usage')}
        </span>
      }
      description={
        updatedAtDisplay ? `${t('Last synced')} ${updatedAtDisplay}` : undefined
      }
      loading={isLoading}
      empty={usage.length === 0}
      emptyMessage={emptyMessage}
      height='h-96'
      contentClassName='p-0'
      headerActions={
        <Button
          variant='ghost'
          size='sm'
          onClick={() => refreshMutation.mutate()}
          disabled={refreshMutation.isPending}
          className='size-7 p-0'
        >
          <RotateCw
            className={cn(
              'size-3.5',
              refreshMutation.isPending && 'animate-spin'
            )}
            aria-label={t('Refresh')}
          />
        </Button>
      }
    >
      <ScrollArea className='h-96'>
        <div>
          {sortedGroups.map(([type, items], groupIdx) => (
            <div key={type}>
              <div className='bg-muted/30 border-border/60 flex items-center gap-2 border-b px-3 py-2 sm:px-5'>
                <Badge variant='outline' className='capitalize'>
                  {t(type.charAt(0).toUpperCase() + type.slice(1))}
                </Badge>
                <span className='text-muted-foreground/40 font-mono text-xs tabular-nums'>
                  {items.length}
                </span>
              </div>
              {items.map((item, itemIdx) => (
                <div
                  key={item.id}
                  className={cn(
                    itemIdx < items.length - 1 && 'border-border/40 border-b',
                    groupIdx < sortedGroups.length - 1 &&
                      itemIdx === items.length - 1 &&
                      'border-border/60 border-b'
                  )}
                >
                  <CredentialRow item={item} />
                </div>
              ))}
            </div>
          ))}
        </div>
      </ScrollArea>
    </PanelWrapper>
  )
}
