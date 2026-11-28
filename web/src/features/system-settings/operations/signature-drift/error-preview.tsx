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

import { useQuery } from '@tanstack/react-query'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { SettingsCard } from '../../components/settings-card'
import { SettingsFormGrid } from '../../components/settings-form-layout'
import { getSignatureDriftPresets } from './api'
import { SignatureDriftSelectField, SignatureDriftTextField } from './fields'
import {
  buildFinalErrorPreview,
  renderRateLimitMessage,
  type SignatureDriftFormValues,
} from './form'

// A sample request for the preview; real errors quote the model sent upstream.
const SAMPLE_MODEL = 'claude-sonnet-4-6'
const SAMPLE_ORG = '3f2a9c1e-7b4d-4e8a-9c21-5d6e7f8a9b0c'

function sampleTokensPerMinute(
  overridesJSON: string,
  tierValues: { fable: number; general: number } | undefined
): number {
  try {
    const overrides: unknown = JSON.parse(overridesJSON || '{}')
    if (
      overrides &&
      typeof overrides === 'object' &&
      SAMPLE_MODEL in overrides
    ) {
      const value = (overrides as Record<string, unknown>)[SAMPLE_MODEL]
      if (typeof value === 'number' && value > 0) return value
    }
  } catch {
    // Invalid JSON is reported on the field itself.
  }
  return tierValues?.general ?? 5000000
}

type SignatureDriftErrorPreviewProps = {
  disabled: boolean
}

export function SignatureDriftErrorPreview(
  props: SignatureDriftErrorPreviewProps
) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const [message, tier, overrides, orgID] = useWatch({
    control: form.control,
    name: [
      'final_error_message',
      'rate_limit_tier',
      'rate_limit_tokens_per_minute',
      'rate_limit_org_id',
    ],
  })
  const presets = useQuery({
    queryKey: ['signature-drift-presets'],
    queryFn: getSignatureDriftPresets,
    staleTime: Infinity,
  })
  const template = message.trim() || presets.data?.rate_limit_template || ''
  const preview = buildFinalErrorPreview(
    renderRateLimitMessage(
      template,
      SAMPLE_MODEL,
      orgID.trim() || SAMPLE_ORG,
      sampleTokensPerMinute(overrides, presets.data?.tier_itpm[tier])
    )
  )

  return (
    <SettingsCard
      title={t('Error returned for a withheld non-stream response (429)')}
      description={t(
        'Non-stream: a withheld response fails with this 429 rate_limit_error; the ordinary retry rules act on it like on a real upstream 429, and the client receives it once retries run out. Stream: a cut-off stream always ends with the error Anthropic documents for mid-stream failures (event: error, overloaded_error, "Overloaded"). Neither names the signature check; the real cause stays in the admin log and Feishu alerts.'
      )}
      className={props.disabled ? 'opacity-70' : undefined}
    >
      <div className='space-y-4'>
        <SettingsFormGrid>
          <SignatureDriftSelectField
            name='rate_limit_tier'
            label='Anthropic usage tier'
            description='Picks the published input-tokens-per-minute value quoted for each model: Start 2,000,000 (Fable 500,000), Build 5,000,000 (Fable 1,500,000), Scale 10,000,000 (Fable 4,000,000).'
            options={[
              { value: 'start', label: 'Start' },
              { value: 'build', label: 'Build (default)' },
              { value: 'scale', label: 'Scale' },
            ]}
          />
          <SignatureDriftTextField
            name='rate_limit_org_id'
            label='Organization ID'
            description='Leave empty to derive a fixed UUID for each upstream key, in the same format as an Anthropic organization ID.'
          />
          <SignatureDriftTextField
            name='rate_limit_tokens_per_minute'
            label='Per-model overrides'
            description='Optional. One JSON object for all models, entries separated by commas: {"claude-opus-5-5": 4000000, "claude-sonnet-5-5": 4000000, "claude-fable-5-2": 800000}. Models not listed use the tier value.'
            placeholder='{"claude-opus-5-5": 4000000, "claude-fable-5-2": 800000}'
          />
          <SignatureDriftTextField
            name='final_error_message'
            label='Message'
            description='Leave empty for the default. For the 429 type the default is the text of Anthropic rate-limit errors; {limit}, {scope}, {model} and {org} are filled in. Must not mention signatures or drift.'
          />
        </SettingsFormGrid>
        <div className='grid gap-3 md:grid-cols-2'>
          {(['claude', 'openai'] as const).map((format) => (
            <div key={format} className='space-y-1'>
              <p className='text-muted-foreground text-xs'>
                {format === 'claude'
                  ? t('Claude format client receives')
                  : t('OpenAI format client receives')}
              </p>
              <pre
                className='bg-muted overflow-x-auto rounded-md p-3 font-mono text-xs whitespace-pre-wrap'
                data-testid={`final-error-preview-${format}`}
              >
                {preview[format]}
              </pre>
            </div>
          ))}
        </div>
      </div>
    </SettingsCard>
  )
}
