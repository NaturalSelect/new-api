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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import {
  type ServiceTierInput,
  validateServiceTierInput,
} from './service-tier-ratio'

const example =
  '{"gpt-5*":{"flex":0.5,"priority":{"input":2,"output":1.5,"cache_read":1,"cache_write":2}}}'

type EditorProps = {
  visual: boolean
  value: ServiceTierInput
  onChange: (value: ServiceTierInput) => void
  inputRef: (element: HTMLInputElement | HTMLTextAreaElement | null) => void
}

export function ServiceTierRatioEditor({ inputRef, ...props }: EditorProps) {
  const { t } = useTranslation()
  const id = useId()
  const result = validateServiceTierInput(props.value)
  const error = 'error' in result ? result : undefined
  const valid = 'rows' in result ? result : undefined
  const rows = Array.isArray(props.value) ? props.value : valid?.rows
  const json = typeof props.value === 'string' ? props.value : valid?.json
  const fields = [
    { key: 'model', label: t('Model pattern'), placeholder: 'gpt-5*' },
    { key: 'tier', label: t('Service tier'), placeholder: 'flex' },
    { key: 'ratio', label: t('Input'), placeholder: '0.5' },
    { key: 'output', label: t('Output') },
    { key: 'cache_read', label: t('Cache Read') },
    { key: 'cache_write', label: t('Cache Write') },
  ] as const

  return (
    <FieldSet aria-describedby={`${id}-help`}>
      <FieldLegend>{t('Service tier ratios')}</FieldLegend>
      <FieldDescription id={`${id}-help`}>
        {t(
          'Model matching order: exact name, longest prefix ending in *, then *. Service tiers must match exactly.'
        )}{' '}
        {t(
          'Manual rules take precedence over synced ratios, then built-in prices.'
        )}{' '}
        {t(
          'A number applies to all components. For separate multipliers, input is required and blank fields use its value.'
        )}{' '}
        {t(
          'These multipliers apply to token prices and Doubao video tasks, including fixed-price videos. They do not affect fixed text or audio charges, tool fees, or Claude speed.'
        )}{' '}
        {t(
          'Dynamic pricing applies them only to linear token charges. No automatic adjustment is made if the expression reads param("service_tier") or the token charges cannot be separated.'
        )}
        <br />
        {t('Example')}: <code className='break-all'>{example}</code>
      </FieldDescription>
      {props.visual && rows ? (
        <FieldGroup>
          {rows.map((row, index) => (
            <FieldGroup
              key={index}
              className='grid grid-cols-2 items-end gap-3 md:grid-cols-3 xl:grid-cols-[2fr_1fr_1fr_1fr_1fr_1fr_auto]'
            >
              {fields.map((field) => {
                const { key, label } = field
                const numeric = key !== 'model' && key !== 'tier'
                const inputId = `${id}-${index}-${key}`
                const invalid = error?.index === index && error.field === key
                return (
                  <Field key={key} data-invalid={invalid}>
                    <FieldLabel htmlFor={inputId}>{label}</FieldLabel>
                    <Input
                      id={inputId}
                      ref={invalid ? inputRef : undefined}
                      type={numeric ? 'number' : 'text'}
                      step={numeric ? 'any' : undefined}
                      placeholder={
                        'placeholder' in field ? field.placeholder : row.ratio
                      }
                      value={row[key] ?? ''}
                      aria-invalid={invalid}
                      aria-describedby={invalid ? `${id}-error` : undefined}
                      onChange={(event) => {
                        const next = [...rows]
                        next[index] = { ...row, [key]: event.target.value }
                        props.onChange(next)
                      }}
                    />
                  </Field>
                )
              })}
              <Button
                type='button'
                variant='ghost'
                onClick={() =>
                  props.onChange(rows.filter((_, i) => i !== index))
                }
              >
                {t('Remove')}
              </Button>
            </FieldGroup>
          ))}
          <Button
            type='button'
            size='sm'
            variant='outline'
            className='self-start'
            onClick={() =>
              props.onChange([...rows, { model: '', tier: '', ratio: '1' }])
            }
          >
            {t('Add Rule')}
          </Button>
        </FieldGroup>
      ) : (
        <Field data-invalid={!!error}>
          <Textarea
            ref={inputRef}
            rows={8}
            aria-label={t('Service tier ratios')}
            aria-invalid={!!error}
            aria-describedby={error ? `${id}-error` : `${id}-help`}
            placeholder={example}
            value={json}
            onChange={(event) => props.onChange(event.target.value)}
          />
        </Field>
      )}
      {error && <FieldError id={`${id}-error`}>{t(error.error)}</FieldError>}
    </FieldSet>
  )
}
