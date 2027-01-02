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
import { describe, expect, it } from 'vitest'

import {
  DEFAULT_HOME_PAGE_STYLE,
  parseHomePageStyle,
  safeHomepageActionTarget,
  safeHomePageUrl,
} from '../style-config'

describe('homepage style settings', () => {
  it('preserves the original homepage for missing or invalid settings', () => {
    for (const value of [
      undefined,
      '',
      'invalid',
      '[]',
      'null',
      '{"style":"other"}',
    ]) {
      expect(parseHomePageStyle(value)).toEqual(DEFAULT_HOME_PAGE_STYLE)
    }
  })
  it('downloads through this server unless direct mode is chosen explicitly', () => {
    expect(
      parseHomePageStyle(JSON.stringify({ style: 'simple' })).downloadMode
    ).toBe('proxy')
    expect(
      parseHomePageStyle(
        JSON.stringify({ style: 'simple', downloadMode: 'unknown' })
      ).downloadMode
    ).toBe('proxy')
    expect(
      parseHomePageStyle(
        JSON.stringify({ style: 'simple', downloadMode: 'direct' })
      ).downloadMode
    ).toBe('direct')
  })
  it('provides Chinese default copy and migrates the former English defaults', () => {
    expect(DEFAULT_HOME_PAGE_STYLE).toMatchObject({
      title: '一站式 AI 接入',
      highlight: '连接领先的模型',
      description: '通过统一 API，将您的应用连接到各类 AI 模型。',
      card2Title: '统一接口',
      card3Title: '管理使用情况',
    })
    expect(
      parseHomePageStyle(
        JSON.stringify({
          style: 'simple',
          title: 'One key for AI',
          highlight: 'Connect to leading models',
          description:
            'Connect your applications to AI models through one unified API.',
          card1Title: 'Easy to get started',
          card1Text: 'Follow the guide to connect your applications.',
          card2Title: 'Unified API',
          card2Text: 'Access available models through a unified interface.',
          card3Title: 'Manage your usage',
          card3Text:
            'View your usage and manage your account in the dashboard.',
        })
      )
    ).toEqual({ ...DEFAULT_HOME_PAGE_STYLE, style: 'simple' })
    expect(
      parseHomePageStyle(JSON.stringify({ title: 'My custom homepage title' }))
        .title
    ).toBe('My custom homepage title')
  })
  it('loads a simple homepage and preserves intentionally empty fields', () => {
    expect(
      parseHomePageStyle(
        JSON.stringify({ style: 'simple', title: 'Example', card1Title: '' })
      )
    ).toEqual({
      ...DEFAULT_HOME_PAGE_STYLE,
      style: 'simple',
      title: 'Example',
      card1Title: '',
    })
  })
  it('keeps homepage content and built-in action targets visible when saved values are blank', () => {
    expect(
      parseHomePageStyle(
        JSON.stringify({
          style: 'simple',
          title: '',
          highlight: '',
          description: '',
          tutorialUrl: '',
          downloadUrl: '',
        })
      )
    ).toMatchObject({
      title: DEFAULT_HOME_PAGE_STYLE.title,
      highlight: DEFAULT_HOME_PAGE_STYLE.highlight,
      description: DEFAULT_HOME_PAGE_STYLE.description,
      tutorialUrl: '/getting-started',
      downloadUrl: '/client-downloads',
    })
  })
  it('accepts safe built-in paths and absolute HTTP(S) action URLs', () => {
    expect(safeHomepageActionTarget('/getting-started')).toBe(
      '/getting-started'
    )
    expect(safeHomepageActionTarget('https://example.org/guide')).toBe(
      'https://example.org/guide'
    )
    expect(safeHomepageActionTarget('//example.org/guide')).toBeUndefined()
  })
  it('normalizes per-tool download sync intervals', () => {
    expect(
      parseHomePageStyle(
        JSON.stringify({
          style: 'simple',
          downloadSyncMinutes: {
            ponyofish: 2,
            claude: 0,
            codex: 60,
            antigravity: -10,
          },
        })
      ).downloadSyncMinutes
    ).toEqual({
      ponyofish: 5,
      claude: 0,
      codex: 60,
      antigravity: 720,
    })
  })
  it('only accepts absolute HTTP(S) addresses without credentials', () => {
    expect(safeHomePageUrl(' https://example.com/v1 ')).toBe(
      'https://example.com/v1'
    )
    for (const value of [
      '',
      '/relative',
      'javascript:alert(1)',
      'https://user:pass@example.com',
      null,
    ]) {
      expect(safeHomePageUrl(value)).toBeUndefined()
    }
  })
})
