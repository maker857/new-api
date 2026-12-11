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
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsCard } from '../../components/settings-card'
import { SettingsFormGrid } from '../../components/settings-form-layout'
import { useSavePolicy } from '../../request-policies/use-save-policy'
import { safeNumberFieldProps } from '../../utils/numeric-field'
import { testOfficialKeys, type OfficialKeyTestResult } from './api'
import type { SignatureDriftFormValues } from './form'

const KEY_OPTION = 'signature_drift_setting.official_api_key'

function last4(key: string): string {
  return key.length > 4 ? key.slice(-4) : key
}

function splitKeys(raw: string | undefined): string[] {
  return (raw ?? '')
    .split('\n')
    .map((key) => key.trim())
    .filter(Boolean)
}

type OfficialVerifyCardProps = {
  keyCount: number
  keyLast4: string[]
}

export function OfficialVerifyCard(props: OfficialVerifyCardProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const savePolicy = useSavePolicy()
  const [testModel, setTestModel] = useState('claude-opus-4-8')
  const [confirmClear, setConfirmClear] = useState(false)
  const typedKeys = splitKeys(
    useWatch({ control: form.control, name: 'official_api_key' })
  )
  const shownLast4 =
    typedKeys.length > 0 ? typedKeys.map(last4) : props.keyLast4
  const proxy = useWatch({ control: form.control, name: 'official_proxy' })
  const test = useMutation({
    // The typed keys and proxy are what the administrator is about to save.
    mutationFn: (): Promise<OfficialKeyTestResult[]> =>
      testOfficialKeys({
        model: testModel.trim(),
        keys: typedKeys,
        proxy: proxy ?? '',
      }),
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })

  return (
    <SettingsCard
      title={t('Signature authenticity check (official)')}
      description={t(
        'Puts each signature into a fixed two-turn conversation and sends it to Anthropic’s free count_tokens endpoint. Only the signature is sent, never the client conversation. A signature Anthropic cannot read is forged; one bound to another conversation is genuine. When the official check fails or times out the response is let through. Which channels and customers are checked, and whether to notify or intercept, is set per row above.'
      )}
    >
      <div className='space-y-4'>
        <FormField
          control={form.control}
          name='official_api_key'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Anthropic official API keys')}</FormLabel>
              <FormControl>
                <Textarea
                  rows={3}
                  autoComplete='off'
                  spellCheck={false}
                  className='font-mono'
                  placeholder={t(
                    'One key per line, used in turn. Saved keys are never shown; leave blank to keep them.'
                  )}
                  {...field}
                />
              </FormControl>
              <FormDescription>
                {props.keyCount > 0
                  ? t(
                      '{{count}} keys configured. Typing here replaces them all.',
                      {
                        count: props.keyCount,
                      }
                    )
                  : t('No key configured; the authenticity check is skipped.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        {shownLast4.length > 0 && (
          <div className='text-muted-foreground flex flex-wrap items-center gap-2 text-xs'>
            <span>
              {typedKeys.length > 0 ? t('To be saved') : t('Saved keys')}
            </span>
            {shownLast4.map((suffix) => (
              <code
                key={suffix}
                className='bg-muted rounded px-1.5 py-0.5 font-mono'
              >
                …{suffix}
              </code>
            ))}
          </div>
        )}
        <div className='flex flex-wrap items-end gap-2'>
          <div className='space-y-1'>
            <FormLabel htmlFor='signature-official-test-model'>
              {t('Test model')}
            </FormLabel>
            <Input
              id='signature-official-test-model'
              className='w-56'
              value={testModel}
              onChange={(event) => setTestModel(event.target.value)}
            />
          </div>
          <Button
            type='button'
            variant='outline'
            disabled={
              test.isPending || (props.keyCount === 0 && typedKeys.length === 0)
            }
            onClick={() => test.mutate()}
          >
            {t('Test')}
          </Button>
          {props.keyCount > 0 && (
            <Button
              type='button'
              variant='ghost'
              className='text-destructive'
              disabled={savePolicy.isPending}
              onClick={() => setConfirmClear(true)}
            >
              {t('Clear saved keys')}
            </Button>
          )}
        </div>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Sends the minimal count_tokens request to Anthropic with each key and the proxy below, as typed, and reports the latency. ✓ means the key, proxy and network all work. Nothing is written to the usage log.'
          )}
        </p>
        {test.data && (
          <div
            className='bg-muted/40 rounded-md border p-3 text-sm'
            role='status'
          >
            {test.data.map((result) => (
              <div
                key={result.last4}
                className='flex flex-wrap items-baseline gap-2'
              >
                <code className='font-mono'>…{result.last4}</code>
                {result.ok ? (
                  <span className='text-emerald-600 dark:text-emerald-400'>
                    ✓ {result.latency_ms} ms
                  </span>
                ) : (
                  <span className='text-destructive'>
                    ✗ {result.status ? `HTTP ${result.status} · ` : ''}
                    {result.detail || t('Request failed')}
                  </span>
                )}
              </div>
            ))}
          </div>
        )}
        <SettingsFormGrid>
          <FormField
            control={form.control}
            name='official_proxy'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Outbound proxy (optional)')}</FormLabel>
                <FormControl>
                  <Input placeholder='http://127.0.0.1:7890' {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='official_timeout_ms'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Timeout (ms)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={500}
                    max={15000}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'How long one official request waits; when every try times out, the response is let through.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='official_retry_times'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Retries')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    max={5}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Times a timed-out or failed check (429, 5xx) is retried; each try has its own timeout. 0 means no retry.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsFormGrid>
      </div>
      <ConfirmDialog
        open={confirmClear}
        onOpenChange={setConfirmClear}
        title={t('Clear saved keys')}
        desc={t('The authenticity check stops until new keys are saved.')}
        destructive
        isLoading={savePolicy.isPending}
        handleConfirm={async () => {
          await savePolicy.mutateAsync({ [KEY_OPTION]: '' })
          setConfirmClear(false)
        }}
      />
    </SettingsCard>
  )
}
