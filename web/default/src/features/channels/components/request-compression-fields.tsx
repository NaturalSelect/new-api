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
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  REQUEST_COMPRESSION_ALGORITHMS,
  type RequestCompressionAlgorithm,
} from '../lib/request-compression'

// NOTE: An empty string is not a usable item value.
const OFF_VALUE = '__off__'

type RequestCompressionFieldsProps = {
  algorithm: RequestCompressionAlgorithm | ''
  level: number | undefined
  onAlgorithmChange: (algorithm: RequestCompressionAlgorithm | '') => void
  onLevelChange: (level: number | undefined) => void
  disabled?: boolean
}

function isAlgorithm(value: string): value is RequestCompressionAlgorithm {
  return REQUEST_COMPRESSION_ALGORITHMS.some((item) => item.value === value)
}

export function RequestCompressionFields(props: RequestCompressionFieldsProps) {
  const { t } = useTranslation()

  const range =
    REQUEST_COMPRESSION_ALGORITHMS.find(
      (item) => item.value === props.algorithm
    )?.levels ?? null

  const items = [
    { value: OFF_VALUE, label: t('Off') },
    ...REQUEST_COMPRESSION_ALGORITHMS.map((item) => ({
      value: item.value,
      label: item.value,
    })),
  ]

  const handleAlgorithmChange = (value: string | null) => {
    if (value === null) return
    const next = isAlgorithm(value) ? value : ''
    if (next === props.algorithm) return
    props.onAlgorithmChange(next)
    // NOTE: A level only makes sense for the algorithm it was entered for.
    if (props.level !== undefined) props.onLevelChange(undefined)
  }

  const handleLevelChange = (raw: string) => {
    props.onLevelChange(raw.trim() === '' ? undefined : Number(raw))
  }

  return (
    <div className='space-y-2'>
      <div className='flex flex-wrap items-center gap-2'>
        <Select
          items={items}
          value={props.algorithm || OFF_VALUE}
          onValueChange={handleAlgorithmChange}
          disabled={props.disabled}
        >
          <SelectTrigger className='w-40' aria-label={t('Request compression')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {items.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        {range && (
          <Input
            type='number'
            inputMode='numeric'
            step={1}
            min={range.min}
            max={range.max}
            className='w-36'
            placeholder={t('Default level')}
            aria-label={t('Compression level')}
            value={props.level ?? ''}
            onChange={(e) => handleLevelChange(e.target.value)}
            disabled={props.disabled}
          />
        )}
      </div>
      {range && (
        <p className='text-muted-foreground text-xs'>
          {t('Level {{min}}–{{max}}, leave empty for the algorithm default', {
            min: range.min,
            max: range.max,
          })}
        </p>
      )}
    </div>
  )
}
