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
export type TierPreview = { rows: TierRow[]; warnings: string[] }
export type TierSyncState = {
  rates: ServiceTierRates
  schedule: (Source & { interval_hours: number; pairs: TierPair[] }) | null
}
export type TierSyncUpdate = Partial<TierSyncState> & { remove?: TierPair[] }

export function parseTierModels(text: string) {
  const models = [
    ...new Set(
      text
        .split(/[,\r\n]/)
        .map((name) => name.trim())
        .filter(Boolean)
    ),
  ]
  if (
    !models.length ||
    models.length > 50 ||
    models.some((model) => /[*?]/.test(model))
  )
    return null
  return models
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
  selected: TierRow[],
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
