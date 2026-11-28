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

import type { SignatureDriftSettings } from '../../types'

const PREFIX = 'signature_drift_setting.'

/** Words the final client error must not contain (mirrors the backend check). */
export const FORBIDDEN_FINAL_ERROR_WORDS = [
  '签名',
  '簽名',
  '漂移',
  'signature',
  'drift',
  'thinking',
  '思考',
]

/** Seconds shown when a side that was unlimited is limited again. */
const DEFAULT_LIMIT_SECONDS = 120

function isValidTokensPerMinuteJSON(value: string): boolean {
  if (value.trim() === '') return true
  try {
    const parsed: unknown = JSON.parse(value)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return false
    }
    return Object.entries(parsed).every(
      ([model, limit]) =>
        model.trim() !== '' &&
        typeof limit === 'number' &&
        Number.isInteger(limit) &&
        limit > 0
    )
  } catch {
    return false
  }
}

/** Mirrors RenderSignatureDriftRateLimitMessage on the backend. */
export function renderRateLimitMessage(
  template: string,
  model: string,
  orgID: string,
  limit: number
): string {
  const scope = [orgID && `org: ${orgID}`, model && `model: ${model}`]
    .filter(Boolean)
    .join(', ')
  return template
    .replaceAll('{limit}', limit.toLocaleString('en-US'))
    .replaceAll('{scope}', scope)
    .replaceAll('{model}', model)
    .replaceAll('{org}', orgID)
}

export function createSignatureDriftSchema(t: (key: string) => string) {
  const seconds = z.number().int().min(1).max(86400)
  return z.object({
    enabled: z.boolean(),
    mode: z.enum(['observe', 'enforce']),
    base_time: z.enum(['attempt_start', 'request_id']),
    max_early_seconds: seconds,
    early_unlimited: z.boolean(),
    max_late_seconds: seconds,
    late_unlimited: z.boolean(),
    decode_failure_action: z.enum(['pass', 'flag', 'block']),
    channel_ids: z
      .string()
      .regex(
        /^\s*(\d+\s*(,\s*\d+\s*)*)?$/,
        t('Use comma-separated channel IDs')
      ),
    models: z.string(),
    rate_limit_tier: z.enum(['start', 'build', 'scale']),
    rate_limit_tokens_per_minute: z
      .string()
      .refine(
        isValidTokensPerMinuteJSON,
        t('Use a JSON object of model name to a positive number')
      ),
    rate_limit_org_id: z.string().max(100),
    final_error_message: z
      .string()
      .max(1000)
      .refine(
        (value) =>
          !FORBIDDEN_FINAL_ERROR_WORDS.some((word) =>
            value.toLowerCase().includes(word)
          ),
        t('The message must not mention the signature check')
      ),
  })
}

export type SignatureDriftFormValues = z.infer<
  ReturnType<typeof createSignatureDriftSchema>
>

export function toSignatureDriftFormValues(
  settings: SignatureDriftSettings
): SignatureDriftFormValues {
  // A saved 0 means that side is not limited.
  const early = Number(
    settings[`${PREFIX}max_early_seconds`] ?? DEFAULT_LIMIT_SECONDS
  )
  const late = Number(
    settings[`${PREFIX}max_late_seconds`] ?? DEFAULT_LIMIT_SECONDS
  )
  return {
    enabled: Boolean(settings[`${PREFIX}enabled`]),
    mode: settings[`${PREFIX}mode`] === 'enforce' ? 'enforce' : 'observe',
    base_time:
      settings[`${PREFIX}base_time`] === 'request_id'
        ? 'request_id'
        : 'attempt_start',
    max_early_seconds: early > 0 ? early : DEFAULT_LIMIT_SECONDS,
    early_unlimited: early === 0,
    max_late_seconds: late > 0 ? late : DEFAULT_LIMIT_SECONDS,
    late_unlimited: late === 0,
    decode_failure_action:
      (['pass', 'flag', 'block'] as const).find(
        (value) => value === settings[`${PREFIX}decode_failure_action`]
      ) ?? 'pass',
    channel_ids: String(settings[`${PREFIX}channel_ids`] ?? ''),
    models: String(settings[`${PREFIX}models`] ?? ''),
    final_error_message: String(settings[`${PREFIX}final_error_message`] ?? ''),
    rate_limit_tier:
      (['start', 'build', 'scale'] as const).find(
        (value) => value === settings[`${PREFIX}rate_limit_tier`]
      ) ?? 'build',
    rate_limit_tokens_per_minute: String(
      settings[`${PREFIX}rate_limit_tokens_per_minute`] || '{}'
    ),
    rate_limit_org_id: String(settings[`${PREFIX}rate_limit_org_id`] ?? ''),
  }
}

/** Option values to save, keyed by the backend option names. */
export function toSignatureDriftOptions(
  values: SignatureDriftFormValues
): Record<string, string> {
  return {
    [`${PREFIX}enabled`]: String(values.enabled),
    [`${PREFIX}mode`]: values.mode,
    [`${PREFIX}base_time`]: values.base_time,
    [`${PREFIX}max_early_seconds`]: String(
      values.early_unlimited ? 0 : values.max_early_seconds
    ),
    [`${PREFIX}max_late_seconds`]: String(
      values.late_unlimited ? 0 : values.max_late_seconds
    ),
    [`${PREFIX}decode_failure_action`]: values.decode_failure_action,
    [`${PREFIX}channel_ids`]: values.channel_ids.replaceAll(/\s+/g, ''),
    [`${PREFIX}models`]: values.models
      .split(',')
      .map((model) => model.trim())
      .filter(Boolean)
      .join(','),
    [`${PREFIX}final_error_message`]: values.final_error_message.trim(),
    [`${PREFIX}rate_limit_tier`]: values.rate_limit_tier,
    [`${PREFIX}rate_limit_tokens_per_minute`]:
      values.rate_limit_tokens_per_minute.trim() || '{}',
    [`${PREFIX}rate_limit_org_id`]: values.rate_limit_org_id.trim(),
  }
}

const SAMPLE_REQUEST_ID = '20261125143110335558362826…'

/**
 * Builds the 429 bodies a client receives. It mirrors
 * SignatureDriftClientError on the backend.
 */
export function buildFinalErrorPreview(message: string) {
  const text = `${message} (request id: ${SAMPLE_REQUEST_ID})`
  return {
    claude: `HTTP 429\n${JSON.stringify({ error: { type: 'rate_limit_error', message: text }, type: 'error' }, null, 2)}`,
    openai: `HTTP 429\n${JSON.stringify({ error: { code: 'rate_limit_exceeded', message: text, type: 'rate_limit_error' } }, null, 2)}`,
  }
}
