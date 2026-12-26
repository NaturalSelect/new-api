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
import { test } from 'node:test'
import { formatUseTime } from '@/lib/format'
import { getLogTiming, parseLogOther } from './format'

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
