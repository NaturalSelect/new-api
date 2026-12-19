import { useId, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { formatServiceTierRate } from '@/features/pricing/lib/service-tier'
import {
  applyServiceTierSync,
  getServiceTierSync,
  getUpstreamChannels,
  previewServiceTierSync,
} from '../api'
import {
  hasTierChange,
  parseTierModels,
  tierSource,
  tierSyncUpdate,
  validTierInterval,
  type TierPair,
  type TierPreviewRequest,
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
  const [channelId, setChannelId] = useState(0)
  const [text, setText] = useState('')
  const state = useQuery({ queryKey, queryFn: getServiceTierSync })
  const channels = useQuery({
    queryKey: ['upstream-channels'],
    queryFn: getUpstreamChannels,
    enabled: source === 'newapi',
  })
  const options = channels.data?.data?.filter(({ id }) => id > 0) ?? []
  const origin = tierSource(
    source,
    options.find(({ id }) => id === channelId)?.id
  )
  const models = parseTierModels(text)
  const preview = useMutation({ mutationFn: previewServiceTierSync })
  const update = useMutation({
    mutationFn: applyServiceTierSync,
    onSuccess: (data) => {
      client.setQueryData(queryKey, data)
      preview.reset()
      toast.success(t('Updated successfully'))
    },
  })
  const busy = preview.isPending || update.isPending || state.isFetching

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
            <NativeSelect
              id={`${id}-source`}
              disabled={busy}
              value={source}
              onChange={(event) => {
                setSource(event.target.value as keyof typeof sources)
                preview.reset()
              }}
            >
              {Object.entries(sources).map(([key, name]) => (
                <NativeSelectOption key={key} value={key}>
                  {name}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
          {source === 'newapi' && (
            <Field data-disabled={busy || !options.length}>
              <FieldLabel htmlFor={`${id}-channel`}>{t('Channel')}</FieldLabel>
              <NativeSelect
                id={`${id}-channel`}
                disabled={busy || !options.length}
                value={channelId}
                onChange={(event) => {
                  setChannelId(Number(event.target.value))
                  preview.reset()
                }}
              >
                <NativeSelectOption value='0' disabled>
                  {channels.isPending
                    ? t('Loading...')
                    : options.length
                      ? t('Select Source Channel')
                      : t('No data available')}
                </NativeSelectOption>
                {options.map(({ id, name }) => (
                  <NativeSelectOption key={id} value={id}>
                    #{id} · {name}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </Field>
          )}
        </FieldGroup>
        <Field data-invalid={!!text && !models} data-disabled={busy}>
          <FieldLabel htmlFor={`${id}-models`}>{t('Models')}</FieldLabel>
          <Textarea
            id={`${id}-models`}
            rows={2}
            placeholder={
              source === 'openrouter'
                ? 'gpt-5, claude-opus-5-5, anthropic/claude-fable-5.2'
                : 'gpt-5, gpt-5-mini'
            }
            value={text}
            disabled={busy}
            aria-invalid={!!text && !models}
            aria-describedby={`${id}-hint`}
            onChange={(event) => {
              setText(event.target.value)
              preview.reset()
            }}
          />
          <FieldDescription id={`${id}-hint`}>
            {t(
              'Enter 1–50 exact model names separated by commas or new lines. Wildcards are not allowed.'
            )}
          </FieldDescription>
        </Field>
        <Button
          type='button'
          className='self-start'
          variant='outline'
          disabled={busy || !origin || !models}
          onClick={() =>
            origin && models && preview.mutate({ ...origin, models })
          }
        >
          {preview.isPending ? t('Loading...') : t('Preview')}
        </Button>
      </FieldSet>
      {preview.data?.warnings?.map((warning, index) => (
        <Alert key={index}>
          <AlertDescription>{warning}</AlertDescription>
        </Alert>
      ))}
      {preview.data &&
        (preview.data.rows?.length ? (
          <TierSelection
            key={preview.submittedAt}
            rows={preview.data.rows}
            request={preview.variables}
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
  const [selected, setSelected] = useState<TierRow[]>([])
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
    <FieldSet className='min-w-0'>
      <FieldLegend>{t('Preview')}</FieldLegend>
      <FieldDescription>
        {t(
          'Local shows explicit rules only, not built-in prices. Manual matches cannot be selected.'
        )}
      </FieldDescription>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>
              <Checkbox
                aria-label={t('Select all')}
                disabled={busy || !available.length}
                checked={
                  !!available.length && selected.length === available.length
                }
                indeterminate={
                  selected.length > 0 && selected.length < available.length
                }
                onCheckedChange={(checked) =>
                  setSelected(checked ? available : [])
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
                  checked={selected.includes(row)}
                  onCheckedChange={(checked) =>
                    setSelected((prev) =>
                      checked ? [...prev, row] : prev.filter((r) => r !== row)
                    )
                  }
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
        {t('Apply Sync')} ({selected.length})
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
