import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Empty, EmptyDescription } from '@/components/ui/empty'
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { MultiSelect } from '@/components/multi-select'
import { getEnabledModels } from '@/features/channels/api'
import { formatServiceTierRate } from '@/features/pricing/lib/service-tier'
import {
  applyServiceTierSync,
  getServiceTierSync,
  getUpstreamChannels,
  previewServiceTierSync,
} from '../api'
import {
  exactTierModels,
  hasTierChange,
  previewTierBatches,
  tierSource,
  tierSyncUpdate,
  validTierInterval,
  type TierPair,
  type TierPreviewRequest,
  type TierPreviewResult,
  type TierRow,
  type TierSyncState,
  type TierSyncUpdate,
} from './service-tier-sync-helpers'

const sources = {
  openrouter: 'OpenRouter',
  openai: 'OpenAI',
  newapi: 'New API',
}
const queryKey = ['service-tier-sync']

type Actions = { busy: boolean; apply: (update: TierSyncUpdate) => void }

export function ServiceTierSync() {
  const { t } = useTranslation()
  const id = useId()
  const client = useQueryClient()
  const [source, setSource] = useState<keyof typeof sources>('openrouter')
  const [channelId, setChannelId] = useState<number | null>(null)
  const [selection, setSelection] = useState<string[] | null>(null)
  const [processed, setProcessed] = useState(0)
  const controller = useRef<AbortController | null>(null)
  useEffect(() => () => controller.current?.abort(), [])
  const state = useQuery({ queryKey, queryFn: getServiceTierSync })
  const channels = useQuery({
    queryKey: ['upstream-channels'],
    queryFn: getUpstreamChannels,
    enabled: source === 'newapi',
  })
  const channelOptions = (channels.data?.data ?? [])
    .filter(({ id }) => id > 0)
    .map(({ id, name }) => ({ value: id, label: `#${id} · ${name}` }))
  const activeChannel = channelOptions.find(({ value }) => value === channelId)
  const origin = tierSource(source, activeChannel?.value)
  let channelPlaceholder = t('Select Source Channel')
  if (channels.isPending) channelPlaceholder = t('Loading...')
  else if (!channelOptions.length) channelPlaceholder = t('No data available')
  const enabled = useQuery({
    queryKey: [...queryKey, 'enabled-models'],
    queryFn: async () => {
      const response = await getEnabledModels()
      if (!response.success) throw new Error(response.message)
      return exactTierModels(response.data ?? []).sort()
    },
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  const modelOptions = useMemo(
    () => enabled.data?.map((value) => ({ value, label: value })) ?? [],
    [enabled.data]
  )
  const models = selection ?? enabled.data ?? []
  const preview = useMutation({
    mutationFn: ({
      request,
      signal,
    }: {
      request: TierPreviewRequest
      signal: AbortSignal
    }) =>
      previewTierBatches(request, previewServiceTierSync, signal, setProcessed),
    onError: (error, { signal }) => {
      if (!signal.aborted) toast.error(error.message || t('Request failed'))
    },
  })
  function selectModels(names: string[] | null) {
    setSelection(names && exactTierModels(names))
    preview.reset()
  }
  const update = useMutation({
    mutationFn: applyServiceTierSync,
    onSuccess: (data) => {
      client.setQueryData(queryKey, data)
      preview.reset()
      toast.success(t('Updated successfully'))
    },
  })
  const busy = preview.isPending || update.isPending || state.isFetching
  const loadingModels = enabled.isFetching || enabled.isPending

  if (state.isError)
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {state.error.message || t('Failed to load')}
          <Button
            type='button'
            variant='outline'
            onClick={() => state.refetch()}
          >
            {t('Retry')}
          </Button>
        </AlertDescription>
      </Alert>
    )
  if (!state.data) return <Skeleton className='h-40' />

  return (
    <FieldGroup>
      <FieldSet className='min-w-0'>
        <FieldLegend>{t('Select Sync Source')}</FieldLegend>
        <FieldDescription>
          {t(
            'Manual rules take precedence over synced ratios, then built-in prices.'
          )}
        </FieldDescription>
        <FieldGroup className='sm:flex-row'>
          <Field data-disabled={busy}>
            <FieldLabel htmlFor={`${id}-source`}>{t('Source')}</FieldLabel>
            <Select<keyof typeof sources>
              items={sources}
              disabled={busy}
              value={source}
              onValueChange={(value) => {
                if (value === null) return
                setSource(value)
                preview.reset()
              }}
            >
              <SelectTrigger id={`${id}-source`} className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {Object.entries(sources).map(([key, name]) => (
                    <SelectItem key={key} value={key}>
                      {name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {source === 'newapi' && (
            <Field
              className='min-w-0'
              data-disabled={busy || !channelOptions.length}
            >
              <FieldLabel htmlFor={`${id}-channel`}>{t('Channel')}</FieldLabel>
              <Select<number>
                items={channelOptions}
                disabled={busy || !channelOptions.length}
                value={activeChannel?.value ?? null}
                onValueChange={(value) => {
                  setChannelId(value)
                  preview.reset()
                }}
              >
                <SelectTrigger id={`${id}-channel`} className='w-full'>
                  <SelectValue placeholder={channelPlaceholder} />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {channelOptions.map(({ value, label }) => (
                      <SelectItem key={value} value={value}>
                        {label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          )}
        </FieldGroup>
        <Field data-disabled={busy || loadingModels}>
          <div className='flex flex-wrap items-center gap-2'>
            <FieldLabel htmlFor={`${id}-models`}>
              {t('Models')} ({models.length})
            </FieldLabel>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              disabled={
                busy ||
                loadingModels ||
                !modelOptions.length ||
                selection === null
              }
              onClick={() => selectModels(null)}
            >
              {t('Select all')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              disabled={busy || loadingModels || !models.length}
              onClick={() => selectModels([])}
            >
              {t('Clear selection')}
            </Button>
          </div>
          <MultiSelect
            id={`${id}-models`}
            options={modelOptions}
            selected={models}
            onChange={selectModels}
            disabled={busy || loadingModels}
            placeholder={
              loadingModels
                ? t('Loading...')
                : t('Select models or add custom ones')
            }
            allowCreate
            maxVisibleChips={2}
          />
          {enabled.isError && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Failed to load enabled models')}
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={busy || loadingModels}
                  onClick={() => {
                    preview.reset()
                    void enabled.refetch()
                  }}
                >
                  {t('Retry')}
                </Button>
              </AlertDescription>
            </Alert>
          )}
          {enabled.isSuccess && (
            <FieldDescription>
              {modelOptions.length
                ? t(
                    'All enabled models are selected by default. Wildcards are skipped.'
                  )
                : t('No available models')}
            </FieldDescription>
          )}
        </Field>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            variant='outline'
            disabled={busy || loadingModels || !origin || !models.length}
            onClick={() => {
              if (!origin) return
              controller.current = new AbortController()
              setProcessed(0)
              preview.mutate({
                request: { ...origin, models },
                signal: controller.current.signal,
              })
            }}
          >
            {preview.isPending && <Spinner data-icon='inline-start' />}
            {t('Preview')}
          </Button>
          {preview.isPending && (
            <>
              <span role='status'>
                {processed} / {models.length}
              </span>
              <Button
                type='button'
                variant='ghost'
                onClick={() => {
                  controller.current?.abort()
                  preview.reset()
                }}
              >
                {t('Cancel')}
              </Button>
            </>
          )}
        </div>
      </FieldSet>
      {preview.data && <PreviewWarnings result={preview.data} />}
      {preview.data &&
        (preview.data.rows?.length ? (
          <TierSelection
            key={preview.submittedAt}
            rows={preview.data.rows}
            request={preview.variables.request}
            scheduled={!!state.data.schedule}
            busy={busy}
            apply={update.mutate}
          />
        ) : (
          <Empty>
            <EmptyDescription>{t('No results found')}</EmptyDescription>
          </Empty>
        ))}
      <SyncedRules {...state.data} busy={busy} apply={update.mutate} />
    </FieldGroup>
  )
}

function PreviewWarnings({ result }: { result: TierPreviewResult }) {
  const { t } = useTranslation()
  const { failures, warnings } = result
  if (!failures.length && !warnings.length) return null
  const failed = failures.reduce((sum, batch) => sum + batch.models.length, 0)
  return (
    <Alert variant={failed ? 'destructive' : 'default'}>
      <Collapsible>
        <div className='flex flex-wrap items-center gap-2'>
          {failed > 0 &&
            t('Models that failed to preview: {{count}}', { count: failed })}
          {warnings.length > 0 && (
            <span>
              {t('Warning')} ({warnings.length})
            </span>
          )}
          <CollapsibleTrigger
            render={<Button type='button' size='sm' variant='outline' />}
          >
            {t('Details')}
          </CollapsibleTrigger>
        </div>
        <CollapsibleContent>
          <AlertDescription className='max-h-48 overflow-y-auto wrap-anywhere'>
            <ul>
              {failures.map(({ models, message }) => (
                <li key={models[0]}>
                  {message || t('Request failed')}: {models.join(', ')}
                </li>
              ))}
              {warnings.map((warning, index) => (
                <li key={index}>{warning}</li>
              ))}
            </ul>
          </AlertDescription>
        </CollapsibleContent>
      </Collapsible>
    </Alert>
  )
}

function TierSelection({
  rows,
  request,
  scheduled,
  busy,
  apply,
}: Actions & {
  rows: TierRow[]
  request: TierPreviewRequest
  scheduled: boolean
}) {
  const { t } = useTranslation()
  const id = useId()
  const [selected, setSelected] = useState(() => new Set<TierRow>())
  const [automatic, setAutomatic] = useState(false)
  const [hours, setHours] = useState('24')
  const available = rows.filter((row) => !row.manual)
  const update = tierSyncUpdate(
    request,
    selected,
    automatic ? Number(hours) : null
  )
  const invalid = !validTierInterval(Number(hours))
  return (
    <FieldSet className='min-w-0 *:data-[slot=table-container]:max-h-96 *:data-[slot=table-container]:overflow-y-auto'>
      <FieldLegend>{t('Preview')}</FieldLegend>
      <FieldDescription>
        {t(
          'Local shows explicit rules only, not built-in prices. Manual matches cannot be selected.'
        )}
      </FieldDescription>
      <Table>
        <TableHeader className='bg-background sticky top-0'>
          <TableRow>
            <TableHead>
              <Checkbox
                aria-label={t('Select all')}
                disabled={busy || !available.length}
                checked={
                  !!available.length && selected.size === available.length
                }
                indeterminate={
                  selected.size > 0 && selected.size < available.length
                }
                onCheckedChange={(checked) =>
                  setSelected(new Set(checked ? available : []))
                }
              />
            </TableHead>
            <TableHead>{t('Model')}</TableHead>
            <TableHead>{t('Service tier')}</TableHead>
            <TableHead>{t('Local')}</TableHead>
            <TableHead>{t('Upstream')}</TableHead>
            <TableHead>{t('Status')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={`${row.model}/${row.tier}`}>
              <TableCell>
                <Checkbox
                  aria-label={`${row.model} · ${row.tier}`}
                  disabled={busy || row.manual}
                  checked={selected.has(row)}
                  onCheckedChange={(checked) => {
                    const next = new Set(selected)
                    if (checked) next.add(row)
                    else next.delete(row)
                    setSelected(next)
                  }}
                />
              </TableCell>
              <TableCell>{row.model}</TableCell>
              <TableCell>{row.tier}</TableCell>
              <TableCell className='min-w-32 whitespace-normal'>
                {row.local === null ? '—' : formatServiceTierRate(row.local, t)}
              </TableCell>
              <TableCell className='min-w-32 whitespace-normal'>
                {formatServiceTierRate(row.upstream, t)}
              </TableCell>
              <TableCell>
                {row.manual ? (
                  <Badge variant='outline'>{t('Manual rule')}</Badge>
                ) : hasTierChange(row) ? (
                  <Badge variant='secondary'>{t('Changed')}</Badge>
                ) : (
                  t('No changes')
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <Field orientation='horizontal' data-disabled={busy}>
        <Checkbox
          id={`${id}-auto`}
          checked={automatic}
          onCheckedChange={setAutomatic}
          disabled={busy}
        />
        <FieldLabel htmlFor={`${id}-auto`}>
          {scheduled
            ? t('Replace the current schedule with the selected pairs')
            : t('Automatically sync only the selected pairs')}
        </FieldLabel>
      </Field>
      {automatic && (
        <Field data-invalid={invalid} data-disabled={busy}>
          <FieldLabel htmlFor={id}>
            {t('Sync interval (1–168 whole hours)')}
          </FieldLabel>
          <Input
            id={id}
            type='number'
            min={1}
            max={168}
            step={1}
            value={hours}
            aria-invalid={invalid}
            disabled={busy}
            onChange={(event) => setHours(event.target.value)}
          />
        </Field>
      )}
      <Button
        type='button'
        className='self-start'
        disabled={busy || !update}
        onClick={() => update && apply(update)}
      >
        {t('Apply Sync')} ({selected.size})
      </Button>
    </FieldSet>
  )
}

function SyncedRules({
  rates,
  schedule,
  busy,
  apply,
}: Actions & TierSyncState) {
  const { t } = useTranslation()
  const [remove, setRemove] = useState<TierPair | null>(null)
  const rows = Object.entries(rates ?? {}).flatMap(([model, tiers]) =>
    Object.entries(tiers).map(([tier, rate]) => ({ model, tier, rate }))
  )
  return (
    <FieldSet className='min-w-0'>
      <FieldLegend>{t('Synced service tier ratios')}</FieldLegend>
      <div className='flex flex-wrap items-center gap-3'>
        <span>
          {t('Scheduled sync')}:{' '}
          {schedule
            ? `${sources[schedule.source]}${schedule.source === 'newapi' ? ` #${schedule.channel_id}` : ''} · ${schedule.interval_hours} ${t('hours')}`
            : t('Off')}
        </span>
        {schedule && (
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={busy}
            onClick={() => apply({ schedule: null })}
          >
            {t('Disable')}
          </Button>
        )}
      </div>
      {schedule && (
        <FieldDescription>
          {t('Disable the schedule before removing scheduled pairs.')}
        </FieldDescription>
      )}
      {rows.length ? (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('Model')}</TableHead>
              <TableHead>{t('Service tier')}</TableHead>
              <TableHead>{t('Multiplier')}</TableHead>
              <TableHead>{t('Scheduled sync')}</TableHead>
              <TableHead>{t('Remove')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(({ model, tier, rate }) => {
              const scheduled = schedule?.pairs.some(
                (pair) => pair.model === model && pair.tier === tier
              )
              return (
                <TableRow key={`${model}/${tier}`}>
                  <TableCell>{model}</TableCell>
                  <TableCell>{tier}</TableCell>
                  <TableCell className='min-w-40 whitespace-normal'>
                    {formatServiceTierRate(rate, t)}
                  </TableCell>
                  <TableCell>{scheduled ? t('Enabled') : '—'}</TableCell>
                  <TableCell>
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      disabled={busy || scheduled}
                      onClick={() => setRemove({ model, tier })}
                    >
                      {t('Remove')}
                    </Button>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      ) : (
        <Empty>
          <EmptyDescription>{t('No data')}</EmptyDescription>
        </Empty>
      )}
      <ConfirmDialog
        open={!!remove}
        onOpenChange={(open) => !open && setRemove(null)}
        destructive
        title={t('Remove synced ratio?')}
        desc={`${remove?.model} · ${remove?.tier}`}
        disabled={busy}
        confirmText={t('Remove')}
        handleConfirm={() => {
          if (remove) apply({ remove: [remove] })
          setRemove(null)
        }}
      />
    </FieldSet>
  )
}
