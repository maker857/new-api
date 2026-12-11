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

import type { Option } from '@/components/multi-select'
import { getChannels } from '@/features/channels/api'
import { searchUsers } from '@/features/users/api'

/** Anthropic channels are the only ones the signature checks run on. */
const ANTHROPIC_CHANNEL_TYPE = 14
const PAGE_SIZE = 100
const MAX_CHANNEL_PAGES = 20
const MAX_USER_PAGES = 5

/** Every Anthropic channel, as picker options keyed by channel id. */
export function useAnthropicChannelOptions() {
  return useQuery({
    queryKey: ['signature-drift', 'anthropic-channels'],
    queryFn: async (): Promise<Option[]> => {
      const options: Option[] = []
      for (let page = 1; page <= MAX_CHANNEL_PAGES; page++) {
        const response = await getChannels({
          p: page,
          page_size: PAGE_SIZE,
          type: ANTHROPIC_CHANNEL_TYPE,
        })
        const items = response.data?.items ?? []
        for (const channel of items) {
          options.push({
            value: String(channel.id),
            label: `#${channel.id} ${channel.name}`,
          })
        }
        if (items.length < PAGE_SIZE) break
      }
      return options
    },
    staleTime: 60 * 1000,
  })
}

/**
 * The first users, as picker options keyed by user id. Users beyond them can
 * still be added by typing their id.
 */
export function useUserOptions() {
  return useQuery({
    queryKey: ['signature-drift', 'users'],
    queryFn: async (): Promise<Option[]> => {
      const options: Option[] = []
      for (let page = 1; page <= MAX_USER_PAGES; page++) {
        const response = await searchUsers({ p: page, page_size: PAGE_SIZE })
        const items = response.data?.items ?? []
        for (const user of items) {
          options.push({
            value: String(user.id),
            label: `${user.username} (${user.id})`,
          })
        }
        if (items.length < PAGE_SIZE) break
      }
      return options
    },
    staleTime: 60 * 1000,
  })
}

/** Adds an option for every selected id the loaded options do not list. */
export function withSelectedIds(
  options: Option[],
  ids: number[],
  label: (id: number) => string
): Option[] {
  const known = new Set(options.map((option) => option.value))
  const extra = ids
    .filter((id) => !known.has(String(id)))
    .map((id) => ({ value: String(id), label: label(id) }))
  return extra.length > 0 ? [...options, ...extra] : options
}

/** Keeps the positive integer ids of picker values, in order, once each. */
export function toIds(values: string[]): number[] {
  const ids: number[] = []
  for (const value of values) {
    const id = Number(value.trim().replace(/^#/, ''))
    if (Number.isInteger(id) && id > 0 && !ids.includes(id)) ids.push(id)
  }
  return ids
}
