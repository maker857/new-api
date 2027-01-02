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
export type HomepageDownloadProvider =
  | 'ponyofish'
  | 'claude'
  | 'codex'
  | 'antigravity'

export type HomepageDownloadSyncMinutes = Record<
  HomepageDownloadProvider,
  number
>

export const HOMEPAGE_DOWNLOAD_PROVIDERS: readonly HomepageDownloadProvider[] =
  ['ponyofish', 'claude', 'codex', 'antigravity']

export const DEFAULT_HOMEPAGE_DOWNLOAD_SYNC_MINUTES: HomepageDownloadSyncMinutes =
  {
    ponyofish: 30,
    claude: 720,
    codex: 720,
    antigravity: 720,
  }

export type HomePageStyleConfig = {
  style: 'default' | 'simple'
  downloadMode: 'direct' | 'proxy'
  downloadSyncMinutes: HomepageDownloadSyncMinutes
  title: string
  highlight: string
  description: string
  tutorialUrl: string
  downloadUrl: string
  apiBase: string
  card1Title: string
  card1Text: string
  card2Title: string
  card2Text: string
  card3Title: string
  card3Text: string
}

export const DEFAULT_HOME_PAGE_STYLE: HomePageStyleConfig = {
  style: 'default',
  downloadMode: 'proxy',
  downloadSyncMinutes: { ...DEFAULT_HOMEPAGE_DOWNLOAD_SYNC_MINUTES },
  title: '一站式 AI 接入',
  highlight: '连接领先的模型',
  description: '通过统一 API，将您的应用连接到各类 AI 模型。',
  tutorialUrl: '/getting-started',
  downloadUrl: '/client-downloads',
  apiBase: '',
  card1Title: '轻松开始',
  card1Text: '按照新手教程连接您的应用。',
  card2Title: '统一接口',
  card2Text: '通过统一接口访问可用模型。',
  card3Title: '管理使用情况',
  card3Text: '在控制台查看使用情况并管理账户。',
}

function normalizeSyncInterval(
  value: unknown,
  fallback: number
): number {
  const num = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(num) || num < 0) return fallback
  const rounded = Math.trunc(num)
  if (rounded === 0) return 0
  return Math.min(Math.max(rounded, 5), 10080)
}

export function parseHomePageStyle(value: unknown): HomePageStyleConfig {
  const createDefault = (): HomePageStyleConfig => ({
    ...DEFAULT_HOME_PAGE_STYLE,
    downloadSyncMinutes: { ...DEFAULT_HOMEPAGE_DOWNLOAD_SYNC_MINUTES },
  })
  if (typeof value !== 'string' || !value) return createDefault()
  try {
    const raw: unknown = JSON.parse(value)
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
      return createDefault()
    }
    const object = raw as Record<string, unknown>
    const legacyDefaults: Partial<Record<keyof HomePageStyleConfig, string>> = {
      title: 'One key for AI',
      highlight: 'Connect to leading models',
      description:
        'Connect your applications to AI models through one unified API.',
      card1Title: 'Easy to get started',
      card1Text: 'Follow the guide to connect your applications.',
      card2Title: 'Unified API',
      card2Text: 'Access available models through a unified interface.',
      card3Title: 'Manage your usage',
      card3Text: 'View your usage and manage your account in the dashboard.',
    }
    const result = createDefault()
    const stringKeys: (Exclude<
      keyof HomePageStyleConfig,
      'style' | 'downloadMode' | 'downloadSyncMinutes'
    >)[] = [
      'title',
      'highlight',
      'description',
      'tutorialUrl',
      'downloadUrl',
      'apiBase',
      'card1Title',
      'card1Text',
      'card2Title',
      'card2Text',
      'card3Title',
      'card3Text',
    ]
    for (const key of stringKeys) {
      if (typeof object[key] !== 'string') continue
      const storedValue = object[key]
      const valueForKey =
        storedValue === legacyDefaults[key]
          ? DEFAULT_HOME_PAGE_STYLE[key]
          : storedValue
      if (
        valueForKey !== '' ||
        (key !== 'title' &&
          key !== 'highlight' &&
          key !== 'description' &&
          key !== 'tutorialUrl' &&
          key !== 'downloadUrl')
      ) {
        result[key] = valueForKey
      }
    }
    result.style = object.style === 'simple' ? 'simple' : 'default'
    result.downloadMode = object.downloadMode === 'direct' ? 'direct' : 'proxy'
    if (
      object.downloadSyncMinutes &&
      typeof object.downloadSyncMinutes === 'object' &&
      !Array.isArray(object.downloadSyncMinutes)
    ) {
      const rawSync = object.downloadSyncMinutes as Record<string, unknown>
      for (const provider of HOMEPAGE_DOWNLOAD_PROVIDERS) {
        if (provider in rawSync) {
          result.downloadSyncMinutes[provider] = normalizeSyncInterval(
            rawSync[provider],
            DEFAULT_HOMEPAGE_DOWNLOAD_SYNC_MINUTES[provider]
          )
        }
      }
    }
    return result
  } catch {
    return createDefault()
  }
}

export function safeHomepageActionTarget(value: unknown): string | undefined {
  if (typeof value !== 'string' || !value.trim()) return undefined
  const target = value.trim()
  if (
    target.startsWith('/') &&
    !target.startsWith('//') &&
    !target.includes('\\')
  ) {
    return target
  }
  return safeHomePageUrl(target)
}

export function safeHomePageUrl(value: unknown): string | undefined {
  if (typeof value !== 'string' || !value.trim()) return undefined
  try {
    const url = new URL(value.trim())
    if (
      (url.protocol !== 'https:' && url.protocol !== 'http:') ||
      url.username ||
      url.password
    ) {
      return undefined
    }
    return url.href
  } catch {
    return undefined
  }
}
