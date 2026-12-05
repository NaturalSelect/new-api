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
import { Plus, Trash2 } from 'lucide-react'
import { nanoid } from 'nanoid'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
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
import { DEFAULT_FUNCTION_PARAMETERS_TEMPLATE } from '../constants'
import type { FunctionDeclaration, ToolChoiceMode } from '../types'

interface FunctionDeclarationsEditorProps {
  functions: FunctionDeclaration[]
  toolChoice: ToolChoiceMode
  onChangeFunctions: (next: FunctionDeclaration[]) => void
  onChangeToolChoice: (next: ToolChoiceMode) => void
}

function validateJsonObject(raw: string): string | null {
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return 'Must be a JSON object'
    }
    return null
  } catch (err: unknown) {
    return err instanceof Error ? err.message : 'Invalid JSON'
  }
}

export function FunctionDeclarationsEditor({
  functions,
  toolChoice,
  onChangeFunctions,
  onChangeToolChoice,
}: FunctionDeclarationsEditorProps) {
  const { t } = useTranslation()

  const choiceItems = useMemo(
    () => [
      { value: 'auto', label: t('Auto') },
      { value: 'required', label: t('Required') },
      { value: 'none', label: t('None') },
    ],
    [t]
  )

  const handleAdd = () => {
    onChangeFunctions([
      ...functions,
      {
        id: nanoid(),
        name: `get_weather_${functions.length + 1}`,
        description: 'Get current weather for a given location',
        parametersJson: DEFAULT_FUNCTION_PARAMETERS_TEMPLATE,
        enabled: true,
      },
    ])
  }

  const updateFn = (
    id: string,
    patch: Partial<Omit<FunctionDeclaration, 'id'>>
  ) => {
    onChangeFunctions(
      functions.map((fn) => (fn.id === id ? { ...fn, ...patch } : fn))
    )
  }

  const removeFn = (id: string) => {
    onChangeFunctions(functions.filter((fn) => fn.id !== id))
  }

  return (
    <div className='space-y-3'>
      <div className='flex items-center justify-between gap-2'>
        <div>
          <Label className='text-xs font-medium'>
            {t('Function Calling')}
          </Label>
          <p className='text-muted-foreground text-[11px]'>
            {t('Declare custom tools for interactive function call testing.')}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={handleAdd}
          className='h-7 gap-1 px-2 text-xs'
        >
          <Plus className='size-3.5' />
          <span>{t('Add Function')}</span>
        </Button>
      </div>

      {functions.length > 0 && (
        <div className='flex items-center justify-between gap-2'>
          <Label className='text-muted-foreground text-[11px]'>
            {t('Tool Choice')}
          </Label>
          <Select
            items={choiceItems}
            value={toolChoice}
            onValueChange={(v) => {
              if (v) onChangeToolChoice(v as ToolChoiceMode)
            }}
          >
            <SelectTrigger size='sm' className='w-28 text-xs'>
              <SelectValue />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {choiceItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
      )}

      <div className='space-y-2.5'>
        {functions.map((fn) => {
          const jsonErr = validateJsonObject(fn.parametersJson)
          return (
            <div
              key={fn.id}
              className='border-border/60 bg-muted/20 space-y-2 rounded-lg border p-3'
            >
              <div className='flex items-center justify-between gap-2'>
                <div className='flex flex-1 items-center gap-2'>
                  <Switch
                    size='sm'
                    checked={fn.enabled}
                    onCheckedChange={(checked) =>
                      updateFn(fn.id, { enabled: checked })
                    }
                  />
                  <Input
                    value={fn.name}
                    onChange={(e) => updateFn(fn.id, { name: e.target.value })}
                    placeholder={t('Function name')}
                    className='h-7 font-mono text-xs'
                  />
                </div>
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-xs'
                  onClick={() => removeFn(fn.id)}
                  aria-label={t('Delete')}
                  className='text-muted-foreground hover:text-destructive size-7'
                >
                  <Trash2 className='size-3.5' />
                </Button>
              </div>

              <Input
                value={fn.description}
                onChange={(e) =>
                  updateFn(fn.id, { description: e.target.value })
                }
                placeholder={t('Description')}
                className='h-7 text-xs'
              />

              <div className='space-y-1'>
                <Label className='text-muted-foreground text-[11px]'>
                  {t('Parameters JSON Schema')}
                </Label>
                <Textarea
                  value={fn.parametersJson}
                  onChange={(e) =>
                    updateFn(fn.id, { parametersJson: e.target.value })
                  }
                  rows={5}
                  className='font-mono text-xs'
                />
                {jsonErr && (
                  <p className='text-destructive text-[11px]'>{jsonErr}</p>
                )}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
