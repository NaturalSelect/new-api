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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import type { StructuredOutputConfig, StructuredOutputMode } from '../types'

interface StructuredOutputEditorProps {
  value: StructuredOutputConfig
  onChange: (next: StructuredOutputConfig) => void
}

export function StructuredOutputEditor({
  value,
  onChange,
}: StructuredOutputEditorProps) {
  const { t } = useTranslation()

  const modeItems = useMemo(
    () => [
      { value: 'off', label: t('Off') },
      { value: 'json_object', label: t('JSON Object') },
      { value: 'json_schema', label: t('JSON Schema') },
    ],
    [t]
  )

  const schemaError = useMemo(() => {
    if (value.mode !== 'json_schema') return null
    try {
      const parsed: unknown = JSON.parse(value.schemaJson)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return t('Schema must be a JSON object')
      }
      return null
    } catch (err: unknown) {
      return err instanceof Error ? err.message : t('Invalid JSON')
    }
  }, [value.mode, value.schemaJson, t])

  return (
    <div className='space-y-3'>
      <div className='flex items-center justify-between gap-2'>
        <div>
          <Label className='text-xs font-medium'>
            {t('Structured Output')}
          </Label>
          <p className='text-muted-foreground text-[11px]'>
            {t('Constrain model output to valid JSON or a JSON Schema.')}
          </p>
        </div>
        <Select
          items={modeItems}
          value={value.mode}
          onValueChange={(next) => {
            if (next) {
              onChange({ ...value, mode: next as StructuredOutputMode })
            }
          }}
        >
          <SelectTrigger size='sm' className='w-32 text-xs'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {modeItems.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      {value.mode === 'json_schema' && (
        <div className='border-border/60 bg-muted/20 space-y-2.5 rounded-lg border p-3'>
          <div className='flex items-center gap-2'>
            <div className='flex-1 space-y-1'>
              <Label className='text-[11px]'>{t('Schema Name')}</Label>
              <Input
                value={value.schemaName}
                onChange={(e) =>
                  onChange({ ...value, schemaName: e.target.value })
                }
                placeholder='response'
                className='h-7 text-xs'
              />
            </div>
            <div className='flex items-center gap-1.5 pt-4'>
              <Switch
                size='sm'
                checked={value.strict}
                onCheckedChange={(checked) =>
                  onChange({ ...value, strict: checked })
                }
              />
              <Label className='text-[11px]'>{t('Strict')}</Label>
            </div>
          </div>

          <div className='space-y-1'>
            <Label className='text-[11px]'>{t('JSON Schema')}</Label>
            <Textarea
              value={value.schemaJson}
              onChange={(e) =>
                onChange({ ...value, schemaJson: e.target.value })
              }
              rows={7}
              className='font-mono text-xs'
            />
            {schemaError && (
              <p className='text-destructive text-[11px]'>{schemaError}</p>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
