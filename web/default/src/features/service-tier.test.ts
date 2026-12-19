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
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from './channels/lib/channel-form'
import { channelSchema } from './channels/types'
import {
  serviceTierRatioSchema,
  validateServiceTierInput,
} from './system-settings/models/service-tier-ratio'
import { formatServiceTiers } from './usage-logs/lib/format'

describe('ServiceTierRatio', () => {
  test('round-trips JSON and visual rows including exact and wildcard models', () => {
    const config = {
      'gpt-5': { custom: 1.1, flex: 0.25 },
      'gpt-5*': { flex: 0.5 },
      'gpt-*': { flex: 0.75 },
      '*': { scale: 2 },
    }
    const result = validateServiceTierInput(JSON.stringify(config))
    assert.ok('rows' in result)
    assert.equal(result.rows.length, 5)
    assert.deepEqual(
      JSON.parse(serviceTierRatioSchema.parse(result.rows)),
      config
    )
    assert.equal(serviceTierRatioSchema.parse('{}'), '{}')
    assert.equal(serviceTierRatioSchema.parse([]), '{}')
  })

  test('rejects invalid maps, wildcard tiers and nonpositive or nonnumeric ratios', () => {
    for (const value of [
      '',
      '{',
      '[]',
      'null',
      '1',
      '{"*":null}',
      '{"*":[]}',
      '{"*":{}}',
      '{" ":{"a":1}}',
      '{"*x":{"a":1}}',
      '{"x**":{"a":1}}',
      '{"*":{" ":1}}',
      '{"*":{"*":1}}',
      '{"*":{"fle*":1}}',
      '{"*":{"-invalid":1}}',
      '{"foo":{"flex":1}," Foo ":{"scale":2}}',
      JSON.stringify({ '*': { ['a'.repeat(65)]: 1 } }),
      '{"*":{"a":null}}',
      '{"*":{"a":"2"}}',
      '{"*":{"a":false}}',
      '{"*":{"a":0}}',
      '{"*":{"a":-1}}',
      '{"*":{"a":1e400}}',
    ]) {
      assert.equal(
        serviceTierRatioSchema.safeParse(value).success,
        false,
        value
      )
    }
  })

  test('does not silently merge duplicate or incomplete visual rules', () => {
    const row = { model: 'gpt-5*', tier: 'flex', ratio: '0.5' }
    for (const edit of [
      { tier: ' FLEX ' },
      { tier: ' ' },
      { model: '' },
      { ratio: '' },
      { ratio: 'Infinity' },
      { ratio: '0' },
    ]) {
      assert.equal(
        serviceTierRatioSchema.safeParse([row, { ...row, ...edit }]).success,
        false
      )
    }
  })
})

test('channel settings persist service_tier independently of Claude speed', () => {
  for (const type of [1, 14, 24, 41, 58, 59]) {
    const { channel } = transformFormDataToCreatePayload({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      type,
      settings: '{"extra":true}',
      allow_service_tier: true,
      allow_speed: true,
    })
    const saved = channelSchema.parse({
      type: channel.type,
      settings: channel.settings,
      id: 1,
      key: '',
      name: 'test',
      status: 1,
      created_time: 0,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
    })
    const loaded = transformChannelToFormDefaults(saved)
    assert.equal(loaded.allow_service_tier, true)
    assert.equal(loaded.allow_speed, [14, 59].includes(type))
    const updated = transformFormDataToUpdatePayload(
      { ...loaded, allow_service_tier: false },
      saved.id
    )
    assert.ok(updated.settings)
    assert.equal(JSON.parse(updated.settings).allow_service_tier, false)
    assert.equal(JSON.parse(updated.settings).extra, true)
    assert.equal(
      transformChannelToFormDefaults({ ...saved, settings: updated.settings })
        .allow_service_tier,
      false
    )
  }
})

describe('usage log tier badges', () => {
  const t = (key: string) => key
  test('distinguishes a WebSocket Fast request from its billed tier', () => {
    const request = { requested_service_tier: 'fast' }
    const [downgrade] = formatServiceTiers(
      { ...request, service_tier: 'default' },
      t
    )
    assert.equal(downgrade.label, 'Request: Fast · Billing: Standard')
    assert.ok(downgrade.showInTable)
    assert.equal(formatServiceTiers(request, t)[0].label, 'Request: Fast')
    const [fast] = formatServiceTiers(
      { ...request, service_tier: 'fast', service_tier_ratio: 2 },
      t
    )
    assert.equal(fast.label, 'Fast · 2×')
  })
  test('keeps the service tier and speed multipliers separate', () => {
    const badges = formatServiceTiers(
      {
        service_tier: 'custom',
        service_tier_ratio: 0.5,
        speed: 'fast',
        speed_ratio: 6,
      },
      t
    )
    assert.deepEqual(
      badges.map((b) => b.label),
      ['custom · 0.5×', 'Fast · 6×']
    )
    assert.ok(badges.every((b) => b.showInTable))
  })
  test('shows discounts and custom tiers even without acceleration', () => {
    for (const tier of ['auto', 'default', 'flex', 'scale']) {
      const [badge] = formatServiceTiers(
        { service_tier: tier, service_tier_ratio: 0.5 },
        t
      )
      assert.ok(badge.showInTable)
      assert.match(badge.label, /0\.5×$/)
    }
    assert.equal(
      formatServiceTiers({ service_tier: 'custom' }, t)[0].label,
      'custom'
    )
    assert.deepEqual(formatServiceTiers(null, t), [])
  })
  test('does not imply one rate for a mixed Realtime session', () => {
    const [custom] = formatServiceTiers(
      { service_tier: 'mixed', service_tier_ratio: 2 },
      t
    )
    assert.equal(custom.label, 'mixed · 2×')
    const [badge] = formatServiceTiers(
      { service_tier: 'mixed', service_tier_mixed: true },
      t
    )
    assert.equal(badge.label, 'Multiple tiers (Realtime)')
    assert.ok(badge.showInTable)
  })
})
