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
import { api } from '@/lib/api'

import type { HomePageContentResponse } from './types'

// ============================================================================
// Home Page APIs
// ============================================================================

/**
 * Get custom home page content
 * Returns Markdown/HTML content or iframe URL
 */
export async function getHomePageContent(): Promise<HomePageContentResponse> {
  // See getNotice in @/lib/api: the global `Cache-Control: no-store` is dropped
  // so the browser can hold an ETag and revalidate, letting the server answer
  // 304. Server-side `no-cache` keeps admin edits immediate.
  const res = await api.get('/api/home_page_content', {
    headers: { 'Cache-Control': null },
  })
  return res.data
}

export type HomepageDownload = { id: string; label: string; url: string }
export type HomepageDownloads = {
  ponyofish?: HomepageDownload[]
  ponyofish_version?: string
  antigravity?: HomepageDownload[]
}

export async function getHomepageDownloads(): Promise<HomepageDownloads> {
  const response = await api.get('/api/home/downloads')
  return response.data
}

export type HomepageDownloadToolStatus = {
  provider: string
  version?: string
  interval_minutes: number
  last_checked_at?: string
  last_synced_at?: string
  syncing: boolean
  last_error?: string
  cached_files: number
  total_files: number
  download_urls?: HomepageDownload[]
}

export type HomepageDownloadSyncStatus = {
  enabled: boolean
  download_mode: string
  tools: HomepageDownloadToolStatus[]
}

export async function getHomepageDownloadSyncStatus(): Promise<HomepageDownloadSyncStatus> {
  const response = await api.get('/api/option/homepage-downloads/status')
  if (!response.data?.success) {
    throw new Error(
      response.data?.message || 'Failed to load download sync status'
    )
  }
  return response.data.data
}

export async function triggerHomepageDownloadSync(
  provider?: string
): Promise<HomepageDownloadSyncStatus> {
  const response = await api.post(
    '/api/option/homepage-downloads/sync',
    provider ? { provider } : {}
  )
  if (!response.data?.success) {
    throw new Error(
      response.data?.message || 'Failed to trigger download sync'
    )
  }
  return response.data.data
}
