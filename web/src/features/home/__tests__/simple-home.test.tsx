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
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Home } from '../index'
import { SimpleHome } from '../simple-home'
import { SimpleResourcePage } from '../simple-resource-page'
import { DEFAULT_HOME_PAGE_STYLE } from '../style-config'

const state = vi.hoisted(() => ({
  status: {
    system_name: 'Example Site',
    docs_link: '/docs',
    home_page_style_config: '',
  },
  latestDownloads: undefined as
    | {
        ponyofish?: { id: string; label: string; url: string }[]
        antigravity?: { id: string; label: string; url: string }[]
      }
    | undefined,
  authUser: null as { id: number } | null,
}))

vi.mock('@tanstack/react-query', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-query')>()),
  useQuery: () => ({ data: state.latestDownloads }),
}))
vi.mock('./api', () => ({ getHomepageDownloads: vi.fn() }))
vi.mock('./hooks', () => ({
  useHomePageContent: () => ({ content: null, isLoaded: true, isUrl: false }),
}))
vi.mock('@/context/theme-provider', () => ({
  useTheme: () => ({ resolvedTheme: 'light' }),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (selector?: (store: unknown) => unknown) => {
    const store = { auth: { user: state.authUser } }
    return selector ? selector(store) : store
  },
}))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      key.replaceAll(/\{\{(\w+)\}\}/g, (match, name: string) =>
        options && name in options ? String(options[name]) : match
      ),
    i18n: { language: 'en' },
  }),
}))
vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({
    status: state.status,
    loading: false,
  }),
}))
vi.mock('@/components/layout', () => ({
  PublicLayout: ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  ),
}))
vi.mock('@/components/layout/components/footer', () => ({
  Footer: () => <footer>Public footer</footer>,
}))
vi.mock('@/features/errors/not-found-error', () => ({
  NotFoundError: () => <div>Not found</div>,
}))
vi.mock('@/components/copy-button', () => ({ CopyButton: () => null }))
vi.mock('@tanstack/react-router', () => ({
  Link: ({
    to,
    target,
    children,
  }: {
    to: string
    target?: string
    children?: ReactNode
  }) => (
    <a href={to} target={target}>
      {children}
    </a>
  ),
}))
vi.mock('@/components/ui/button', () => ({
  Button: ({
    children,
    render,
    onClick,
  }: {
    children: ReactNode
    render?: ReactElement<{ href?: string; to?: string; target?: string }>
    onClick?: () => void
  }) =>
    render ? (
      <a
        href={render.props.href ?? render.props.to}
        target={render.props.target}
      >
        {children}
      </a>
    ) : (
      <button type='button' onClick={onClick}>
        {children}
      </button>
    ),
}))

afterEach(() => {
  cleanup()
  state.latestDownloads = undefined
  state.authUser = null
})

describe('simple homepage', () => {
  it('uses the configured homepage as the landing page in simple style', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<Home />)

    expect(screen.getByRole('heading', { name: /一站式 AI 接入/ })).toBeTruthy()
    expect(screen.getByRole('main').className).toContain('min-h-svh')
    expect(screen.getByText('轻松开始')).toBeTruthy()
    expect(screen.queryByText('Public footer')).toBeNull()
    expect(
      screen.queryByText('Four steps to connect your AI client')
    ).toBeNull()
  })

  it('shows configured site information and default cards', () => {
    render(
      <SimpleHome
        config={{
          ...DEFAULT_HOME_PAGE_STYLE,
          style: 'simple',
          apiBase: 'https://example.com/v1',
          tutorialUrl: 'https://example.com/guide',
          downloadUrl: 'https://example.com/downloads',
        }}
      />
    )
    expect(screen.getByText('Example Site')).toBeTruthy()
    expect(screen.getByText('https://example.com/v1')).toBeTruthy()
    expect(
      screen.getByText('Getting started guide', { exact: false })
    ).toBeTruthy()
    expect(screen.getByText('Developer documentation')).toBeTruthy()
    expect(screen.getByText('轻松开始')).toBeTruthy()
    expect(
      screen
        .getByRole('link', { name: /Getting started guide/ })
        .getAttribute('href')
    ).toBe('https://example.com/guide')
    expect(
      screen
        .getByRole('link', { name: /Software download/ })
        .getAttribute('href')
    ).toBe('https://example.com/downloads')
    expect(
      screen
        .getByRole('link', { name: /Developer documentation/ })
        .getAttribute('href')
    ).toBe('/developer-guide')
  })
  it('keeps the shared footer on the guide and resource pages', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='docs' />)
    expect(screen.getByText('Public footer')).toBeTruthy()
  })

  it('shows built-in links and hides cards when unconfigured', () => {
    render(
      <SimpleHome
        config={{
          ...DEFAULT_HOME_PAGE_STYLE,
          style: 'simple',
          card1Title: '',
          card1Text: '',
          card2Title: '',
          card2Text: '',
          card3Title: '',
          card3Text: '',
        }}
      />
    )
    expect(screen.getByText('Software download')).toBeTruthy()
    expect(screen.queryByText('API BASE')).toBeNull()
    expect(screen.queryByText('Easy to get started')).toBeNull()
  })
})

describe('simple homepage resource pages', () => {
  it('uses the configured API address in examples and hides these pages in default style', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      apiBase: 'https://api.example.org/v1',
    })
    const view = render(<SimpleResourcePage page='docs' />)
    expect(screen.getAllByText('https://api.example.org/v1')).toHaveLength(1)
    expect(
      screen.getByText(/api.example.org\/v1\/chat\/completions/)
    ).toBeTruthy()
    state.status.home_page_style_config = JSON.stringify({ style: 'default' })
    view.rerender(<SimpleResourcePage page='docs' />)
    expect(screen.getByText('Not found')).toBeTruthy()
  })

  it.each(['guide', 'downloads', 'docs'] as const)(
    'keeps the %s resource page hidden when the original UI is active',
    (resourcePage) => {
      state.status.home_page_style_config = JSON.stringify({
        style: 'default',
      })
      render(<SimpleResourcePage page={resourcePage} />)
      expect(screen.getByText('Not found')).toBeTruthy()
      expect(screen.queryByRole('main')).toBeNull()
    }
  )

  it('renders packages returned by the automatic official-source lookup', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      downloadMode: 'direct',
    })
    state.latestDownloads = {
      ponyofish: [
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://github.com/kalisam2015/ponyofish/releases/download/v0.7.6/BrandHelper-Setup-0.7.6.exe',
        },
      ],
      antigravity: [
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://edgedl.me.gvt1.com/antigravity/current.exe',
        },
      ],
    }
    render(<SimpleResourcePage page='downloads' />)
    expect(
      screen.queryByRole('tab', { name: 'Chinese language packs' })
    ).toBeNull()
    fireEvent.click(screen.getByRole('tab', { name: 'Antigravity' }))
    const windowsLinks = screen.getAllByRole('link', {
      name: 'Download · Windows x64',
    })
    expect(windowsLinks.map((link) => link.getAttribute('href'))).toEqual(
      expect.arrayContaining([
        'https://github.com/kalisam2015/ponyofish/releases/download/v0.7.6/BrandHelper-Setup-0.7.6.exe',
        'https://edgedl.me.gvt1.com/antigravity/current.exe',
      ])
    )
  })

  it('opens every four-step guide action in a new tab', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='guide' />)
    for (const name of ['Open sign-in page', 'Open sign-up page']) {
      expect(screen.getByRole('link', { name }).getAttribute('target')).toBe(
        '_blank'
      )
    }
    for (const tab of [/Add credit/, /Create key/, /Connect client/]) {
      fireEvent.click(screen.getByRole('tab', { name: tab }))
      const stepLinks = screen
        .getAllByRole('link')
        .filter((link) =>
          ['/wallet', '/keys', '/client-downloads'].includes(
            link.getAttribute('href') ?? ''
          )
        )
      expect(stepLinks.length).toBeGreaterThan(0)
      for (const link of stepLinks) {
        expect(link.getAttribute('target')).toBe('_blank')
      }
    }
  })

  it('shows the four-step guide as a single navigable walkthrough', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='guide' />)
    expect(
      screen.getByRole('heading', { name: 'Create an account and sign in' })
    ).toBeTruthy()
    expect(
      screen.queryByRole('heading', { name: 'Add funds if needed' })
    ).toBeNull()
    expect(
      screen
        .getByRole('link', { name: 'Open sign-in page' })
        .getAttribute('href')
    ).toBe('/sign-in')
    expect(
      screen
        .getByRole('link', { name: 'Open sign-up page' })
        .getAttribute('href')
    ).toBe('/sign-up')
    expect(
      screen
        .getByRole('link', { name: 'Create an account' })
        .getAttribute('href')
    ).toBe('/sign-up')
    expect(
      screen.getByRole('link', { name: 'View models' }).getAttribute('href')
    ).toBe('/pricing')
    expect(screen.queryByRole('link', { name: 'Open wallet' })).toBeNull()
    fireEvent.click(screen.getByRole('tab', { name: /Add credit/ }))
    expect(
      screen.getByRole('heading', { name: 'Add funds if needed' })
    ).toBeTruthy()
    expect(
      screen.queryByRole('heading', { name: 'Create an account and sign in' })
    ).toBeNull()
  })

  it('sends signed-in users from the account step straight to the dashboard', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    state.authUser = { id: 7 }
    render(<SimpleResourcePage page='guide' />)
    const dashboardLinks = screen.getAllByRole('link', {
      name: /Go to Dashboard/,
    })
    expect(dashboardLinks.length).toBeGreaterThan(0)
    for (const link of dashboardLinks) {
      expect(link.getAttribute('href')).toBe('/dashboard')
    }
    expect(
      screen
        .queryAllByRole('link')
        .filter((link) =>
          ['/sign-in', '/sign-up'].includes(link.getAttribute('href') ?? '')
        )
    ).toEqual([])
  })

  it('normalizes the configured API address before adding protocol paths', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      apiBase: 'https://api.example.org/v1beta/?source=guide#example',
    })
    render(<SimpleResourcePage page='docs' />)
    expect(screen.getByText('https://api.example.org/v1')).toBeTruthy()
    expect(
      screen
        .getByRole('link', { name: 'Create an API key' })
        .getAttribute('href')
    ).toBe('/keys')
    expect(
      screen.getByText(/POST https:\/\/api.example.org\/v1\/messages/)
    ).toBeTruthy()
    expect(screen.queryByText(/source=guide/)).toBeNull()
  })

  it('builds proxy links from publisher URLs when proxy download mode is selected', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      downloadMode: 'proxy',
    })
    state.latestDownloads = {
      ponyofish: [
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://github.com/kalisam2015/ponyofish/releases/download/v0.7.6/BrandHelper-Setup-0.7.6.exe',
        },
      ],
      antigravity: [
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://edgedl.me.gvt1.com/antigravity/current.exe',
        },
      ],
    }
    render(<SimpleResourcePage page='downloads' />)
    fireEvent.click(screen.getByRole('tab', { name: 'Antigravity' }))
    expect(
      screen
        .getAllByRole('link', { name: 'Download · Windows x64' })
        .map((link) => link.getAttribute('href'))
    ).toEqual([
      '/api/home/downloads/file?provider=ponyofish&id=windows-x64',
      '/api/home/downloads/file?provider=antigravity&id=windows-x64',
    ])
    fireEvent.click(screen.getByRole('tab', { name: 'Codex' }))
    expect(
      screen
        .getAllByRole('link', { name: 'Download · Windows x64' })
        .map((link) => link.getAttribute('href'))
    ).toContain('/api/home/downloads/file?provider=codex&id=windows-x64')
  })

  it('keeps CC Switch setup steps collapsed until the client card expands them', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      apiBase: 'https://api.example.org/v1',
    })
    render(<SimpleResourcePage page='downloads' />)
    fireEvent.click(screen.getByRole('tab', { name: 'Claude' }))
    const claudeTrigger = screen.getByRole('button', {
      name: 'Setup steps for Claude',
    })
    expect(claudeTrigger.getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByRole('list')).toBeNull()

    fireEvent.click(claudeTrigger)
    expect(claudeTrigger.getAttribute('aria-expanded')).toBe('true')
    const steps = screen.getByRole('list')
    expect(within(steps).getAllByRole('listitem')).toHaveLength(5)
    expect(within(steps).getByText('https://api.example.org')).toBeTruthy()
  })

  it('gives Codex the OpenAI address and Antigravity no CC Switch steps', () => {
    state.status.home_page_style_config = JSON.stringify({
      style: 'simple',
      apiBase: 'https://api.example.org/v1',
    })
    render(<SimpleResourcePage page='downloads' />)
    fireEvent.click(screen.getByRole('tab', { name: 'Codex' }))
    fireEvent.click(
      screen.getByRole('button', { name: 'Setup steps for Codex' })
    )
    expect(
      within(screen.getByRole('list')).getByText('https://api.example.org/v1')
    ).toBeTruthy()

    fireEvent.click(screen.getByRole('tab', { name: 'Antigravity' }))
    expect(screen.queryByRole('button', { name: /Setup steps for/ })).toBeNull()
  })

  it('uses the current site address in setup steps when no public API address is configured', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='downloads' />)
    fireEvent.click(screen.getByRole('tab', { name: 'Codex' }))
    fireEvent.click(
      screen.getByRole('button', { name: 'Setup steps for Codex' })
    )
    expect(
      within(screen.getByRole('list')).getByText(`${window.location.origin}/v1`)
    ).toBeTruthy()
  })

  it('titles each AI client card as its desktop app while BrandHelper keeps its name', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='downloads' />)
    expect(screen.getByRole('heading', { name: 'BrandHelper' })).toBeTruthy()
    for (const name of ['Claude', 'Codex', 'Antigravity']) {
      fireEvent.click(screen.getByRole('tab', { name }))
      expect(
        screen.getByRole('heading', { name: `${name} Desktop` })
      ).toBeTruthy()
    }
  })

  it('lets an existing user skip directly to client setup', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='guide' />)
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Already have an account? Connect your client',
      })
    )
    expect(
      screen
        .getByRole('tab', { name: /Connect client/ })
        .getAttribute('aria-selected')
    ).toBe('true')
    expect(
      screen.getByRole('heading', { name: 'Install and configure a client' })
    ).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /Previous step/ }))
    expect(
      screen.getByRole('heading', { name: 'Create an API key' })
    ).toBeTruthy()
  })

  it('does not invent an API address when none is configured', () => {
    state.status.home_page_style_config = JSON.stringify({ style: 'simple' })
    render(<SimpleResourcePage page='docs' />)
    expect(
      screen.getByText(
        'The site administrator has not configured the public API address yet.'
      )
    ).toBeTruthy()
    expect(screen.queryByText('cURL example')).toBeNull()
  })
})
