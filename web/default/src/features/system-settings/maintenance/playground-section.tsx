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
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'

const playgroundSchema = z.object({
  playground_setting: z.object({
    max_sessions_per_user: z.coerce
      .number()
      .int()
      .min(0, 'Must be 0 or greater'),
    session_ttl_days: z.coerce.number().int().min(0, 'Must be 0 or greater'),
  }),
})

type PlaygroundFormInput = z.input<typeof playgroundSchema>
type PlaygroundFormValues = z.output<typeof playgroundSchema>

type FlatPlaygroundDefaults = {
  'playground_setting.max_sessions_per_user': number
  'playground_setting.session_ttl_days': number
}

type PlaygroundSettingsSectionProps = {
  defaultValues: FlatPlaygroundDefaults
}

const buildFormDefaults = (
  defaults: FlatPlaygroundDefaults
): PlaygroundFormInput => ({
  playground_setting: {
    max_sessions_per_user:
      defaults['playground_setting.max_sessions_per_user'],
    session_ttl_days: defaults['playground_setting.session_ttl_days'],
  },
})

const normalizeFormValues = (
  values: PlaygroundFormValues
): FlatPlaygroundDefaults => ({
  'playground_setting.max_sessions_per_user':
    values.playground_setting.max_sessions_per_user,
  'playground_setting.session_ttl_days':
    values.playground_setting.session_ttl_days,
})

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
    const baseline = props.defaultValues

    const updates = (
      Object.keys(normalized) as Array<keyof FlatPlaygroundDefaults>
    ).filter((key) => normalized[key] !== baseline[key])

    if (updates.length === 0) return

    for (const key of updates) {
      await updateOption.mutateAsync({ key, value: normalized[key] })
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

          <div className='grid gap-6 md:grid-cols-2'>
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
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
