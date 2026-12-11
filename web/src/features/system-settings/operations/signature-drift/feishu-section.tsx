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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { PasswordInput } from '@/components/password-input'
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
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsCard } from '../../components/settings-card'
import {
  SettingsForm,
  SettingsSwitchField,
} from '../../components/settings-form-layout'
import { useResetForm } from '../../hooks/use-reset-form'
import { useUpdateOption } from '../../hooks/use-update-option'
import type { FeishuNotifySettings } from '../../types'
import { safeNumberFieldProps } from '../../utils/numeric-field'
import { testFeishuNotify } from './api'

const PREFIX = 'feishu_notify_setting.'

const createFeishuSchema = (t: (key: string) => string) =>
  z.object({
    enabled: z.boolean(),
    webhook: z
      .string()
      .trim()
      .refine(
        (value) =>
          value === '' ||
          /^https:\/\/open\.(feishu\.cn|larksuite\.com)\//.test(value),
        t('Use a Feishu or Lark custom bot webhook URL')
      ),
    signSecret: z.string().trim().max(256),
    notify_intercept: z.boolean(),
    rate_limit_per_minute: z.number().int().min(1).max(600),
  })

type FeishuFormValues = z.infer<ReturnType<typeof createFeishuSchema>>

type SwitchKey = 'enabled' | 'notify_intercept'

const SWITCHES: { key: SwitchKey; label: string; description: string }[] = [
  {
    key: 'enabled',
    label: 'Enable Feishu notifications',
    description: 'Sends administrator alerts to a Feishu custom bot.',
  },
  {
    key: 'notify_intercept',
    label: 'Notify each problem found',
    description:
      'One message per response whose signature drifted beyond the limits or was judged forged. A withheld response and one only flagged both count, and each problem is reported once.',
  },
]

type FeishuNotifySectionProps = {
  defaultValues: FeishuNotifySettings
}

export function FeishuNotifySection(props: FeishuNotifySectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const initialValues = useMemo<FeishuFormValues>(
    () => ({
      enabled: props.defaultValues[`${PREFIX}enabled`],
      webhook: '',
      signSecret: '',
      notify_intercept: props.defaultValues[`${PREFIX}notify_intercept`],
      rate_limit_per_minute:
        props.defaultValues[`${PREFIX}rate_limit_per_minute`] || 20,
    }),
    [props.defaultValues]
  )
  const form = useForm<FeishuFormValues>({
    resolver: zodResolver(createFeishuSchema(t)),
    defaultValues: initialValues,
  })
  useResetForm(form, updateOption.isPending ? undefined : initialValues)
  const sendTimeTest = useMutation({
    mutationFn: () => testFeishuNotify('time'),
    onSuccess: () => toast.success(t('Test message sent')),
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })
  const sendOfficialTest = useMutation({
    mutationFn: () => testFeishuNotify('official'),
    onSuccess: () => toast.success(t('Test message sent')),
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })

  const onSubmit = async (values: FeishuFormValues) => {
    const updates: { key: string; value: string | boolean | number }[] = []
    for (const item of SWITCHES) {
      if (values[item.key] !== initialValues[item.key]) {
        updates.push({ key: PREFIX + item.key, value: values[item.key] })
      }
    }
    if (values.rate_limit_per_minute !== initialValues.rate_limit_per_minute) {
      updates.push({
        key: `${PREFIX}rate_limit_per_minute`,
        value: values.rate_limit_per_minute,
      })
    }
    // Secrets are never returned by the server; an empty field keeps them.
    if (values.webhook) {
      updates.push({ key: `${PREFIX}webhook_secret`, value: values.webhook })
    }
    if (values.signSecret) {
      updates.push({ key: `${PREFIX}sign_secret`, value: values.signSecret })
    }
    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
  }

  const configuredHint = (configured: boolean) =>
    configured
      ? t('Configured. Leave blank to keep the saved value.')
      : t('Not configured.')

  return (
    <SettingsCard
      title={t('Feishu notifications')}
      description={t(
        'Alerts use the server time zone. Secrets are stored on the server and never shown again.'
      )}
    >
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)} autoComplete='off'>
          {SWITCHES.map((item) => (
            <FormField
              key={item.key}
              control={form.control}
              name={item.key}
              render={({ field }) => (
                <SettingsSwitchField
                  controlId={`feishu-${item.key}`}
                  label={t(item.label)}
                  description={t(item.description)}
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              )}
            />
          ))}
          <FormField
            control={form.control}
            name='webhook'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Webhook URL')}</FormLabel>
                <FormControl>
                  <PasswordInput
                    placeholder='https://open.feishu.cn/open-apis/bot/v2/hook/…'
                    autoComplete='new-password'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {configuredHint(props.defaultValues.FeishuWebhookConfigured)}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='signSecret'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Signing secret')}</FormLabel>
                <FormControl>
                  <PasswordInput autoComplete='new-password' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'Optional. Use when the bot has signature verification on.'
                  )}{' '}
                  {configuredHint(
                    props.defaultValues.FeishuSignSecretConfigured
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='rate_limit_per_minute'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Messages per minute')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={600}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormDescription>
                  {t('Alerts above this rate are merged into one summary.')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <div className='flex flex-wrap gap-2'>
            <Button type='submit' disabled={updateOption.isPending}>
              {t('Save Feishu settings')}
            </Button>
            <Button
              type='button'
              variant='outline'
              disabled={sendTimeTest.isPending || sendOfficialTest.isPending}
              onClick={() => sendTimeTest.mutate()}
            >
              {t('Send test message (time check)')}
            </Button>
            <Button
              type='button'
              variant='outline'
              disabled={sendTimeTest.isPending || sendOfficialTest.isPending}
              onClick={() => sendOfficialTest.mutate()}
            >
              {t('Send test message (authenticity check)')}
            </Button>
          </div>
        </SettingsForm>
      </Form>
    </SettingsCard>
  )
}
