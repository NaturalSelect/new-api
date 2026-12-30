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
  formatBillingCurrencyFromUSD,
  getCurrencyDisplay,
} from '@/lib/currency'
import { formatLogQuota } from '@/lib/format'
import type { StatusBadgeProps } from '@/components/status-badge'
import {
  BILLING_PRICING_VARS,
  normalizeTierLabel,
  parseTiersFromExpr,
  type ParsedTier,
} from '@/features/pricing/lib/billing-expr'
import { formatServiceTierRate } from '@/features/pricing/lib/service-tier'
import type { UsageLog } from '../data/schema'
import type { BillingPart, BillingTerm, LogOtherData } from '../types'

export { normalizeTierLabel }

const PARAM_OVERRIDE_ACTION_MAP: Record<string, string> = {
  set: 'Set',
  delete: 'Delete',
  copy: 'Copy',
  move: 'Move',
  append: 'Append',
  prepend: 'Prepend',
  trim_prefix: 'Trim Prefix',
  trim_suffix: 'Trim Suffix',
  ensure_prefix: 'Ensure Prefix',
  ensure_suffix: 'Ensure Suffix',
  trim_space: 'Trim Space',
  to_lower: 'To Lower',
  to_upper: 'To Upper',
  replace: 'Replace',
  regex_replace: 'Regex Replace',
  set_header: 'Set Header',
  delete_header: 'Delete Header',
  copy_header: 'Copy Header',
  move_header: 'Move Header',
  pass_headers: 'Pass Headers',
  sync_fields: 'Sync Fields',
  return_error: 'Return Error',
}

/**
 * Get localized label for a param override action
 */
export function getParamOverrideActionLabel(
  action: string,
  t: (key: string) => string
): string {
  const key = PARAM_OVERRIDE_ACTION_MAP[action.toLowerCase()]
  return key ? t(key) : action
}

/**
 * Parse a param override audit line into action and content
 */
export function parseAuditLine(
  line: string
): { action: string; content: string } | null {
  if (typeof line !== 'string') return null
  const firstSpace = line.indexOf(' ')
  if (firstSpace <= 0) return { action: line, content: line }
  return {
    action: line.slice(0, firstSpace),
    content: line.slice(firstSpace + 1),
  }
}

/**
 * Check if the log is a violation fee log
 */
export function isViolationFeeLog(other: LogOtherData | null): boolean {
  if (!other) return false
  return (
    other.violation_fee === true ||
    Boolean(other.violation_fee_code) ||
    Boolean(other.violation_fee_marker)
  )
}

/**
 * Parse the 'other' field from JSON string to object
 */
export function parseLogOther(other: string): LogOtherData | null {
  if (!other) return null
  try {
    return JSON.parse(other) as LogOtherData
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to parse log other field:', error)
    return null
  }
}

export function getLogTiming(
  log: Pick<UsageLog, 'use_time' | 'is_stream' | 'completion_tokens'>,
  other: LogOtherData | null
): {
  durationSeconds: number
  firstResponseSeconds: number | null
  tokensPerSecond: number | null
  decodeTps: number | null
} {
  const durationMs = other?.use_time_ms ?? log.use_time * 1000
  const firstResponseMs =
    log.is_stream && other?.frt != null && other.frt > 0 ? other.frt : null
  const decodeMs = firstResponseMs == null ? 0 : durationMs - firstResponseMs
  // NOTE: Older logs only store whole seconds, so short decode intervals are unreliable.
  const minDecodeMs = other?.use_time_ms == null ? 1000 : 1
  const tokens = log.completion_tokens
  return {
    durationSeconds: durationMs / 1000,
    firstResponseSeconds:
      firstResponseMs == null ? null : firstResponseMs / 1000,
    tokensPerSecond:
      tokens > 0 && durationMs > 0 ? (tokens * 1000) / durationMs : null,
    decodeTps:
      tokens > 0 && decodeMs >= minDecodeMs ? (tokens * 1000) / decodeMs : null,
  }
}

/**
 * Get time color based on duration (in seconds)
 */
export function getTimeColor(
  seconds: number
): 'success' | 'warning' | 'danger' {
  if (seconds < 10) return 'success'
  if (seconds < 30) return 'warning'
  return 'danger'
}

/**
 * Get first-response-token color based on latency (in seconds)
 */
export function getFirstResponseTimeColor(
  seconds: number
): 'success' | 'warning' | 'danger' {
  if (seconds < 5) return 'success'
  if (seconds < 10) return 'warning'
  return 'danger'
}

/**
 * Get throughput color based on generated tokens per second
 */
export function getThroughputColor(
  tokensPerSecond: number
): 'success' | 'warning' | 'danger' {
  if (tokensPerSecond >= 30) return 'success'
  if (tokensPerSecond >= 15) return 'warning'
  return 'danger'
}

/**
 * Get response color using throughput only when enough output tokens exist.
 */
export function getResponseTimeColor(
  seconds: number,
  completionTokens: number
): 'success' | 'warning' | 'danger' {
  if (completionTokens < 100 || seconds <= 0) return getTimeColor(seconds)
  return getThroughputColor(completionTokens / seconds)
}

export function formatRatioCompact(ratio: number | undefined): string {
  if (ratio == null || !Number.isFinite(ratio)) return '-'
  return ratio % 1 === 0
    ? String(ratio)
    : ratio.toFixed(4).replace(/\.?0+$/, '')
}

type TierBadge = {
  field: 'requested_service_tier' | 'service_tier' | 'speed'
  title: string
  label: string
  variant: StatusBadgeProps['variant']
}

function tierName(tier: string, t: (key: string) => string): string {
  switch (tier) {
    case 'auto':
      return t('Auto')
    case 'standard':
    case 'default':
      return t('Standard')
    case 'flex':
      return 'Flex'
    case 'priority':
      return 'Priority'
    case 'fast':
      return 'Fast'
    case 'ultrafast':
      return 'Ultrafast'
    default:
      return tier
  }
}

export function formatServiceTiers(
  other: LogOtherData | null,
  t: (key: string) => string
): TierBadge[] {
  const badges: TierBadge[] = []
  const calculation = other?.billing_calculation
  const skipTierRate =
    calculation?.fallback_quota != null ||
    calculation?.parts?.some((part) => part.status != null)
  const requested = other?.requested_service_tier
  const showRequest =
    typeof requested === 'string' &&
    !!requested &&
    (requested !== other?.service_tier || other?.service_tier_mixed)
  if (showRequest) {
    badges.push({
      field: 'requested_service_tier',
      title: t('Requested service tier'),
      label: tierName(requested, t),
      variant: 'neutral',
    })
  }
  for (const field of ['service_tier', 'speed'] as const) {
    const value = other?.[field]
    if (typeof value !== 'string' || !value.trim()) continue
    const tier = value.trim()
    const ratio = other?.[`${field}_ratio`]
    const mixed = field === 'service_tier' && other?.service_tier_mixed
    const showRate = field === 'speed' || (!mixed && !skipTierRate)
    const components =
      field === 'service_tier' && showRate
        ? other?.service_tier_ratios
        : undefined
    const hasRatio =
      showRate &&
      !components &&
      ratio != null &&
      Number.isFinite(ratio) &&
      ratio > 0
    let variant: TierBadge['variant'] = 'neutral'
    if (tier === 'ultrafast') variant = 'purple'
    else if (tier === 'priority' || tier === 'fast') variant = 'info'
    if (hasRatio && ratio < 1) variant = 'success'

    let label = mixed ? t('Multiple tiers (Realtime)') : tierName(tier, t)
    if (components) {
      label += ` · ${formatServiceTierRate(components, t)}`
    } else if (hasRatio) {
      const multiplier =
        ratio < 0.0001 ? String(ratio) : formatRatioCompact(ratio)
      label += ` · ${multiplier}×`
    }
    let title = t('Service tier')
    if (field === 'speed') title = t('Inference speed')
    else if (showRequest) title = t('Billed service tier')
    badges.push({ field, title, label, variant })
  }
  return badges
}

type Translate = (key: string) => string

// NOTE: Unit prices and pre-rounding costs can be much smaller than one quota unit.
export function formatBillingPrice(usd: number): string {
  return formatBillingCurrencyFromUSD(usd, {
    digitsLarge: 10,
    digitsSmall: 16,
    abbreviate: false,
  })
}

export function billingTermLabel(key: string, t: Translate): string {
  if (key === 'cc5m') return t('Cache Write (5m)')
  const variable = BILLING_PRICING_VARS.find((v) => v.key === key)
  return variable ? t(variable.shortLabel) : key
}

function formatTokenSum(terms: BillingTerm[], t: Translate): string {
  const ratio = terms[0].ratio
  const uniform = terms.every((term) => term.ratio === ratio)
  const charges = terms.map((term) => {
    const label = billingTermLabel(term.key, t)
    const price = formatBillingPrice(term.price)
    const charge = `${label} ${term.tokens.toLocaleString()} × ${price}/M`
    return uniform ? charge : `${charge} × ${term.ratio}`
  })
  const sum = `(${charges.join(' + ')})`
  if (uniform && ratio !== 1) return `${sum} × ${ratio} (${t('Service tier')})`
  return sum
}

function formatBillingPart(
  part: BillingPart,
  dynamic: boolean,
  t: Translate
): string {
  let amount: string
  if (part.evaluated_usd != null) {
    amount = formatBillingPrice(part.evaluated_usd)
    if (!part.status) amount += ` (${t('Expression')})`
  } else {
    const tokens = part.terms?.length ? formatTokenSum(part.terms, t) : ''
    amount = tokens || formatBillingPrice(0)
    if (part.fixed_usd != null) {
      const fixed = `${formatBillingPrice(part.fixed_usd)} (${t('Fixed price')})`
      amount = tokens ? `(${tokens} + ${fixed})` : fixed
    }
    if (part.multiplier != null && part.multiplier !== 1) {
      const label = dynamic ? t('Request multiplier') : t('Inference speed')
      amount += ` × ${part.multiplier} (${label})`
    }
  }
  if (part.status === 'explicit') {
    amount += ` (${t('The expression handles the service tier')})`
  } else if (part.status === 'unsupported') {
    amount += ` (${t('Complex expression: no automatic service tier adjustment')})`
  }
  return part.service_tier
    ? `[${tierName(part.service_tier, t)}] ${amount}`
    : amount
}

// NOTE: Legacy logs lack enough information to reconstruct settlement.
export function formatBillingCalculation(
  log: Pick<UsageLog, 'quota'>,
  other: LogOtherData | null,
  t: Translate
): string | null {
  const calc = other?.billing_calculation
  if (
    !calc ||
    !Number.isFinite(calc.group_ratio) ||
    !Number.isFinite(calc.unrounded_quota) ||
    !Number.isFinite(calc.quota_per_unit) ||
    calc.quota_per_unit <= 0
  ) {
    return null
  }

  // NOTE: A historical quota conversion can differ from today's display setting.
  const { config, meta } = getCurrencyDisplay()
  const showQuota =
    meta.kind === 'tokens' || calc.quota_per_unit !== config.quotaPerUnit
  const quotaAmount = (value: number): string => {
    if (showQuota) return `${value} ${t('Quota')}`
    return formatBillingPrice(value / calc.quota_per_unit)
  }

  let formula = ''
  if (calc.fallback_quota != null) {
    formula = `${quotaAmount(calc.fallback_quota)} (${t('Fallback after expression error, group ratio included')})`
  } else if (calc.parts?.length) {
    const dynamic = other.billing_mode === 'tiered_expr'
    const parts = calc.parts.map((part) => formatBillingPart(part, dynamic, t))
    formula = parts.length === 1 ? parts[0] : `(${parts.join(' + ')})`
    if (calc.group_ratio !== 1) {
      formula += ` × ${calc.group_ratio} (${t('Group Ratio')})`
    }
    if (showQuota) {
      formula += ` × ${calc.quota_per_unit.toLocaleString()} ${t('Quota')}/${formatBillingPrice(1)}`
    }
  }
  if (calc.fees_quota != null) {
    const fees = `${quotaAmount(calc.fees_quota)} (${t('Tool fees, group ratio included')})`
    formula = formula ? `(${formula} + ${fees})` : fees
  }
  if (!formula) return null
  if (calc.other_ratio != null && calc.other_ratio !== 1) {
    formula += ` × ${calc.other_ratio} (${t('Other multiplier')})`
  }

  const total = formatLogQuota(log.quota)
  if (calc.unrounded_quota !== log.quota) {
    return `${formula} = ${quotaAmount(calc.unrounded_quota)} → ${total} (${t('Rounding or minimum charge')})`
  }
  if (showQuota && meta.kind !== 'tokens') {
    return `${formula} = ${quotaAmount(log.quota)} → ${total}`
  }
  return `${formula} = ${total}`
}

/**
 * Format model name with mapping indicator
 */
export function formatModelName(
  log: UsageLog,
  other: LogOtherData | null
): {
  name: string
  isMapped: boolean
  actualModel?: string
} {
  const isMapped = !!(
    other?.is_model_mapped &&
    other?.upstream_model_name &&
    other.upstream_model_name !== ''
  )

  return {
    name: log.model_name,
    isMapped,
    actualModel: isMapped ? other.upstream_model_name : undefined,
  }
}

/**
 * Decode a base64-encoded billing expression. Safely returns an empty string
 * when the input is missing or malformed (e.g. legacy logs without expr_b64).
 */
export function decodeBillingExprB64(exprB64: string | undefined): string {
  if (!exprB64) return ''
  try {
    const binaryString =
      typeof window !== 'undefined'
        ? window.atob(exprB64)
        : Buffer.from(exprB64, 'base64').toString('binary')
    const bytes = new Uint8Array(binaryString.length)

    for (let i = 0; i < binaryString.length; i++) {
      bytes[i] = binaryString.charCodeAt(i)
    }

    if (typeof TextDecoder !== 'undefined') {
      return new TextDecoder().decode(bytes)
    }

    return decodeURIComponent(
      Array.prototype.map
        .call(bytes, (byte: number) => '%' + byte.toString(16).padStart(2, '0'))
        .join('')
    )
  } catch {
    return ''
  }
}

/**
 * Resolve which parsed tier corresponds to the matched_tier label in a log
 * entry. Missing or unknown labels do not fall back to another tier because
 * that would display guessed unit prices.
 */
export function resolveMatchedTier(
  tiers: ParsedTier[],
  matchedLabel: string | undefined
): ParsedTier | null {
  if (tiers.length === 0) return null
  if (!matchedLabel) return null
  const found = tiers.find((tier) => {
    const l1 = normalizeTierLabel(tier.label)
    const l2 = normalizeTierLabel(matchedLabel)
    return l1 === l2 && l1 !== ''
  })
  return found || null
}

/**
 * Tiered pricing summary derived from an `other` log payload using the
 * billing-expression library. Returns null when the entry is not a tiered
 * billing log or the expression failed to parse.
 */
export interface TieredBillingSummary {
  tiers: ParsedTier[]
  tier: ParsedTier
  priceEntries: Array<{ field: string; shortLabel: string; price: number }>
}

/**
 * Whether the request payload reports any cache-related token usage. Used to
 * suppress cache pricing rows from the tiered breakdown when the request did
 * not exercise the cache path (mirrors the classic frontend behaviour).
 */
export function hasAnyCacheTokens(
  other: LogOtherData | null | undefined
): boolean {
  if (!other) return false
  return (
    (other.cache_tokens || 0) > 0 ||
    (other.cache_creation_tokens || 0) > 0 ||
    (other.cache_creation_tokens_5m || 0) > 0 ||
    (other.cache_creation_tokens_1h || 0) > 0
  )
}

export function getTieredBillingSummary(
  other: LogOtherData | null
): TieredBillingSummary | null {
  if (!other || other.billing_mode !== 'tiered_expr') return null
  const exprStr = decodeBillingExprB64(other.expr_b64)
  if (!exprStr) return null
  const tiers = parseTiersFromExpr(exprStr)
  const tier = resolveMatchedTier(tiers, other.matched_tier)
  if (!tier) return null

  const cacheTokensPresent = hasAnyCacheTokens(other)

  const priceEntries: TieredBillingSummary['priceEntries'] = []
  for (const v of BILLING_PRICING_VARS) {
    if (!v.field) continue
    if (v.group === 'cache' && !cacheTokensPresent) continue
    const raw = tier[v.field as keyof ParsedTier]
    const price = Number(raw)
    if (Number.isFinite(price) && price > 0) {
      priceEntries.push({
        field: v.field,
        shortLabel: v.shortLabel,
        price,
      })
    }
  }
  return { tiers, tier, priceEntries }
}

/**
 * Calculate duration and return formatted result with color variant
 * @param submitTime - Submit timestamp
 * @param finishTime - Finish timestamp
 * @param unit - Unit of the timestamps ('seconds' or 'milliseconds')
 */
export function formatDuration(
  submitTime?: number,
  finishTime?: number,
  unit: 'seconds' | 'milliseconds' = 'milliseconds'
): { durationSec: number; variant: StatusBadgeProps['variant'] } | null {
  if (!submitTime || !finishTime) return null

  const durationSec =
    unit === 'milliseconds'
      ? (finishTime - submitTime) / 1000
      : finishTime - submitTime

  return { durationSec, variant: durationSec > 60 ? 'red' : 'green' }
}
