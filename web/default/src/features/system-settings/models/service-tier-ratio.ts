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
import * as z from 'zod'
import {
  serviceTierRateSchema,
  type ServiceTierRates,
} from '@/features/pricing/lib/service-tier'

const ruleSchema = z.strictObject({
  model: z.string(),
  tier: z.string(),
  ratio: z.string(),
  output: z.string().optional(),
  cache_read: z.string().optional(),
  cache_write: z.string().optional(),
})

type Rule = z.infer<typeof ruleSchema>
export type ServiceTierInput = string | Rule[]

type ValidationResult =
  | { json: string; rows: Rule[] }
  | { error: string; index?: number; field?: keyof Rule }

function isMap(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

const invalidMap = 'Use a JSON object with at least one service tier per model.'
const invalidRatio =
  'Each multiplier must be a finite number greater than zero.'

// NOTE: Converting visual rows to a map on each keystroke would merge duplicate rules.
export function validateServiceTierInput(
  input: ServiceTierInput
): ValidationResult {
  const rows: Rule[] = typeof input === 'string' ? [] : input
  if (typeof input === 'string') {
    let data: unknown
    try {
      data = JSON.parse(input)
    } catch {
      return { error: 'Invalid JSON' }
    }
    if (!isMap(data)) return { error: invalidMap }
    const models = new Set<string>()
    for (const [model, tiers] of Object.entries(data)) {
      const normalized = model.trim().toLowerCase()
      if (models.has(normalized)) return { error: 'Duplicate model pattern.' }
      models.add(normalized)
      if (!isMap(tiers) || !Object.keys(tiers).length)
        return { error: invalidMap }
      for (const [tier, ratio] of Object.entries(tiers)) {
        const parsed = serviceTierRateSchema.safeParse(ratio)
        if (!parsed.success) {
          return {
            error: isMap(ratio)
              ? 'Use a positive input multiplier and only positive output, cache_read or cache_write overrides.'
              : invalidRatio,
          }
        }
        const rate = parsed.data
        if (typeof rate === 'number') {
          rows.push({ model, tier, ratio: String(rate) })
        } else {
          rows.push({
            model,
            tier,
            ratio: String(rate.input),
            output: String(rate.output ?? ''),
            cache_read: String(rate.cache_read ?? ''),
            cache_write: String(rate.cache_write ?? ''),
          })
        }
      }
    }
  }

  const rates: ServiceTierRates = Object.create(null)
  for (const [index, row] of rows.entries()) {
    const model = row.model.trim().toLowerCase()
    const tier = row.tier.trim().toLowerCase()
    const ratio = Number(row.ratio)
    if (!model || !/^[^*]*\*?$/.test(model)) {
      return {
        index,
        field: 'model',
        error: 'Enter a model name, a prefix ending in *, or *.',
      }
    }
    if (!/^[a-z0-9][a-z0-9_.:-]{0,63}$/.test(tier)) {
      return {
        index,
        field: 'tier',
        error:
          'Use 1–64 characters for the tier. Start with a letter or digit and use only A–Z, a–z, 0–9, _, ., : or -.',
      }
    }
    if (!Number.isFinite(ratio) || ratio <= 0) {
      return { index, field: 'ratio', error: invalidRatio }
    }
    const tiers = (rates[model] ??= Object.create(null))
    if (Object.hasOwn(tiers, tier)) {
      return {
        index,
        field: 'tier',
        error: 'Each model and service tier pair must be unique.',
      }
    }
    const overrides: Partial<
      Record<'output' | 'cache_read' | 'cache_write', number>
    > = {}
    for (const field of ['output', 'cache_read', 'cache_write'] as const) {
      if (!row[field]?.trim()) continue
      const value = Number(row[field])
      if (!Number.isFinite(value) || value <= 0) {
        return { index, field, error: invalidRatio }
      }
      overrides[field] = value
    }
    tiers[tier] =
      row.output == null && row.cache_read == null && row.cache_write == null
        ? ratio
        : { input: ratio, ...overrides }
  }
  return { rows, json: JSON.stringify(rates, null, 2) }
}

export const serviceTierRatioSchema = z
  .union([z.string(), z.array(ruleSchema)])
  .transform((input, ctx) => {
    const result = validateServiceTierInput(input)
    if ('error' in result) {
      ctx.addIssue({ code: 'custom', message: result.error })
      return z.NEVER
    }
    return result.json
  })
