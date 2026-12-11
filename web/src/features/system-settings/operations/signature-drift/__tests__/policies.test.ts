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

import {
  findPolicyConflict,
  newChannelPolicy,
  resolvePolicy,
  type ChannelPolicy,
} from '../policies'

function policy(overrides: Partial<ChannelPolicy>): ChannelPolicy {
  return { ...newChannelPolicy(), ...overrides }
}

const eve = policy({
  name: 'EVE',
  channel_ids: [140, 193],
  customers: [
    { user_ids: [12, 35], drift_mode: 'enforce', verify_mode: 'enforce' },
    { user_ids: [99], drift_mode: 'off', verify_mode: 'off' },
  ],
  others: { user_ids: [], drift_mode: 'notify', verify_mode: 'notify' },
})
const fallback = policy({
  name: 'All',
  all_channels: true,
  others: { user_ids: [], drift_mode: 'notify', verify_mode: 'off' },
})

describe('channel policy resolution', () => {
  test.each([
    ['a listed customer uses their row', 140, 12, 'EVE', 1, 'enforce'],
    [
      'an unlisted customer uses the other-customers row',
      193,
      50,
      'EVE',
      null,
      'notify',
    ],
    [
      'a channel in no specific policy falls back to all channels',
      201,
      12,
      'All',
      null,
      'notify',
    ],
  ] as const)('%s', (_name, channel, user, policyName, row, drift) => {
    const result = resolvePolicy([eve, fallback], channel, user, '')
    expect(result).toMatchObject({ policyName, row, drift })
  })

  test('a channel in no policy and no all-channels policy is not checked', () => {
    expect(resolvePolicy([eve], 201, 12, '')).toBeNull()
  })

  test('a model filter leaves other models unchecked', () => {
    const scoped = policy({ ...eve, models: ['claude-fable-5-2'] })
    expect(resolvePolicy([scoped], 140, 12, 'claude-opus-5-5')).toBeNull()
    expect(resolvePolicy([scoped], 140, 12, 'claude-fable-5-2')).not.toBeNull()
  })
})

describe('channel policy conflicts', () => {
  test.each([
    [
      'a channel in two policies',
      [eve, policy({ name: 'B', channel_ids: [193] })],
    ],
    [
      'two all-channel policies',
      [fallback, policy({ name: 'B', all_channels: true })],
    ],
    ['a policy without channels', [policy({ name: 'B' })]],
    [
      'a user in two rows',
      [
        policy({
          name: 'B',
          channel_ids: [1],
          customers: [
            { user_ids: [5], drift_mode: 'off', verify_mode: 'off' },
            { user_ids: [5], drift_mode: 'off', verify_mode: 'off' },
          ],
        }),
      ],
    ],
    [
      'a customer row without customers',
      [
        policy({
          name: 'B',
          channel_ids: [1],
          customers: [{ user_ids: [], drift_mode: 'off', verify_mode: 'off' }],
        }),
      ],
    ],
  ] as const)('rejects %s', (_name, policies) => {
    expect(findPolicyConflict([...policies])).not.toBeNull()
  })

  test('accepts separate channels and one all-channels policy', () => {
    expect(findPolicyConflict([eve, fallback])).toBeNull()
  })
})
