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
import {
  channelPolicySchema,
  findPolicyConflict,
  legacyChannelPolicy,
  parseChannelPolicies,
} from './policies'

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
    base_time: z.enum(['attempt_start', 'request_id']),
    max_early_seconds: seconds,
    early_unlimited: z.boolean(),
    max_late_seconds: seconds,
    late_unlimited: z.boolean(),
    decode_failure_action: z.enum(['pass', 'flag', 'block']),
    channel_policies: z
      .array(channelPolicySchema)
      .superRefine((policies, ctx) => {
        const conflict = findPolicyConflict(policies)
        if (!conflict) return
        ctx.addIssue({
          code: 'custom',
          message: t(conflict.key).replaceAll(
            /\{\{(\w+)\}\}/g,
            (_, name: string) => String(conflict.values[name] ?? '')
          ),
        })
      }),
    official_api_key: z.string().max(20000),
    official_proxy: z
      .string()
      .trim()
      .refine(
        (value) => value === '' || /^(https?|socks5):\/\/\S+$/.test(value),
        t('Use an http, https or socks5 proxy URL')
      ),
    official_timeout_ms: z.number().int().min(500).max(15000),
    official_retry_times: z.number().int().min(0).max(5),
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
    // Never saved: the legacy mode / channel / model fields are in effect.
    channel_policies: parseChannelPolicies(
      String(settings[`${PREFIX}channel_policies`] ?? 'null')
    ) ?? [
      legacyChannelPolicy(
        String(settings[`${PREFIX}mode`] ?? 'observe'),
        String(settings[`${PREFIX}channel_ids`] ?? ''),
        String(settings[`${PREFIX}models`] ?? '')
      ),
    ],
    official_api_key: '',
    official_proxy: String(settings[`${PREFIX}official_proxy`] ?? ''),
    official_timeout_ms: Number(
      settings[`${PREFIX}official_timeout_ms`] || 5000
    ),
    official_retry_times: Number(
      settings[`${PREFIX}official_retry_times`] ?? 1
    ),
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
  const options: Record<string, string> = {
    [`${PREFIX}enabled`]: String(values.enabled),
    [`${PREFIX}base_time`]: values.base_time,
    [`${PREFIX}max_early_seconds`]: String(
      values.early_unlimited ? 0 : values.max_early_seconds
    ),
    [`${PREFIX}max_late_seconds`]: String(
      values.late_unlimited ? 0 : values.max_late_seconds
    ),
    [`${PREFIX}decode_failure_action`]: values.decode_failure_action,
    [`${PREFIX}channel_policies`]: JSON.stringify(
      values.channel_policies.map((policy) => ({
        ...policy,
        name: policy.name.trim(),
        channel_ids: policy.all_channels ? [] : policy.channel_ids,
        models: policy.models.map((model) => model.trim()).filter(Boolean),
        others: { ...policy.others, user_ids: [] },
      }))
    ),
    [`${PREFIX}official_proxy`]: values.official_proxy.trim(),
    [`${PREFIX}official_timeout_ms`]: String(values.official_timeout_ms),
    [`${PREFIX}official_retry_times`]: String(
      values.official_retry_times
    ),
    [`${PREFIX}final_error_message`]: values.final_error_message.trim(),
    [`${PREFIX}rate_limit_tier`]: values.rate_limit_tier,
    [`${PREFIX}rate_limit_tokens_per_minute`]:
      values.rate_limit_tokens_per_minute.trim() || '{}',
    [`${PREFIX}rate_limit_org_id`]: values.rate_limit_org_id.trim(),
  }
  // Keys are write-only: an empty field keeps the saved keys.
  const keys = values.official_api_key
    .split('\n')
    .map((key) => key.trim())
    .filter(Boolean)
  if (keys.length > 0) {
    options[`${PREFIX}official_api_key`] = keys.join('\n')
  }
  return options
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
