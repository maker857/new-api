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

export const POLICY_MODES = ['off', 'notify', 'enforce'] as const
export type PolicyMode = (typeof POLICY_MODES)[number]

export const POLICY_MODE_LABELS: Record<PolicyMode, string> = {
  off: 'Off',
  notify: 'Notify only',
  enforce: 'Intercept',
}

const modeSchema = z.enum(POLICY_MODES)

const customerRowSchema = z.object({
  user_ids: z.array(z.number().int().positive()),
  drift_mode: modeSchema,
  verify_mode: modeSchema,
})

export const channelPolicySchema = z.object({
  id: z.string(),
  name: z.string().max(100),
  enabled: z.boolean(),
  channel_ids: z.array(z.number().int().positive()),
  all_channels: z.boolean(),
  models: z.array(z.string()),
  customers: z.array(customerRowSchema),
  others: customerRowSchema,
})

export type PolicyCustomerRow = z.infer<typeof customerRowSchema>
export type ChannelPolicy = z.infer<typeof channelPolicySchema>

export function newPolicyId(): string {
  return `p${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
}

export function newChannelPolicy(): ChannelPolicy {
  return {
    id: newPolicyId(),
    name: '',
    enabled: true,
    channel_ids: [],
    all_channels: false,
    models: [],
    customers: [],
    others: { user_ids: [], drift_mode: 'notify', verify_mode: 'off' },
  }
}

function asMode(value: unknown): PolicyMode {
  return POLICY_MODES.find((mode) => mode === value) ?? 'off'
}

function asIds(value: unknown): number[] {
  if (!Array.isArray(value)) return []
  return value.filter(
    (id): id is number =>
      typeof id === 'number' && Number.isInteger(id) && id > 0
  )
}

function toRow(value: unknown): PolicyCustomerRow {
  const row = (value ?? {}) as Record<string, unknown>
  return {
    user_ids: asIds(row.user_ids),
    drift_mode: asMode(row.drift_mode),
    verify_mode: asMode(row.verify_mode),
  }
}

/**
 * Mirrors legacyPolicy on the backend: settings saved before channel policies
 * become one policy, so the page shows what is actually in effect.
 */
export function legacyChannelPolicy(
  mode: string,
  channelIds: string,
  models: string
): ChannelPolicy {
  const ids = channelIds
    .split(',')
    .map((part) => Number(part.trim()))
    .filter((id) => Number.isInteger(id) && id > 0)
  return {
    ...newChannelPolicy(),
    id: 'legacy',
    channel_ids: ids,
    all_channels: ids.length === 0,
    models: models
      .split(',')
      .map((name) => name.trim())
      .filter(Boolean),
    others: {
      user_ids: [],
      drift_mode: mode === 'enforce' ? 'enforce' : 'notify',
      verify_mode: 'off',
    },
  }
}

/**
 * Parses the saved channel_policies option. null means policies were never
 * saved, so the legacy fields are still in effect.
 */
export function parseChannelPolicies(raw: string): ChannelPolicy[] | null {
  const trimmed = raw.trim()
  if (trimmed === '' || trimmed === 'null') return null
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (!Array.isArray(parsed)) return null
    return parsed.map((item: Record<string, unknown>) => ({
      id: typeof item.id === 'string' && item.id ? item.id : newPolicyId(),
      name: typeof item.name === 'string' ? item.name : '',
      enabled: item.enabled !== false,
      channel_ids: asIds(item.channel_ids),
      all_channels: item.all_channels === true,
      models: Array.isArray(item.models)
        ? item.models.filter((m): m is string => typeof m === 'string')
        : [],
      customers: Array.isArray(item.customers) ? item.customers.map(toRow) : [],
      others: { ...toRow(item.others), user_ids: [] },
    }))
  } catch {
    return null
  }
}

/**
 * Mirrors ValidateChannelPolicies on the backend. Returns the first problem
 * as an i18n key with its values, or null when the configuration is valid.
 */
export function findPolicyConflict(
  policies: ChannelPolicy[]
): { key: string; values: Record<string, string | number> } | null {
  const channelOwner = new Map<number, string>()
  let allChannelsOwner = ''
  for (const [index, policy] of policies.entries()) {
    const name = policy.name.trim() || `#${index + 1}`
    if (policy.all_channels) {
      if (allChannelsOwner) {
        return {
          key: 'Channel policies {{a}} and {{b}} both cover all Anthropic channels',
          values: { a: allChannelsOwner, b: name },
        }
      }
      allChannelsOwner = name
    } else if (policy.channel_ids.length === 0) {
      return {
        key: 'Channel policy {{name}}: choose at least one channel',
        values: { name },
      }
    }
    for (const id of policy.all_channels ? [] : policy.channel_ids) {
      const owner = channelOwner.get(id)
      if (owner !== undefined) {
        return {
          key: 'Channel #{{id}} is in both channel policies {{a}} and {{b}}',
          values: { id, a: owner, b: name },
        }
      }
      channelOwner.set(id, name)
    }
    const userRow = new Map<number, number>()
    for (const [rowIndex, row] of policy.customers.entries()) {
      if (row.user_ids.length === 0) {
        return {
          key: 'Channel policy {{name}}: customer row {{row}} has no customers',
          values: { name, row: rowIndex + 1 },
        }
      }
      for (const userId of row.user_ids) {
        const previous = userRow.get(userId)
        if (previous !== undefined) {
          return {
            key: 'Channel policy {{name}}: user {{user}} is in both customer rows {{a}} and {{b}}',
            values: { name, user: userId, a: previous, b: rowIndex + 1 },
          }
        }
        userRow.set(userId, rowIndex + 1)
      }
    }
  }
  return null
}

/** Resolution result shown by the "which row applies" preview. */
export type PolicyResolution = {
  policyName: string
  row: number | null // null = all / other customers
  hasCustomerRows: boolean
  drift: PolicyMode
  verify: PolicyMode
}

/** Mirrors SignatureDriftSetting.Resolve on the backend. */
export function resolvePolicy(
  policies: ChannelPolicy[],
  channelId: number,
  userId: number,
  model: string
): PolicyResolution | null {
  const enabled = policies.filter((policy) => policy.enabled)
  const policy =
    enabled.find(
      (item) => !item.all_channels && item.channel_ids.includes(channelId)
    ) ?? enabled.find((item) => item.all_channels)
  if (!policy) return null
  if (policy.models.length > 0 && !policy.models.includes(model)) return null
  const rowIndex = policy.customers.findIndex((row) =>
    row.user_ids.includes(userId)
  )
  const row = rowIndex >= 0 ? policy.customers[rowIndex] : policy.others
  return {
    policyName: policy.name,
    row: rowIndex >= 0 ? rowIndex + 1 : null,
    hasCustomerRows: policy.customers.length > 0,
    drift: row.drift_mode,
    verify: row.verify_mode,
  }
}
