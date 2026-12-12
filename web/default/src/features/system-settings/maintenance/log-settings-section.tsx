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
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type BaseSyntheticEvent,
} from 'react'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatTimestampToDate } from '@/lib/format'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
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
import { DateTimePicker } from '@/components/datetime-picker'
import { deleteOldPoeLogs } from '@/features/poe-logs/api'
import { deleteOldWarningLogs } from '@/features/warning-logs/api'
import { deleteLogsBefore } from '../api'
import {
  SettingsControlGroup,
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import type { OperationsSettings } from '../types'
import { safeNumberFieldProps } from '../utils/numeric-field'

const retentionDaysSchema = z.number().int().min(0)

// NOTE: react-hook-form reads dotted names as nested paths, so the form is nested and flattened back to dotted keys on save.
const logSettingsSchema = z.object({
  LogConsumeEnabled: z.boolean(),
  log_retention_setting: z.object({
    consume_days: retentionDaysSchema,
    warning_days: retentionDaysSchema,
    poe_days: retentionDaysSchema,
  }),
})

type LogSettingsFormValues = z.infer<typeof logSettingsSchema>

type LogSettingsDefaults = Pick<
  OperationsSettings,
  | 'LogConsumeEnabled'
  | 'log_retention_setting.consume_days'
  | 'log_retention_setting.warning_days'
  | 'log_retention_setting.poe_days'
>

type LogSettingsSectionProps = {
  defaultValues: LogSettingsDefaults
}

type PendingSave = {
  next: LogSettingsDefaults
  affected: { label: string; days: number }[]
}

const toFormValues = (values: LogSettingsDefaults): LogSettingsFormValues => ({
  LogConsumeEnabled: values.LogConsumeEnabled,
  log_retention_setting: {
    consume_days: values['log_retention_setting.consume_days'],
    warning_days: values['log_retention_setting.warning_days'],
    poe_days: values['log_retention_setting.poe_days'],
  },
})

const toDefaults = (values: LogSettingsFormValues): LogSettingsDefaults => ({
  LogConsumeEnabled: values.LogConsumeEnabled,
  'log_retention_setting.consume_days':
    values.log_retention_setting.consume_days,
  'log_retention_setting.warning_days':
    values.log_retention_setting.warning_days,
  'log_retention_setting.poe_days': values.log_retention_setting.poe_days,
})

const needsRetentionConfirm = (previous: number, next: number) =>
  next > 0 && (previous === 0 || next < previous)

const HOURS_IN_DAY = 24

const getDateHoursAgo = (hours: number) => {
  const date = new Date()
  date.setHours(date.getHours() - hours)
  return date
}

const getDateDaysAgo = (days: number) => getDateHoursAgo(days * HOURS_IN_DAY)

const quickSelectOptions = [
  {
    label: '24 hours ago',
    getValue: () => getDateHoursAgo(24),
  },
  {
    label: '7 days ago',
    getValue: () => getDateDaysAgo(7),
  },
  {
    label: '30 days ago',
    getValue: () => getDateDaysAgo(30),
  },
]

export function LogSettingsSection(props: LogSettingsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const form = useForm<LogSettingsFormValues>({
    resolver: zodResolver(logSettingsSchema),
    defaultValues: toFormValues(props.defaultValues),
  })
  const baselineRef = useRef(props.defaultValues)
  const [pendingSave, setPendingSave] = useState<PendingSave | null>(null)

  const retentionFields = useMemo(
    () =>
      [
        {
          key: 'log_retention_setting.consume_days',
          label: t('Consumption logs'),
          description: t(
            'Suggested: 30 days. Only consumption logs are removed; statistics and details from the last 365 days that still await statistics backfill are kept.'
          ),
        },
        {
          key: 'log_retention_setting.warning_days',
          label: t('Warning logs'),
          description: t('Suggested: 7 days.'),
        },
        {
          key: 'log_retention_setting.poe_days',
          label: t('Poe logs'),
          description: t(
            'Suggested: 30 days. The newest entry of each channel is kept so syncing can continue.'
          ),
        },
      ] as const,
    [t]
  )

  const [purgeDate, setPurgeDate] = useState<Date | undefined>(() =>
    getDateDaysAgo(30)
  )
  const [isCleaning, setIsCleaning] = useState(false)
  const [showConfirmDialog, setShowConfirmDialog] = useState(false)

  const [warningPurgeDate, setWarningPurgeDate] = useState<Date | undefined>(
    () => getDateDaysAgo(30)
  )
  const [isCleaningWarningLogs, setIsCleaningWarningLogs] = useState(false)
  const [showWarningConfirmDialog, setShowWarningConfirmDialog] =
    useState(false)

  const [poePurgeDate, setPoePurgeDate] = useState<Date | undefined>(() =>
    getDateDaysAgo(30)
  )
  const [isCleaningPoeLogs, setIsCleaningPoeLogs] = useState(false)
  const [showPoeConfirmDialog, setShowPoeConfirmDialog] = useState(false)

  useEffect(() => {
    if (
      JSON.stringify(props.defaultValues) ===
      JSON.stringify(baselineRef.current)
    ) {
      return
    }
    baselineRef.current = props.defaultValues
    setPendingSave(null)
    // NOTE: Each successful PUT refreshes options before the other fields finish saving.
    form.reset(toFormValues(props.defaultValues), { keepDirtyValues: true })
  }, [props.defaultValues, form])

  const purgeTimestamp = useMemo(() => {
    if (!purgeDate) return null
    return Math.floor(purgeDate.getTime() / 1000)
  }, [purgeDate])

  const formattedPurgeDate = useMemo(() => {
    if (!purgeDate) return ''
    return formatTimestampToDate(purgeDate.getTime(), 'milliseconds')
  }, [purgeDate])

  const warningPurgeTimestamp = useMemo(() => {
    if (!warningPurgeDate) return null
    return Math.floor(warningPurgeDate.getTime() / 1000)
  }, [warningPurgeDate])

  const formattedWarningPurgeDate = useMemo(() => {
    if (!warningPurgeDate) return ''
    return formatTimestampToDate(warningPurgeDate.getTime(), 'milliseconds')
  }, [warningPurgeDate])

  const poePurgeTimestamp = useMemo(() => {
    if (!poePurgeDate) return null
    return Math.floor(poePurgeDate.getTime() / 1000)
  }, [poePurgeDate])

  const formattedPoePurgeDate = useMemo(() => {
    if (!poePurgeDate) return ''
    return formatTimestampToDate(poePurgeDate.getTime(), 'milliseconds')
  }, [poePurgeDate])

  const saveChanges = async (next: LogSettingsDefaults) => {
    const baseline = baselineRef.current
    const changedKeys = (
      Object.keys(next) as Array<keyof LogSettingsDefaults>
    ).filter((key) => next[key] !== baseline[key])
    if (changedKeys.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const key of changedKeys) {
      try {
        const res = await updateOption.mutateAsync({ key, value: next[key] })
        if (!res.success) return
      } catch {
        return
      }
      baselineRef.current = { ...baselineRef.current, [key]: next[key] }
    }

    form.reset(toFormValues(next))
  }

  const onSubmit = async (values: LogSettingsFormValues) => {
    const next = toDefaults(values)
    const baseline = baselineRef.current
    const affected = retentionFields
      .filter((item) =>
        needsRetentionConfirm(baseline[item.key], next[item.key])
      )
      .map((item) => ({ label: item.label, days: next[item.key] }))
    if (affected.length > 0) {
      setPendingSave({ next, affected })
      return
    }

    await saveChanges(next)
  }

  const confirmRetentionSave = async () => {
    if (!pendingSave) return
    const { next } = pendingSave
    setPendingSave(null)
    await saveChanges(next)
  }

  const submit = (event?: BaseSyntheticEvent) =>
    form.handleSubmit(onSubmit)(event)

  const handleRequestCleanLogs = () => {
    if (!purgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setShowConfirmDialog(true)
  }

  const handleCleanLogs = async () => {
    if (!purgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setIsCleaning(true)
    try {
      const res = await deleteLogsBefore(purgeTimestamp)
      if (!res.success) {
        throw new Error(res.message || t('Failed to clean logs'))
      }
      const count = res.data ?? 0
      toast.success(
        count > 0
          ? t('{{count}} log entries removed.', { count })
          : t('No log entries matched the selected time.')
      )
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Failed to clean logs')
      toast.error(message)
    } finally {
      setIsCleaning(false)
    }
  }

  const handleRequestCleanWarningLogs = () => {
    if (!warningPurgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setShowWarningConfirmDialog(true)
  }

  const handleCleanWarningLogs = async () => {
    if (!warningPurgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setIsCleaningWarningLogs(true)
    try {
      const res = await deleteOldWarningLogs(warningPurgeTimestamp)
      if (!res.success) {
        throw new Error(res.message || t('Failed to clean logs'))
      }
      const count = res.data ?? 0
      toast.success(
        count > 0
          ? t('{{count}} log entries removed.', { count })
          : t('No log entries matched the selected time.')
      )
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Failed to clean logs')
      toast.error(message)
    } finally {
      setIsCleaningWarningLogs(false)
    }
  }

  const handleRequestCleanPoeLogs = () => {
    if (!poePurgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setShowPoeConfirmDialog(true)
  }

  const handleCleanPoeLogs = async () => {
    if (!poePurgeTimestamp) {
      toast.error(t('Select a timestamp before clearing logs.'))
      return
    }

    setIsCleaningPoeLogs(true)
    try {
      const res = await deleteOldPoeLogs(poePurgeTimestamp)
      if (!res.success) {
        throw new Error(res.message || t('Failed to clean logs'))
      }
      const count = res.data ?? 0
      toast.success(
        count > 0
          ? t('{{count}} log entries removed.', { count })
          : t('No log entries matched the selected time.')
      )
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Failed to clean logs')
      toast.error(message)
    } finally {
      setIsCleaningPoeLogs(false)
    }
  }

  return (
    <SettingsSection title={t('Log Maintenance')}>
      <Form {...form}>
        <SettingsForm onSubmit={submit}>
          <SettingsPageFormActions
            onSave={submit}
            isSaving={updateOption.isPending}
            saveLabel='Save log settings'
          />
          <FormField
            control={form.control}
            name='LogConsumeEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Record quota usage')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Track per-request consumption to power usage analytics. Keeping this on increases database writes.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
                <FormMessage />
              </SettingsSwitchItem>
            )}
          />

          <SettingsControlGroup>
            <div>
              <h4 className='text-sm font-medium'>
                {t('Automatic log retention (days)')}
              </h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  '0 disables automatic cleanup. It runs only on the master node, after startup and every 24 hours; saving does not delete logs. Manual cleanup below still removes all log types.'
                )}
              </p>
            </div>
            <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
              {retentionFields.map((item) => (
                <FormField
                  key={item.key}
                  control={form.control}
                  name={item.key}
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{item.label}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          step={1}
                          {...safeNumberFieldProps(field)}
                        />
                      </FormControl>
                      <FormDescription>{item.description}</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              ))}
            </div>
          </SettingsControlGroup>

          <SettingsControlGroup className='space-y-3'>
            <div>
              <h4 className='text-sm font-medium'>{t('Clean history logs')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Remove all log entries created before the selected timestamp.'
                )}
              </p>
            </div>
            <DateTimePicker value={purgeDate} onChange={setPurgeDate} />
            <div className='flex flex-wrap gap-3'>
              {quickSelectOptions.map((option) => (
                <Button
                  key={option.label}
                  type='button'
                  variant='outline'
                  onClick={() => setPurgeDate(option.getValue())}
                >
                  {t(option.label)}
                </Button>
              ))}
              <Button
                type='button'
                variant='destructive'
                onClick={handleRequestCleanLogs}
                disabled={isCleaning}
              >
                {isCleaning ? t('Cleaning...') : t('Clean logs')}
              </Button>
            </div>
          </SettingsControlGroup>

          <SettingsControlGroup className='space-y-3'>
            <div>
              <h4 className='text-sm font-medium'>{t('Clean warning logs')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Remove all warning log entries created before the selected timestamp.'
                )}
              </p>
            </div>
            <DateTimePicker
              value={warningPurgeDate}
              onChange={setWarningPurgeDate}
            />
            <div className='flex flex-wrap gap-3'>
              {quickSelectOptions.map((option) => (
                <Button
                  key={option.label}
                  type='button'
                  variant='outline'
                  onClick={() => setWarningPurgeDate(option.getValue())}
                >
                  {t(option.label)}
                </Button>
              ))}
              <Button
                type='button'
                variant='destructive'
                onClick={handleRequestCleanWarningLogs}
                disabled={isCleaningWarningLogs}
              >
                {isCleaningWarningLogs ? t('Cleaning...') : t('Clean logs')}
              </Button>
            </div>
          </SettingsControlGroup>

          <SettingsControlGroup className='space-y-3'>
            <div>
              <h4 className='text-sm font-medium'>{t('Clean Poe logs')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Remove synced Poe log entries created before the selected timestamp. The newest entry of each channel is kept so syncing can continue.'
                )}
              </p>
            </div>
            <DateTimePicker value={poePurgeDate} onChange={setPoePurgeDate} />
            <div className='flex flex-wrap gap-3'>
              {quickSelectOptions.map((option) => (
                <Button
                  key={option.label}
                  type='button'
                  variant='outline'
                  onClick={() => setPoePurgeDate(option.getValue())}
                >
                  {t(option.label)}
                </Button>
              ))}
              <Button
                type='button'
                variant='destructive'
                onClick={handleRequestCleanPoeLogs}
                disabled={isCleaningPoeLogs}
              >
                {isCleaningPoeLogs ? t('Cleaning...') : t('Clean logs')}
              </Button>
            </div>
          </SettingsControlGroup>
        </SettingsForm>
      </Form>
      <AlertDialog
        open={pendingSave !== null}
        onOpenChange={(open) => {
          if (!open) setPendingSave(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('Confirm automatic log cleanup?')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                'Saving enables automatic deletion on the master node. After startup and every 24 hours, logs older than these periods are permanently deleted.'
              )}{' '}
              {t('This action cannot be undone.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <ul className='list-disc pl-5 text-sm'>
            {pendingSave?.affected.map((item) => (
              <li key={item.label}>
                {t('{{category}}: older than {{days}} days', {
                  category: item.label,
                  days: item.days,
                })}
              </li>
            ))}
          </ul>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('Cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant='destructive'
              onClick={confirmRetentionSave}
            >
              {t('Confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={showConfirmDialog} onOpenChange={setShowConfirmDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Confirm log cleanup')}</AlertDialogTitle>
            <AlertDialogDescription>
              {formattedPurgeDate
                ? t(
                    'This will permanently remove all log entries created before {{date}}.',
                    { date: formattedPurgeDate }
                  )
                : t(
                    'This will permanently remove log entries before the selected timestamp.'
                  )}{' '}
              {t('This action cannot be undone.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isCleaning}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction onClick={handleCleanLogs} disabled={isCleaning}>
              {isCleaning ? t('Cleaning...') : t('Delete logs')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={showWarningConfirmDialog}
        onOpenChange={setShowWarningConfirmDialog}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Confirm log cleanup')}</AlertDialogTitle>
            <AlertDialogDescription>
              {formattedWarningPurgeDate
                ? t(
                    'This will permanently remove all warning log entries created before {{date}}.',
                    { date: formattedWarningPurgeDate }
                  )
                : t(
                    'This will permanently remove warning log entries before the selected timestamp.'
                  )}{' '}
              {t('This action cannot be undone.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isCleaningWarningLogs}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={handleCleanWarningLogs}
              disabled={isCleaningWarningLogs}
            >
              {isCleaningWarningLogs ? t('Cleaning...') : t('Delete logs')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={showPoeConfirmDialog}
        onOpenChange={setShowPoeConfirmDialog}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Confirm log cleanup')}</AlertDialogTitle>
            <AlertDialogDescription>
              {formattedPoePurgeDate
                ? t(
                    'This will permanently remove all Poe log entries created before {{date}}, except the newest entry of each channel.',
                    { date: formattedPoePurgeDate }
                  )
                : t(
                    'This will permanently remove Poe log entries before the selected timestamp, except the newest entry of each channel.'
                  )}{' '}
              {t('This action cannot be undone.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isCleaningPoeLogs}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={handleCleanPoeLogs}
              disabled={isCleaningPoeLogs}
            >
              {isCleaningPoeLogs ? t('Cleaning...') : t('Delete logs')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsSection>
  )
}
