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
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { DEFAULT_IMAGE_MODEL_KEYWORDS } from '@/features/playground/lib/model-capabilities'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'

const MIN_SESSION_SIZE_MB = 1
const MAX_SESSION_SIZE_MB = 256

const playgroundSchema = z.object({
  playground_setting: z.object({
    max_sessions_per_user: z.coerce
      .number()
      .int()
      .min(0, 'Must be 0 or greater'),
    max_session_size_mb: z.coerce
      .number()
      .int()
      .min(MIN_SESSION_SIZE_MB, `Must be ${MIN_SESSION_SIZE_MB} or greater`)
      .max(MAX_SESSION_SIZE_MB, `Must be ${MAX_SESSION_SIZE_MB} or less`),
    session_ttl_days: z.coerce.number().int().min(0, 'Must be 0 or greater'),
    image_model_keywords: z.string(),
    data_masking_enabled: z.boolean(),
  }),
})

type PlaygroundFormInput = z.input<typeof playgroundSchema>
type PlaygroundFormValues = z.output<typeof playgroundSchema>

type FlatPlaygroundDefaults = {
  'playground_setting.max_sessions_per_user': number
  'playground_setting.max_session_size_mb': number
  'playground_setting.session_ttl_days': number
  'playground_setting.image_model_keywords': string[] | string
  'playground_setting.data_masking_enabled': boolean
}

type NormalizedPlaygroundValues = {
  'playground_setting.max_sessions_per_user': number
  'playground_setting.max_session_size_mb': number
  'playground_setting.session_ttl_days': number
  'playground_setting.image_model_keywords': string[]
  'playground_setting.data_masking_enabled': boolean
}

type PlaygroundSettingsSectionProps = {
  defaultValues: FlatPlaygroundDefaults
}

const parseKeywordList = (raw: string[] | string): string[] => {
  const parts = Array.isArray(raw) ? raw : raw.split(/[,\n\r，]+/)
  const seen = new Set<string>()
  const result: string[] = []
  for (const part of parts) {
    const item = part.trim().toLowerCase()
    if (!item || seen.has(item)) continue
    seen.add(item)
    result.push(item)
  }
  return result
}

const buildFormDefaults = (
  defaults: FlatPlaygroundDefaults
): PlaygroundFormInput => ({
  playground_setting: {
    max_sessions_per_user:
      defaults['playground_setting.max_sessions_per_user'],
    max_session_size_mb: defaults['playground_setting.max_session_size_mb'],
    session_ttl_days: defaults['playground_setting.session_ttl_days'],
    image_model_keywords: parseKeywordList(
      defaults['playground_setting.image_model_keywords']
    ).join(', '),
    data_masking_enabled: defaults['playground_setting.data_masking_enabled'],
  },
})

const normalizeDefaults = (
  defaults: FlatPlaygroundDefaults
): NormalizedPlaygroundValues => ({
  'playground_setting.max_sessions_per_user':
    defaults['playground_setting.max_sessions_per_user'],
  'playground_setting.max_session_size_mb':
    defaults['playground_setting.max_session_size_mb'],
  'playground_setting.session_ttl_days':
    defaults['playground_setting.session_ttl_days'],
  'playground_setting.image_model_keywords': parseKeywordList(
    defaults['playground_setting.image_model_keywords']
  ),
  'playground_setting.data_masking_enabled':
    defaults['playground_setting.data_masking_enabled'],
})

const normalizeFormValues = (
  values: PlaygroundFormValues
): NormalizedPlaygroundValues => ({
  'playground_setting.max_sessions_per_user':
    values.playground_setting.max_sessions_per_user,
  'playground_setting.max_session_size_mb':
    values.playground_setting.max_session_size_mb,
  'playground_setting.session_ttl_days':
    values.playground_setting.session_ttl_days,
  'playground_setting.image_model_keywords': parseKeywordList(
    values.playground_setting.image_model_keywords
  ),
  'playground_setting.data_masking_enabled':
    values.playground_setting.data_masking_enabled,
})

const areValuesEqual = (
  a: number | boolean | string[],
  b: number | boolean | string[]
): boolean => {
  if (Array.isArray(a) && Array.isArray(b)) {
    return a.length === b.length && a.every((v, i) => v === b[i])
  }
  return a === b
}

export function PlaygroundSettingsSection(
  props: PlaygroundSettingsSectionProps
) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<PlaygroundFormInput, unknown, PlaygroundFormValues>({
    resolver: zodResolver(playgroundSchema),
    defaultValues: buildFormDefaults(props.defaultValues),
  })

  useResetForm(form, buildFormDefaults(props.defaultValues))

  const onSubmit = async (values: PlaygroundFormValues) => {
    const normalized = normalizeFormValues(values)
    const baseline = normalizeDefaults(props.defaultValues)

    const updates = (
      Object.keys(normalized) as Array<keyof NormalizedPlaygroundValues>
    ).filter((key) => !areValuesEqual(normalized[key], baseline[key]))

    if (updates.length === 0) return

    for (const key of updates) {
      const value = normalized[key]
      await updateOption.mutateAsync({
        key,
        value: Array.isArray(value) ? JSON.stringify(value) : value,
      })
    }
  }

  return (
    <SettingsSection title={t('Playground Sessions')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
            saveLabel='Save Playground session settings'
          />

          <Alert>
            <AlertDescription>
              {t(
                'Expired session cleanup runs periodically on the master node, clears stored payloads immediately, and keeps pinned (favorited) sessions exempt from automatic reclamation.'
              )}
            </AlertDescription>
          </Alert>

          <div className='grid gap-6 md:grid-cols-3'>
            <FormField
              control={form.control}
              name='playground_setting.max_sessions_per_user'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Max synced sessions per user')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Maximum number of active Playground conversations synced per user. Set to 0 for unlimited.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='playground_setting.max_session_size_mb'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Max session size (MB)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={MIN_SESSION_SIZE_MB}
                      max={MAX_SESSION_SIZE_MB}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Maximum size of a single synced Playground conversation, including generated images. Larger conversations stay in the browser only and are not synced. Allowed range: {{min}} to {{max}} MB.',
                      { min: MIN_SESSION_SIZE_MB, max: MAX_SESSION_SIZE_MB }
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='playground_setting.session_ttl_days'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Session auto-reclaim TTL (days)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Automatically reclaim unpinned synced sessions inactive for longer than this many days. Pinned (favorited) sessions are never reclaimed. Set to 0 to disable.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <FormField
            control={form.control}
            name='playground_setting.image_model_keywords'
            render={({ field }) => (
              <FormItem>
                <div className='flex items-center justify-between gap-2'>
                  <FormLabel>{t('Image model keywords')}</FormLabel>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={() =>
                      field.onChange(DEFAULT_IMAGE_MODEL_KEYWORDS.join(', '))
                    }
                  >
                    {t('Reset to defaults')}
                  </Button>
                </div>
                <FormControl>
                  <Textarea
                    rows={4}
                    placeholder={t('e.g. dall-e, flux, seedream, prefix:imagen-')}
                    className='font-mono text-xs'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Comma- or newline-separated keywords used to recognize image generation models across metadata and Playground. Use prefix:xxx for prefix matching. Models that expose both chat and image endpoints support switching between both modes.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='playground_setting.data_masking_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable data masking')}</FormLabel>
                  <FormDescription>
                    {t(
                      'When enabled, Playground chat text is masked before being sent upstream, and replies are restored per user. Image generation, image editing, and stored sessions are not covered.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
