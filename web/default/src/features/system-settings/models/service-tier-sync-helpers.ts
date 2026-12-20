import {
  serviceTierRateSchema,
  tierComponents,
  type ServiceTierRate,
  type ServiceTierRates,
} from '@/features/pricing/lib/service-tier'

type Source =
  | { source: 'openrouter' | 'openai' }
  | { source: 'newapi'; channel_id: number }
export type TierPair = { model: string; tier: string }
export type TierPreviewRequest = Source & { models: string[] }
export type TierRow = TierPair & {
  local: ServiceTierRate | null
  upstream: ServiceTierRate
  manual: boolean
}
export type TierPreview = { rows: TierRow[] | null; warnings: string[] | null }
export type TierPreviewResult = {
  rows: TierRow[]
  warnings: string[]
  failures: { models: string[]; message: string }[]
}
export type TierSyncState = {
  rates: ServiceTierRates
  schedule: (Source & { interval_hours: number; pairs: TierPair[] }) | null
}
export type TierSyncUpdate = Partial<TierSyncState> & { remove?: TierPair[] }

const previewBatchSize = 50

export function exactTierModels(names: string[]): string[] {
  const models = new Set<string>()
  for (const name of names) {
    const model = name.trim().toLowerCase()
    if (model && !/[*?]/.test(model)) models.add(model)
  }
  return [...models]
}

export async function previewTierBatches(
  request: TierPreviewRequest,
  fetchBatch: (
    batch: TierPreviewRequest,
    signal: AbortSignal
  ) => Promise<TierPreview>,
  signal: AbortSignal,
  onProgress: (processed: number) => void
): Promise<TierPreviewResult> {
  const result: TierPreviewResult = { rows: [], warnings: [], failures: [] }
  const names = [...request.models].sort()
  for (let start = 0; start < names.length; start += previewBatchSize) {
    signal.throwIfAborted()
    const models = names.slice(start, start + previewBatchSize)
    try {
      const batch = await fetchBatch({ ...request, models }, signal)
      result.rows.push(...(batch.rows ?? []))
      result.warnings.push(...(batch.warnings ?? []))
    } catch (error) {
      result.failures.push({
        models,
        message: error instanceof Error ? error.message : String(error),
      })
    }
    signal.throwIfAborted()
    onProgress(start + models.length)
  }
  return result
}

export function tierSource(
  source: Source['source'],
  channelId?: number
): Source | null {
  if (source !== 'newapi') return { source }
  return channelId && Number.isSafeInteger(channelId) && channelId > 0
    ? { source, channel_id: channelId }
    : null
}

export function hasTierChange({ local, upstream }: TierRow) {
  if (local === null) return true
  const current = tierComponents(local)
  const next = tierComponents(upstream)
  return (
    current.input !== next.input ||
    current.output !== next.output ||
    current.cache_read !== next.cache_read ||
    current.cache_write !== next.cache_write
  )
}

export function validTierInterval(hours: number) {
  return Number.isInteger(hours) && hours >= 1 && hours <= 168
}

export function tierSyncUpdate(
  request: TierPreviewRequest,
  selected: Iterable<TierRow>,
  hours: number | null
): TierSyncUpdate | null {
  const rates: ServiceTierRates = Object.create(null)
  const pairs: TierPair[] = []
  for (const { model, tier, upstream, manual } of selected) {
    if (manual) continue
    if (!serviceTierRateSchema.safeParse(upstream).success) return null
    const tiers = (rates[model] ??= Object.create(null))
    tiers[tier] = upstream
    pairs.push({ model, tier })
  }
  if (!pairs.length) return null
  if (hours === null) return { rates }
  if (!validTierInterval(hours)) return null
  const source = tierSource(
    request.source,
    'channel_id' in request ? request.channel_id : undefined
  )
  if (!source) return null
  return { rates, schedule: { ...source, interval_hours: hours, pairs } }
}
