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

// NOTE: Keep in sync with pkg/requestcompression.
export const REQUEST_COMPRESSION_ALGORITHMS = [
  { value: 'gzip', levels: { min: 1, max: 9 } },
  { value: 'deflate', levels: { min: 1, max: 9 } },
  { value: 'br', levels: { min: 0, max: 11 } },
  { value: 'zstd', levels: { min: 1, max: 4 } },
  { value: 'snappy', levels: null },
] as const

export type RequestCompressionAlgorithm =
  (typeof REQUEST_COMPRESSION_ALGORITHMS)[number]['value']

// NOTE: An undefined level means the algorithm default and is always valid.
export function isValidRequestCompressionLevel(
  algorithm: RequestCompressionAlgorithm | '',
  level?: number
): boolean {
  if (level === undefined) return true
  const config = REQUEST_COMPRESSION_ALGORITHMS.find(
    (item) => item.value === algorithm
  )
  if (!config?.levels) return false
  return (
    Number.isInteger(level) &&
    level >= config.levels.min &&
    level <= config.levels.max
  )
}
