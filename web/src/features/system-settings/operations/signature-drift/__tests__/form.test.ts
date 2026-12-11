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
import { describe, expect, test } from 'vitest'

import type { SignatureDriftSettings } from '../../../types'
import {
  buildFinalErrorPreview,
  renderRateLimitMessage,
  createSignatureDriftSchema,
  toSignatureDriftFormValues,
  toSignatureDriftOptions,
} from '../form'

const t = (key: string) => key

const saved: SignatureDriftSettings = {
  'signature_drift_setting.enabled': true,
  'signature_drift_setting.mode': 'enforce',
  'signature_drift_setting.base_time': 'attempt_start',
  'signature_drift_setting.max_early_seconds': 120,
  'signature_drift_setting.max_late_seconds': 0,
  'signature_drift_setting.decode_failure_action': 'pass',
  'signature_drift_setting.channel_ids': '140,141',
  'signature_drift_setting.models': '',
  'signature_drift_setting.final_error_message': 'Busy',
  'signature_drift_setting.rate_limit_tier': 'start',
  'signature_drift_setting.rate_limit_tokens_per_minute': '{}',
  'signature_drift_setting.rate_limit_org_id': '',
  'signature_drift_setting.channel_policies': 'null',
  'signature_drift_setting.official_proxy': '',
  'signature_drift_setting.official_timeout_ms': 3000,
  'signature_drift_setting.official_retry_times': 1,
  SignatureOfficialApiKeyCount: 1,
  SignatureOfficialApiKeyLast4: '["abcd"]',
}

describe('signature drift settings form', () => {
  test.each([
    ['message naming the signature', { final_error_message: '签名漂移' }],
    ['a non-proxy URL', { official_proxy: 'ftp://proxy' }],
  ])('rejects %s', (_name, override) => {
    const values = { ...toSignatureDriftFormValues(saved), ...override }
    expect(createSignatureDriftSchema(t).safeParse(values).success).toBe(false)
  })

  test('rate-limit message quotes limit, org and model like Anthropic', () => {
    expect(
      renderRateLimitMessage(
        'rate limit of {limit} input tokens per minute ({scope}).',
        'claude-sonnet-4-6',
        'org-1',
        2000000
      )
    ).toBe(
      'rate limit of 2,000,000 input tokens per minute (org: org-1, model: claude-sonnet-4-6).'
    )
  })

  test('per-model overrides must be positive integers', () => {
    for (const [overrides, ok] of [
      ['{"claude-opus-5-5": 4000000}', true],
      ['{"claude-opus-5-5": 0}', false],
      ['[1]', false],
      ['not json', false],
    ] as const) {
      const values = {
        ...toSignatureDriftFormValues(saved),
        rate_limit_tokens_per_minute: overrides,
      }
      expect(createSignatureDriftSchema(t).safeParse(values).success).toBe(ok)
    }
  })
  test('a saved 0 shows as no limit and is saved back as 0', () => {
    const values = toSignatureDriftFormValues(saved)
    expect(values.late_unlimited).toBe(true)
    expect(values.max_late_seconds).toBe(120)
    expect(values.early_unlimited).toBe(false)
    const options = toSignatureDriftOptions({ ...values, max_late_seconds: 30 })
    expect(options['signature_drift_setting.max_late_seconds']).toBe('0')
    expect(options['signature_drift_setting.max_early_seconds']).toBe('120')
  })

  test('settings saved before channel policies load as one policy with the same handling', () => {
    const values = toSignatureDriftFormValues(saved)
    expect(values.channel_policies).toHaveLength(1)
    expect(values.channel_policies[0]).toMatchObject({
      channel_ids: [140, 141],
      all_channels: false,
      customers: [],
      others: { drift_mode: 'enforce', verify_mode: 'off' },
    })
    const options = toSignatureDriftOptions(values)
    expect(
      JSON.parse(options['signature_drift_setting.channel_policies'])
    ).toHaveLength(1)
  })

  test('saved channel policies, even an empty list, replace the legacy fields', () => {
    const values = toSignatureDriftFormValues({
      ...saved,
      'signature_drift_setting.channel_policies': '[]',
    })
    expect(values.channel_policies).toEqual([])
  })

  test('an empty key field keeps the saved keys and typed keys are saved one per line', () => {
    const values = toSignatureDriftFormValues(saved)
    expect(values.official_api_key).toBe('')
    expect(toSignatureDriftOptions(values)).not.toHaveProperty(
      'signature_drift_setting.official_api_key'
    )
    const typed = toSignatureDriftOptions({
      ...values,
      official_api_key: ' sk-a \n\n sk-b ',
    })
    expect(typed['signature_drift_setting.official_api_key']).toBe('sk-a\nsk-b')
  })

  test('the preview is always a 429 rate_limit_error', () => {
    const preview = buildFinalErrorPreview('Too many')
    expect(preview.claude).toMatch(/^HTTP 429\n/)
    expect(preview.claude).toContain('"type": "rate_limit_error"')
    expect(preview.openai).toContain('"code": "rate_limit_exceeded"')
  })
})
