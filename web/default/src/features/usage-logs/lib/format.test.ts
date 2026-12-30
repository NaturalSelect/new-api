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
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatLogQuota, formatUseTime } from '@/lib/format'
import type { BillingCalculation, LogOtherData } from '../types'
import {
  formatBillingCalculation,
  formatServiceTiers,
  getLogTiming,
  parseLogOther,
} from './format'

const stream = { use_time: 1, is_stream: true, completion_tokens: 80 }

test('uses elapsed milliseconds for both overall and decode speed', () => {
  const other = parseLogOther('{"use_time_ms":1600,"frt":1400}')
  assert.deepEqual(getLogTiming(stream, other), {
    durationSeconds: 1.6,
    firstResponseSeconds: 1.4,
    tokensPerSecond: 50,
    decodeTps: 400,
  })
})

test('shows subsecond requests even when the whole-second field is zero', () => {
  const timing = getLogTiming(
    { ...stream, use_time: 0 },
    { use_time_ms: 640, frt: 40 }
  )
  assert.equal(formatUseTime(timing.durationSeconds), '640ms')
  assert.ok(timing.firstResponseSeconds != null)
  assert.equal(formatUseTime(timing.firstResponseSeconds), '40ms')
  assert.equal(timing.tokensPerSecond, 125)
  assert.equal(formatUseTime(1.999), '1.999s')
  assert.equal(formatUseTime(119.999), '1m 59.999s')
})

test('rounds timing badges to tenths of a second but keeps milliseconds below one second', () => {
  assert.equal(formatUseTime(1.409, 'compact'), '1.4s')
  assert.equal(formatUseTime(2, 'compact'), '2s')
  assert.equal(formatUseTime(0.64, 'compact'), '640ms')
  assert.equal(formatUseTime(61.45, 'compact'), '1m 1.5s')
  assert.equal(formatUseTime(119.999, 'compact'), '2m 0s')
})

test('keeps the whole-second fallback and short decode guard for older logs', () => {
  assert.equal(getLogTiming(stream, null).tokensPerSecond, 80)
  assert.equal(getLogTiming(stream, { frt: 400 }).decodeTps, null)
  assert.equal(getLogTiming(stream, { frt: 1400 }).decodeTps, null)
  assert.equal(
    getLogTiming({ ...stream, use_time: 2 }, { frt: 1000 }).decodeTps,
    80
  )
})

test('requires a measured token and a positive interval for decode speed', () => {
  const other = { use_time_ms: 600, frt: 400 }
  assert.equal(getLogTiming(stream, { ...other, frt: 600 }).decodeTps, null)
  assert.equal(getLogTiming(stream, { ...other, frt: -1000 }).decodeTps, null)
  assert.equal(getLogTiming(stream, { use_time_ms: 600 }).decodeTps, null)
  assert.equal(
    getLogTiming({ ...stream, is_stream: false }, other).decodeTps,
    null
  )
  assert.equal(getLogTiming(stream, { use_time_ms: 0 }).tokensPerSecond, null)
})

describe('billing calculation', () => {
  const t = (key: string): string => key
  const price = (usd: number): string =>
    formatBillingCurrencyFromUSD(usd, { digitsSmall: 14 })
  const input = { key: 'p', tokens: 100, price: 2, ratio: 2 }
  const output = { key: 'c', tokens: 25, price: 8, ratio: 2 }
  const dynamic = { billing_mode: 'tiered_expr' }

  function calculation(
    quota: number,
    billing: Partial<BillingCalculation>,
    other: LogOtherData = {}
  ): string | null {
    return formatBillingCalculation(
      { quota },
      {
        ...other,
        billing_calculation: {
          quota_per_unit: 500_000,
          group_ratio: 1,
          unrounded_quota: quota,
          ...billing,
        },
      },
      t
    )
  }

  test('factors a scalar tier out of the token sum and applies speed only once', () => {
    const part = {
      service_tier: 'priority',
      terms: [input, output],
      multiplier: 6,
    }
    const formula = calculation(
      1200,
      { parts: [part], group_ratio: 0.5 },
      { model_ratio: 12, service_tier_ratio: 2, speed_ratio: 6 }
    )
    assert.equal(
      formula,
      `[Priority] (Input 100 × ${price(2)}/M + Output 25 × ${price(8)}/M) × 2 (Service tier) × 6 (Inference speed) × 0.5 (Group Ratio) = ${formatLogQuota(1200)}`
    )
  })

  test('separates dynamic component rates, fixed charges and already grouped fees', () => {
    const terms = [
      input,
      { ...output, ratio: 1.5 },
      { key: 'cr', tokens: 40, price: 0.25, ratio: 1 },
      { key: 'cc5m', tokens: 10, price: 3, ratio: 3 },
    ]
    const formula = calculation(
      1000,
      {
        parts: [{ terms, fixed_usd: 0.0012, multiplier: 1.5 }],
        group_ratio: 0.5,
        fees_quota: 50,
        other_ratio: 1.25,
      },
      dynamic
    )
    assert.equal(
      formula,
      `(((Input 100 × ${price(2)}/M × 2 + Output 25 × ${price(8)}/M × 1.5 + ` +
        `Cache Read 40 × ${price(0.25)}/M × 1 + Cache Write (5m) 10 × ${price(3)}/M × 3) + ` +
        `${price(0.0012)} (Fixed price)) × 1.5 (Request multiplier) × 0.5 (Group Ratio) + ` +
        `${price(0.0001)} (Tool fees, group ratio included)) × 1.25 (Other multiplier) = ${formatLogQuota(1000)}`
    )
  })

  test('keeps a dynamic fixed charge outside the scalar tier multiplier', () => {
    const part = { terms: [input], fixed_usd: 0.001 }
    assert.equal(
      calculation(700, { parts: [part] }, dynamic),
      `((Input 100 × ${price(2)}/M) × 2 (Service tier) + ${price(0.001)} (Fixed price)) = ${formatLogQuota(700)}`
    )
  })

  test('labels mixed realtime buckets and groups the sum only once', () => {
    const audio = { key: 'ao', tokens: 50, price: 6, ratio: 2 }
    const formula = calculation(280, {
      parts: [
        { service_tier: 'flex', terms: [{ ...input, ratio: 0.5 }] },
        { service_tier: 'priority', terms: [audio] },
      ],
      group_ratio: 0.8,
    })
    assert.equal(
      formula,
      `([Flex] (Input 100 × ${price(2)}/M) × 0.5 (Service tier) + ` +
        `[Priority] (Audio Out 50 × ${price(6)}/M) × 2 (Service tier)) × 0.8 (Group Ratio) = ${formatLogQuota(280)}`
    )
  })

  test('an explicit expression can evaluate to zero and replaces the whole part', () => {
    const formula = calculation(
      0,
      {
        parts: [
          {
            status: 'explicit',
            evaluated_usd: 0,
            terms: [input],
            multiplier: 6,
          },
        ],
      },
      { ...dynamic, service_tier_ratio: 2 }
    )
    assert.equal(
      formula,
      `${price(0)} (The expression handles the service tier) = ${formatLogQuota(0)}`
    )
  })

  test('reports an unsupported expression without a tier and uses the recorded total', () => {
    const formula = calculation(
      61,
      {
        parts: [{ status: 'unsupported', evaluated_usd: 0.000123 }],
        unrounded_quota: 61.5,
      },
      dynamic
    )
    assert.equal(
      formula,
      `${price(0.000123)} (Complex expression: no automatic service tier adjustment) = ${price(0.000123)} → ${formatLogQuota(61)} (Rounding or minimum charge)`
    )
  })

  test('a fallback replaces the grouped subtotal, including a zero fallback', () => {
    for (const fallback of [0, 20]) {
      const quota = (fallback + 10) * 2
      const formula = calculation(
        quota,
        {
          fallback_quota: fallback,
          group_ratio: 3,
          fees_quota: 10,
          other_ratio: 2,
        },
        dynamic
      )
      assert.equal(
        formula,
        `(${price(fallback / 500_000)} (Fallback after expression error, group ratio included) + ` +
          `${price(0.00002)} (Tool fees, group ratio included)) × 2 (Other multiplier) = ${formatLogQuota(quota)}`
      )
    }
  })

  test('does not advertise a skipped tier rate or hide the independent speed', () => {
    const badges = formatServiceTiers(
      {
        ...dynamic,
        service_tier: 'priority',
        service_tier_ratio: 2,
        speed: 'fast',
        speed_ratio: 6,
        billing_calculation: {
          parts: [{ status: 'explicit', evaluated_usd: 0 }],
          quota_per_unit: 500_000,
          group_ratio: 1,
          unrounded_quota: 0,
        },
      },
      t
    )
    assert.deepEqual(
      badges.map((badge) => badge.label),
      ['Priority', 'Fast · 6×']
    )
  })

  test('shows the recorded quota conversion when it differs from the display setting', () => {
    const units = 1_000_000
    const formula = calculation(225, {
      parts: [{ terms: [input] }],
      group_ratio: 0.5,
      quota_per_unit: units,
      fees_quota: 25,
    })
    assert.equal(
      formula,
      `((Input 100 × ${price(2)}/M) × 2 (Service tier) × 0.5 (Group Ratio) × ` +
        `${units.toLocaleString()} Quota/${price(1)} + 25 Quota (Tool fees, group ratio included)) = 225 Quota → ${formatLogQuota(225)}`
    )
  })

  test('preserves tiny prices and charges before the minimum quota adjustment', () => {
    const formula = calculation(1, {
      parts: [{ terms: [{ key: 'p', tokens: 1, price: 1e-8, ratio: 1 }] }],
      unrounded_quota: 5e-9,
    })
    assert.equal(
      formula,
      `(Input 1 × ${price(1e-8)}/M) = ${price(1e-14)} → ${formatLogQuota(1)} (Rounding or minimum charge)`
    )
  })

  test('preserves zero multipliers instead of defaulting them to one', () => {
    const part = { fixed_usd: 1, multiplier: 0 }
    assert.equal(
      calculation(
        0,
        { parts: [part], group_ratio: 0, other_ratio: 0 },
        dynamic
      ),
      `${price(1)} (Fixed price) × 0 (Request multiplier) × 0 (Group Ratio) × 0 (Other multiplier) = ${formatLogQuota(0)}`
    )
  })

  test('does not reconstruct historical prices from ratios or expressions', () => {
    const log = { quota: 50 }
    assert.equal(formatBillingCalculation(log, null, t), null)
    assert.equal(
      formatBillingCalculation(
        log,
        { model_ratio: 1, service_tier_ratio: 2 },
        t
      ),
      null
    )
    assert.equal(
      formatBillingCalculation(log, { ...dynamic, expr_b64: 'cCAqIDI=' }, t),
      null
    )
    assert.equal(calculation(50, { parts: [] }), null)
  })
})
