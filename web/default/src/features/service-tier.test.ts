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
import {
  hasTierChange,
  parseTierModels,
  tierSource,
  tierSyncUpdate,
  type TierPreviewRequest,
  type TierRow,
} from './system-settings/models/service-tier-sync-helpers'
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

  test('preserves numeric and component rules when switching editors', () => {
    const config = {
      '*': { flex: 0.5, standard: { input: 1 } },
      'gpt-5*': {
        priority: { input: 2, output: 3, cache_read: 0.25, cache_write: 4 },
      },
    }
    const result = validateServiceTierInput(JSON.stringify(config))
    assert.ok('rows' in result)
    assert.deepEqual(
      JSON.parse(serviceTierRatioSchema.parse(result.rows)),
      config
    )
    result.rows[2].output = ''
    result.rows[2].cache_read = '0.5'
    assert.deepEqual(
      JSON.parse(serviceTierRatioSchema.parse(result.rows))['gpt-5*'].priority,
      {
        input: 2,
        cache_read: 0.5,
        cache_write: 4,
      }
    )
    for (const field of ['output', 'cache_read', 'cache_write']) {
      const invalid = validateServiceTierInput([
        { ...result.rows[2], [field]: '0' },
      ])
      assert.ok('error' in invalid && invalid.field === field)
    }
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
      '{"*":{"a":{"output":1}}}',
      '{"*":{"a":{"input":0}}}',
      '{"*":{"a":{"input":"2"}}}',
      '{"*":{"a":{"input":1,"output":null}}}',
      '{"*":{"a":{"input":1,"cache_read":-1}}}',
      '{"*":{"a":{"input":1,"cache_write":1e400}}}',
      '{"*":{"a":{"input":1,"unknown":2}}}',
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

describe('service tier sync', () => {
  const row: TierRow = {
    model: 'gpt-5',
    tier: 'flex',
    manual: false,
    local: null,
    upstream: 0.5,
  }
  const preview: TierPreviewRequest = {
    source: 'newapi',
    channel_id: 7,
    models: [row.model],
  }

  test('accepts up to 50 distinct exact names and only includes positive New API channel IDs', () => {
    assert.deepEqual(parseTierModels(' a/b, c\r\na/b, '), ['a/b', 'c'])
    const many = Array.from({ length: 50 }, (_, i) => `model-${i}`)
    assert.deepEqual(parseTierModels(many.join(',')), many)
    for (const text of [
      ',\n ',
      'x*',
      '*',
      'a,b?',
      [...many, 'more'].join(','),
    ]) {
      assert.equal(parseTierModels(text), null)
    }
    assert.deepEqual(tierSource('openai', 7), { source: 'openai' })
    assert.deepEqual(tierSource('openrouter', 7), { source: 'openrouter' })
    assert.deepEqual(tierSource('newapi', 7), {
      source: 'newapi',
      channel_id: 7,
    })
    for (const id of [undefined, 0, -1, 1.5])
      assert.equal(tierSource('newapi', id), null)
  })

  test('keeps Claude names and selected tiers in the OpenRouter schedule', () => {
    const models = ['claude-opus-5-5', 'anthropic/claude-fable-5.2']
    assert.deepEqual(parseTierModels(models.join(', ')), models)
    const update = tierSyncUpdate(
      { source: 'openrouter', models },
      models.map((model) => ({ ...row, model, tier: 'priority', upstream: 2 })),
      24
    )
    assert.deepEqual(update?.schedule, {
      source: 'openrouter',
      interval_hours: 24,
      pairs: models.map((model) => ({ model, tier: 'priority' })),
    })
    assert.deepEqual(Object.keys(update?.rates ?? {}), models)
  })

  test('compares effective values, including the input fallback', () => {
    assert.ok(hasTierChange(row))
    assert.equal(
      hasTierChange({ ...row, local: { input: 0.5, output: 0.5 } }),
      false
    )
    assert.ok(hasTierChange({ ...row, local: { input: 0.5, cache_write: 1 } }))
  })

  test('only applies checked upstream rates and leaves schedules unchanged by default', () => {
    const manual = { ...row, manual: true, tier: 'scale' }
    const priority = {
      ...row,
      tier: 'priority',
      upstream: { input: 2, output: 3 },
    }
    const selected = [row, manual, priority]
    const rates = { 'gpt-5': { flex: 0.5, priority: priority.upstream } }
    assert.equal(tierSyncUpdate(preview, [manual], 24), null)
    assert.equal(tierSyncUpdate(preview, [{ ...row, upstream: 0 }], null), null)
    assert.deepEqual(
      JSON.parse(JSON.stringify(tierSyncUpdate(preview, selected, null))),
      { rates }
    )
    for (const interval_hours of [1, 168]) {
      assert.deepEqual(
        tierSyncUpdate(preview, selected, interval_hours)?.schedule,
        {
          source: 'newapi',
          channel_id: 7,
          interval_hours,
          pairs: [
            { model: 'gpt-5', tier: 'flex' },
            { model: 'gpt-5', tier: 'priority' },
          ],
        }
      )
    }
    for (const hours of [NaN, 0, 1.25, 169])
      assert.equal(tierSyncUpdate(preview, selected, hours), null)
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
  test('shows four component rates instead of a scalar and honors requested and mixed tiers', () => {
    const log = {
      requested_service_tier: 'fast',
      service_tier: 'default',
      service_tier_ratio: 9,
      service_tier_ratios: {
        input: 2,
        output: 3,
        cache_read: 0.25,
        cache_write: 4,
      },
    }
    const [badge] = formatServiceTiers(log, t)
    assert.equal(
      badge.label,
      'Request: Fast · Billing: Standard · Input 2× · Output 3× · Cache Read 0.25× · Cache Write 4×'
    )
    assert.ok(
      formatServiceTiers({ ...log, requested_service_tier: 'default' }, t)[0]
        .showInTable
    )
    const [mixed] = formatServiceTiers({ ...log, service_tier_mixed: true }, t)
    assert.equal(
      mixed.label,
      'Request: Fast · Billing: Multiple tiers (Realtime)'
    )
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
