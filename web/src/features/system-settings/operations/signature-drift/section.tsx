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
import { useMemo } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Form, FormControl, FormField } from '@/components/ui/form'

import { SettingsCard } from '../../components/settings-card'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchField,
} from '../../components/settings-form-layout'
import { SettingsPageFormActions } from '../../components/settings-page-context'
import { useResetForm } from '../../hooks/use-reset-form'
import { useSavePolicy } from '../../request-policies/use-save-policy'
import type { SignatureDriftSettings } from '../../types'
import { SignatureDriftErrorPreview } from './error-preview'
import {
  SignatureDriftLimitField,
  SignatureDriftSelectField,
  SignatureDriftTextField,
} from './fields'
import {
  createSignatureDriftSchema,
  toSignatureDriftFormValues,
  toSignatureDriftOptions,
  type SignatureDriftFormValues,
} from './form'

type SignatureDriftSectionProps = {
  defaultValues: SignatureDriftSettings
}

export function SignatureDriftSection(props: SignatureDriftSectionProps) {
  const { t } = useTranslation()
  const savePolicy = useSavePolicy()
  const initialValues = useMemo(
    () => toSignatureDriftFormValues(props.defaultValues),
    [props.defaultValues]
  )
  const form = useForm<SignatureDriftFormValues>({
    resolver: zodResolver(createSignatureDriftSchema(t)),
    defaultValues: initialValues,
  })
  const isSaving = form.formState.isSubmitting || savePolicy.isPending
  useResetForm(form, isSaving ? undefined : initialValues)
  const enabled = useWatch({ control: form.control, name: 'enabled' })

  const onSubmit = async (values: SignatureDriftFormValues) => {
    const next = toSignatureDriftOptions(values)
    const previous = toSignatureDriftOptions(initialValues)
    const changed = Object.fromEntries(
      Object.entries(next).filter(([key, value]) => previous[key] !== value)
    )
    if (Object.keys(changed).length > 0) {
      await savePolicy.mutateAsync(changed)
    }
  }

  return (
    <Form {...form}>
      <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
        <SettingsPageFormActions
          onSave={form.handleSubmit(onSubmit)}
          isSaving={isSaving}
          saveLabel='Save signature check settings'
        />
        <SettingsCard
          title={t('Signature time check')}
          description={t(
            'Reads the issue time in thinking signatures of upstream responses and compares it with the request time. Content is never held back: a non-stream response past the limit fails with the error below and the ordinary retry rules decide; a stream is cut off with that error and not retried.'
          )}
        >
          <div className='space-y-4'>
            <FormField
              control={form.control}
              name='enabled'
              render={({ field }) => (
                <FormControl>
                  <SettingsSwitchField
                    controlId='signature-drift-enabled'
                    label={t('Enable signature time check')}
                    description={t(
                      'Only Anthropic channels are checked; other channel types (AWS, Vertex and others) are not.'
                    )}
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              )}
            />
            <SettingsFormGrid>
              <SignatureDriftSelectField
                name='mode'
                label='Handling'
                description='Observe only flags and notifies. Intercept stops the response: non-stream fails with a 429 and is retried under the ordinary rules; a stream is cut off and not retried.'
                options={[
                  { value: 'observe', label: 'Observe only' },
                  { value: 'enforce', label: 'Intercept' },
                ]}
              />
              <SignatureDriftSelectField
                name='base_time'
                label='Compare the signature time with'
                description='Request received: when newapi received the client request (the time in its request ID). Retries keep the same request ID, so every retry is compared with this first moment. Attempt start: when this attempt picked its channel; each retry is compared with its own start, so earlier attempts are not counted as drift.'
                options={[
                  {
                    value: 'attempt_start',
                    label: 'Attempt start (each retry its own)',
                  },
                  {
                    value: 'request_id',
                    label: 'Request received (request ID time)',
                  },
                ]}
              />
              <SignatureDriftLimitField
                name='max_early_seconds'
                unlimitedName='early_unlimited'
                label='Allowed early drift (seconds)'
                description='How much earlier than the base time a signature may be issued.'
              />
              <SignatureDriftLimitField
                name='max_late_seconds'
                unlimitedName='late_unlimited'
                label='Allowed late drift (seconds)'
                description='How much later than the check time a signature may be issued.'
              />
              <SignatureDriftSelectField
                name='decode_failure_action'
                label='When no time can be read'
                options={[
                  { value: 'pass', label: 'Pass and count' },
                  { value: 'flag', label: 'Flag' },
                  { value: 'block', label: 'Treat as drift' },
                ]}
              />
              <SignatureDriftTextField
                name='channel_ids'
                label='Channel IDs'
                description='Comma-separated. Leave empty for all channels.'
                placeholder='e.g. 140,141'
              />
              <SignatureDriftTextField
                name='models'
                label='Models'
                description='Comma-separated exact model names. Leave empty for all models.'
              />
            </SettingsFormGrid>
          </div>
        </SettingsCard>

        <SignatureDriftErrorPreview disabled={!enabled} />
      </SettingsForm>
    </Form>
  )
}
