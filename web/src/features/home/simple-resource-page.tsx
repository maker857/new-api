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
import { Link } from '@tanstack/react-router'
import { ArrowLeft, ArrowRight, ArrowUpRight, Download } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { NotFoundError } from '@/features/errors/not-found-error'
import { useStatus } from '@/hooks/use-status'
import { useAuthStore } from '@/stores/auth-store'

import { getHomepageDownloads } from './api'
import { SimpleGuideDetails } from './simple-guide-details'
import { SimplePublicLayout } from './simple-public-layout'
import { parseHomePageStyle, safeHomePageUrl } from './style-config'

const cardClass =
  'rounded-[24px] border border-[#e7dfd1] bg-[#fbfaf7] p-5 shadow-sm dark:border-[#494339] dark:bg-[#292723]'
const accentClass = 'text-[#c75f3e] dark:text-[#f29d7c]'
const tabListClass =
  'grid h-auto group-data-horizontal/tabs:h-auto w-full grid-cols-2 rounded-xl bg-[#efede5] p-1 dark:bg-[#1c1b19]'
const tabTriggerClass =
  'min-h-10 rounded-lg px-3 text-xs data-active:bg-[#fbfaf7] data-active:text-[#191919] data-active:shadow-sm sm:text-sm dark:data-active:bg-[#34312c] dark:data-active:text-[#f5f2ec]'

export function SimpleResourcePage({
  page,
}: {
  page: 'guide' | 'downloads' | 'docs'
}) {
  const { t } = useTranslation()
  // Signed-in users skip /sign-in: its guard only re-checks the session and
  // then redirects, which leaves the click waiting on that round trip.
  const isAuthenticated = useAuthStore((s) => Boolean(s.auth.user))
  const accountHref = isAuthenticated ? '/dashboard' : '/sign-in'
  const [guideTab, setGuideTab] = useState('steps')
  const [guideStep, setGuideStep] = useState('0')
  const [downloadProduct, setDownloadProduct] = useState('claude')
  const [downloadPlatform, setDownloadPlatform] = useState(() => {
    if (typeof navigator === 'undefined') return 'Windows'
    const platform = navigator.userAgent.toLowerCase()
    if (platform.includes('mac')) return 'macOS'
    return 'Windows'
  })
  const [docsTab, setDocsTab] = useState('endpoints')
  const { status, loading } = useStatus()
  const { data: latestDownloads } = useQuery({
    queryKey: ['homepage-downloads'],
    queryFn: getHomepageDownloads,
    staleTime: 60 * 60 * 1000,
    enabled:
      page === 'downloads' &&
      parseHomePageStyle(status?.home_page_style_config).style === 'simple',
  })
  const config = parseHomePageStyle(status?.home_page_style_config)
  if (loading && !status) return <p className='p-8'>{t('Loading...')}</p>
  if (config.style !== 'simple') return <NotFoundError />
  const configuredApi = safeHomePageUrl(config.apiBase)
  let api: string | undefined
  if (configuredApi) {
    const parsedApi = new URL(configuredApi)
    parsedApi.search = ''
    parsedApi.hash = ''
    parsedApi.pathname = parsedApi.pathname
      .replace(/\/+$/, '')
      .replace(/\/v1(?:beta)?$/i, '')
    api = parsedApi.href.replace(/\/+$/, '')
  }
  const base = api ? `${api}/v1` : undefined
  const curl = base
    ? `curl '${base.replaceAll("'", '%27')}/chat/completions' \\
  -H "Authorization: Bearer $API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"YOUR_MODEL_ID","messages":[{"role":"user","content":"Hello"}]}'`
    : ''
  const python = base
    ? `import os
from openai import OpenAI

client = OpenAI(api_key=os.environ["API_KEY"], base_url=${JSON.stringify(base)})
response = client.chat.completions.create(
    model="YOUR_MODEL_ID",
    messages=[{"role": "user", "content": "Hello"}],
)
print(response.choices[0].message.content)`
    : ''
  const steps = [
    {
      shortTitle: t('Register'),
      eyebrow: t('Create your account'),
      title: t('Create an account and sign in'),
      text: t('Register or sign in using the methods enabled by this site.'),
      details: [
        t(
          'Use an email address or another sign-in method enabled by the site.'
        ),
        t(
          'If you already have an account, sign in and continue to the next step.'
        ),
      ],
      href: accountHref,
      action: isAuthenticated ? t('Go to Dashboard') : t('Open sign-in page'),
    },
    {
      shortTitle: t('Add credit'),
      eyebrow: t('Account balance'),
      title: t('Add funds if needed'),
      text: t(
        'Check your balance and available payment methods in your wallet. Pricing and payment options depend on this site.'
      ),
      details: [
        t(
          'Review the available plans and model prices before using the service.'
        ),
        t(
          'Payment methods and minimum amounts are configured by the site administrator.'
        ),
      ],
      href: '/wallet',
      action: t('Open wallet'),
    },
    {
      shortTitle: t('Create key'),
      eyebrow: t('API credentials'),
      title: t('Create an API key'),
      text: t(
        'Create a key in the console, choose an appropriate group and model permissions, and keep the key private.'
      ),
      details: [
        t('Copy the key when it is created and store it securely.'),
        t(
          'Do not paste API keys into public code, screenshots, or repositories.'
        ),
      ],
      href: '/keys',
      action: t('Open API keys'),
    },
    {
      shortTitle: t('Connect client'),
      eyebrow: t('Start using models'),
      title: t('Install and configure a client'),
      text: t(
        'Download a client from its official source. In its provider settings, enter the API address and your key, then select an available model.'
      ),
      details: [
        t('Use the API base URL shown in the developer guide for this site.'),
        t('Choose an available model and send a small test request.'),
      ],
      href: '/client-downloads',
      action: t('Browse downloads'),
    },
  ]
  const downloads = [
    {
      id: 'ponyofish',
      name: 'BrandHelper',
      packages: [],
      description: t(
        'A helper tool for configuring supported AI clients and managing updates.'
      ),
      url: 'https://github.com/kalisam2015/ponyofish/releases',
    },
    {
      id: 'claude',
      name: 'Claude',
      description: t(
        'Offline installer that needs no proxy. Set up BrandHelper before you open Claude for the first time, or Claude shows a region restriction.'
      ),
      url: 'https://claude.com/download',
      packages: [
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://claude.ai/api/desktop/win32/x64/offline/latest/redirect',
        },
        {
          id: 'windows-arm64',
          label: 'Windows ARM64',
          url: 'https://claude.ai/api/desktop/win32/arm64/offline/latest/redirect',
        },
        {
          id: 'macos',
          label: 'macOS',
          url: 'https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect',
        },
      ],
    },
    {
      id: 'codex',
      name: 'Codex',
      description: t(
        'Set up BrandHelper before you open Codex, so it uses this site instead of asking you to sign in to an OpenAI account.'
      ),
      url: 'https://openai.com/codex/',
      packages: [
        {
          id: 'macos-arm64',
          label: 'macOS Apple Silicon',
          url: 'https://persistent.oaistatic.com/codex-app-prod/Codex.dmg',
        },
        {
          id: 'windows-x64',
          label: 'Windows x64',
          url: 'https://get.microsoft.com/installer/download/9PLM9XGG6VKS',
        },
      ],
    },
    {
      id: 'antigravity',
      name: 'Antigravity',
      packages: [],
      description: t(
        'Visit the official Antigravity download page and choose your system.'
      ),
      url: 'https://antigravity.google/download/',
    },
  ]
  const selectedStep = steps[Number(guideStep)] ?? steps[0]
  const activeDownload =
    downloads.find((item) => item.id === downloadProduct) ?? downloads[0]
  const matchesPlatform = (label: string) => {
    const normalizedLabel = label.toLowerCase()
    if (downloadPlatform === 'macOS') {
      return (
        normalizedLabel.includes('macos') || normalizedLabel.includes('darwin')
      )
    }
    return normalizedLabel.includes(downloadPlatform.toLowerCase())
  }
  const pageWidths = {
    downloads: 'max-w-[640px]',
    docs: 'max-w-[760px]',
    guide: 'max-w-[720px]',
  }
  const downloadItems = [downloads[0], activeDownload]
  // CC Switch writes the third-party provider settings, so Claude skips the
  // region check and Codex skips the OpenAI sign-in on their first launch.
  // Most sites serve the API from the same origin, so the setup steps fall
  // back to it when no public API address is configured.
  const setupApi = api ?? window.location.origin
  const clientSetups = {
    claude: {
      app: 'Claude Desktop',
      address: setupApi,
      steps: [
        t(
          'Choose Direct as the access mode, save, then click the Enable button (▶) next to it in the list until it shows In use.'
        ),
        t('Install the Claude offline installer, then open Claude.'),
        t(
          'If Claude was opened before and showed a region restriction, quit it completely and open it again.'
        ),
      ],
    },
    codex: {
      app: 'Codex',
      address: `${setupApi}/v1`,
      steps: [
        t(
          'Save, then click the Enable button (▶) next to it in the list until it shows In use.'
        ),
        t('Install and open Codex.'),
        t(
          'If Codex still asks you to sign in to an OpenAI account, quit it completely and open it again.'
        ),
      ],
    },
  }
  const apiEndpoints = base
    ? [
        { title: 'OpenAI-compatible API', value: base },
        { title: 'Anthropic-compatible API', value: api ?? '' },
        { title: 'Gemini-compatible API', value: `${api}/v1beta` },
      ].filter((item) => item.value)
    : []
  const agentConfig = base
    ? `export OPENAI_BASE_URL='${base.replaceAll("'", '%27')}'
export OPENAI_API_KEY='YOUR_API_KEY'`
    : ''

  return (
    <SimplePublicLayout>
      <main className='min-h-[calc(100svh-5rem)] bg-[#f4f1e9] px-4 pt-28 pb-16 text-[#191919] dark:bg-[#1c1b19] dark:text-[#f5f2ec]'>
        <div className={`mx-auto ${pageWidths[page]}`}>
          <section className={`${cardClass} px-4 py-7 sm:px-9 sm:py-10`}>
            <header className='text-center'>
              <h1 className='text-2xl font-bold tracking-tight sm:text-3xl'>
                {
                  {
                    guide: t('Four steps to connect your AI client'),
                    downloads: t('Client downloads'),
                    docs: t('API developer guide'),
                  }[page]
                }
              </h1>
              {page === 'docs' && (
                <p className='mx-auto mt-3 max-w-2xl text-sm leading-6 text-[#6f685e] dark:text-[#cbc3b6]'>
                  {t('Want to chat with a desktop app?')}{' '}
                  <Link to='/getting-started' className={accentClass}>
                    {t('Open the four-step guide')}
                    <ArrowRight
                      aria-hidden='true'
                      strokeWidth={2.25}
                      className='ml-1 inline size-4 align-[-3px]'
                    />
                  </Link>
                </p>
              )}
              {page === 'guide' && (
                <p className='mt-3 text-sm leading-6 text-[#6f685e] dark:text-[#cbc3b6]'>
                  {t(
                    'Usage is billed according to your account and model settings.'
                  )}{' '}
                  ·{' '}
                  <Link
                    to={isAuthenticated ? '/dashboard' : '/sign-up'}
                    className='underline'
                  >
                    {isAuthenticated
                      ? t('Go to Dashboard')
                      : t('Create an account')}
                  </Link>{' '}
                  ·{' '}
                  <Link to='/pricing' className='underline'>
                    {t('View models')}
                  </Link>
                </p>
              )}
            </header>

            {page === 'guide' && (
              <div className='mt-6'>
                <Tabs
                  value={guideTab}
                  onValueChange={(value) => setGuideTab(String(value))}
                >
                  <TabsList className={`${tabListClass} grid-cols-2`}>
                    <TabsTrigger value='steps' className={tabTriggerClass}>
                      {t('Four-step guide')}
                    </TabsTrigger>
                    <TabsTrigger
                      value='troubleshooting'
                      className={tabTriggerClass}
                    >
                      {t('Troubleshooting')}
                    </TabsTrigger>
                  </TabsList>
                  <TabsContent value='troubleshooting' className='mt-5'>
                    <SimpleGuideDetails />
                  </TabsContent>
                  <TabsContent value='steps' className='mt-5'>
                    <Tabs
                      value={guideStep}
                      onValueChange={(value) => setGuideStep(String(value))}
                    >
                      <TabsList className='grid h-auto w-full grid-cols-4 gap-2 rounded-none bg-transparent p-0 group-data-horizontal/tabs:h-auto'>
                        {steps.map((step, index) => (
                          <TabsTrigger
                            key={step.href}
                            value={String(index)}
                            className='min-h-10 rounded-lg border border-[#e7dfd1] bg-[#f4f1e9] px-1 text-[11px] data-active:border-[#c75f3e] data-active:bg-[#f9ede8] data-active:text-[#b94e2d] sm:text-sm dark:border-[#494339] dark:bg-[#242320] dark:data-active:bg-[#493025] dark:data-active:text-[#f9b79c]'
                          >
                            <span className='mr-1 inline-flex size-5 items-center justify-center rounded-full bg-[#ded9ce] text-[10px] dark:bg-[#494339]'>
                              {index + 1}
                            </span>
                            {step.shortTitle}
                          </TabsTrigger>
                        ))}
                      </TabsList>
                      <TabsContent
                        value={guideStep}
                        className='mt-5 border-t border-[#e7dfd1] pt-5 dark:border-[#494339]'
                      >
                        <div className='flex flex-col justify-between gap-4 sm:flex-row sm:items-start'>
                          <div>
                            <p
                              className={`text-xs font-semibold ${accentClass}`}
                            >
                              {t('Step {{number}}', {
                                number: Number(guideStep) + 1,
                              })}{' '}
                              · {selectedStep.eyebrow}
                            </p>
                            <h2 className='mt-2 text-xl font-bold'>
                              {selectedStep.title}
                            </h2>
                            <p className='mt-2 max-w-xl text-sm leading-6 text-[#5f5a52] dark:text-[#cbc3b6]'>
                              {selectedStep.text}
                            </p>
                          </div>
                          {/* The account step keeps its sign-in and sign-up
                              actions in the details card below. */}
                          {guideStep !== '0' && (
                            <Button
                              className='shrink-0 rounded-xl bg-[#c75f3e] text-white hover:bg-[#a94b2d]'
                              render={
                                <Link
                                  to={selectedStep.href}
                                  target='_blank'
                                  rel='noopener noreferrer'
                                />
                              }
                            >
                              {selectedStep.action}
                              <ArrowUpRight
                                aria-hidden='true'
                                data-icon='inline-end'
                                strokeWidth={2.25}
                              />
                            </Button>
                          )}
                        </div>
                        <SimpleGuideDetails
                          step={Number(guideStep)}
                          siteName={status?.system_name || 'New API'}
                          apiBase={base}
                        />
                        <Accordion className='mt-5 rounded-xl border border-[#e7dfd1] px-4 dark:border-[#494339]'>
                          <AccordionItem value='tips'>
                            <AccordionTrigger>
                              {t('Helpful tips')}
                            </AccordionTrigger>
                            <AccordionContent>
                              <ul className='list-disc space-y-2 pl-5 text-sm leading-6'>
                                {selectedStep.details.map((detail) => (
                                  <li key={detail}>{detail}</li>
                                ))}
                              </ul>
                            </AccordionContent>
                          </AccordionItem>
                        </Accordion>
                        <div className='mt-4 flex flex-wrap justify-between gap-3 border-t border-[#e7dfd1] pt-4 dark:border-[#494339]'>
                          {Number(guideStep) > 0 ? (
                            <Button
                              variant='outline'
                              onClick={() =>
                                setGuideStep(String(Number(guideStep) - 1))
                              }
                            >
                              <ArrowLeft
                                aria-hidden='true'
                                data-icon='inline-start'
                                strokeWidth={2.25}
                              />
                              {t('Previous step')}
                            </Button>
                          ) : (
                            <Button
                              variant='outline'
                              onClick={() => setGuideStep('3')}
                            >
                              {t(
                                'Already have an account? Connect your client'
                              )}
                            </Button>
                          )}
                          {Number(guideStep) < steps.length - 1 ? (
                            <Button
                              className='rounded-xl bg-[#191919] text-white hover:bg-black dark:bg-[#f5f2ec] dark:text-[#191919]'
                              onClick={() =>
                                setGuideStep(String(Number(guideStep) + 1))
                              }
                            >
                              {t('Next step')}
                              <ArrowRight
                                aria-hidden='true'
                                data-icon='inline-end'
                                strokeWidth={2.25}
                              />
                            </Button>
                          ) : (
                            <Button
                              className='rounded-xl bg-[#191919] text-white hover:bg-black dark:bg-[#f5f2ec] dark:text-[#191919]'
                              render={
                                <Link
                                  to='/client-downloads'
                                  target='_blank'
                                  rel='noopener noreferrer'
                                />
                              }
                            >
                              {t('Choose a client')}
                              <ArrowRight
                                aria-hidden='true'
                                data-icon='inline-end'
                                strokeWidth={2.25}
                              />
                            </Button>
                          )}
                        </div>
                      </TabsContent>
                    </Tabs>
                  </TabsContent>
                </Tabs>
              </div>
            )}

            {page === 'downloads' && (
              <div className='mt-5'>
                <div className='mb-4 flex flex-wrap items-center justify-center gap-2 text-sm'>
                  <span className='text-[#6f685e] dark:text-[#cbc3b6]'>
                    {t('Detected system')} ·{' '}
                    <strong className='text-emerald-700 dark:text-emerald-400'>
                      {downloadPlatform}
                    </strong>
                  </span>
                  <Select
                    value={downloadPlatform}
                    onValueChange={(value) => {
                      if (value) setDownloadPlatform(value)
                    }}
                    items={['Windows', 'macOS'].map((value) => ({
                      value,
                      label: value,
                    }))}
                  >
                    <SelectTrigger
                      aria-label={t('Choose operating system')}
                      className='h-7 w-auto border-[#e7dfd1] bg-[#fbfaf7] px-2 text-xs dark:border-[#494339] dark:bg-[#292723]'
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {['Windows', 'macOS'].map((platform) => (
                        <SelectItem key={platform} value={platform}>
                          {platform}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <Tabs
                  value={downloadProduct}
                  onValueChange={(value) => setDownloadProduct(String(value))}
                >
                  <TabsList className='grid h-auto w-full grid-cols-3 gap-2 bg-transparent p-0 group-data-horizontal/tabs:h-auto'>
                    {downloads
                      .filter((item) => item.id !== 'ponyofish')
                      .map((item) => (
                        <TabsTrigger
                          key={item.id}
                          value={item.id}
                          className='min-h-10 rounded-lg border border-[#e7dfd1] bg-[#f4f1e9] text-sm data-active:border-[#c75f3e] data-active:bg-[#f9ede8] data-active:text-[#b94e2d] dark:border-[#494339] dark:bg-[#242320] dark:data-active:bg-[#493025]'
                        >
                          {item.name}
                        </TabsTrigger>
                      ))}
                  </TabsList>
                  <TabsContent
                    value={downloadProduct}
                    className='mt-3 space-y-3'
                  >
                    {downloadItems.map((item) => {
                      let packages = item.packages
                      if (item.id === 'ponyofish') {
                        const fetched = latestDownloads?.ponyofish ?? []
                        if (fetched.length > 0) {
                          packages = fetched
                        } else if (config.downloadMode === 'proxy') {
                          packages = [
                            {
                              id: 'windows-x64',
                              label: 'Windows x64',
                              url: item.url,
                            },
                          ]
                        } else {
                          packages = []
                        }
                      }
                      if (item.id === 'antigravity') {
                        const fetched = latestDownloads?.antigravity ?? []
                        if (fetched.length > 0) {
                          packages = fetched
                        } else if (config.downloadMode === 'proxy') {
                          packages = [
                            {
                              id: 'windows-x64',
                              label: 'Windows x64',
                              url: item.url,
                            },
                            {
                              id: 'windows-arm',
                              label: 'Windows ARM64',
                              url: item.url,
                            },
                            {
                              id: 'darwin-arm',
                              label: 'macOS Apple Silicon',
                              url: item.url,
                            },
                            {
                              id: 'darwin-x64',
                              label: 'macOS Intel',
                              url: item.url,
                            },
                          ]
                        } else {
                          packages = []
                        }
                      }
                      const setup =
                        item.id === 'claude' || item.id === 'codex'
                          ? clientSetups[item.id]
                          : undefined
                      // Most users run x64, so it goes first; ARM64 follows.
                      const matchedPackages = packages
                        .filter((entry) => matchesPlatform(entry.label))
                        .sort(
                          (a, b) =>
                            Number(/arm64/i.test(a.label)) -
                            Number(/arm64/i.test(b.label))
                        )
                      return (
                        <section
                          key={item.id}
                          className='flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-[#e7dfd1] bg-[#f4f1e9] p-4 dark:border-[#494339] dark:bg-[#242320]'
                        >
                          <div className='min-w-0 flex-1 basis-52'>
                            <p
                              className={`text-xs font-semibold ${accentClass}`}
                            >
                              {t('Step {{number}}', {
                                number: item.id === 'ponyofish' ? 1 : 2,
                              })}{' '}
                              ·{' '}
                              {item.id === 'ponyofish'
                                ? t('Connection manager')
                                : t('AI client')}
                            </p>
                            <h2 className='mt-1 text-lg font-bold'>
                              {item.id === 'ponyofish'
                                ? item.name
                                : t('{{name}} Desktop', { name: item.name })}
                            </h2>
                            <p className='mt-1 text-sm text-[#6f685e] dark:text-[#cbc3b6]'>
                              {item.description}
                            </p>
                            {setup && (
                              <Accordion className='mt-3 rounded-xl border border-[#e7dfd1] px-3 dark:border-[#494339]'>
                                <AccordionItem value='setup'>
                                  <AccordionTrigger className='text-sm'>
                                    {t('Setup steps for {{app}}', {
                                      app: item.name,
                                    })}
                                  </AccordionTrigger>
                                  <AccordionContent>
                                    <ol className='list-decimal space-y-1 pl-5 text-sm leading-6 text-[#5f5a52] dark:text-[#cbc3b6]'>
                                      <li>
                                        {t(
                                          'Open BrandHelper, choose {{app}}, and fill in an API key created in the console and the request address below.',
                                          { app: setup.app }
                                        )}
                                      </li>
                                      <li>
                                        {t(
                                          'Choose Custom configuration, enter any name, and fill in an API key created in the console and the request address below.'
                                        )}
                                        {setup.address && (
                                          <span className='mt-1 flex flex-wrap items-center gap-2'>
                                            <code
                                              className={`text-xs break-all ${accentClass}`}
                                            >
                                              {setup.address}
                                            </code>
                                            <CopyButton
                                              value={setup.address}
                                              size='sm'
                                              variant='outline'
                                              className='rounded-md border-[#eabda8] text-[#b94e2d] dark:text-[#f29d7c]'
                                            >
                                              {t('Copy address')}
                                            </CopyButton>
                                          </span>
                                        )}
                                      </li>
                                      {setup.steps.map((step) => (
                                        <li key={step}>{step}</li>
                                      ))}
                                    </ol>
                                  </AccordionContent>
                                </AccordionItem>
                              </Accordion>
                            )}
                          </div>
                          {matchedPackages.length > 0 ? (
                            <div className='flex flex-wrap gap-2'>
                              {matchedPackages.map((entry) => {
                                const href =
                                  config.downloadMode === 'proxy'
                                    ? `/api/home/downloads/file?provider=${encodeURIComponent(item.id)}&id=${encodeURIComponent(entry.id)}`
                                    : entry.url
                                return (
                                  <Button
                                    key={entry.label}
                                    className='rounded-xl bg-[#c75f3e] text-white hover:bg-[#a94b2d]'
                                    render={<a href={href} />}
                                  >
                                    {t('Download')} · {entry.label}
                                    <Download
                                      aria-hidden='true'
                                      data-icon='inline-end'
                                      strokeWidth={2.25}
                                    />
                                  </Button>
                                )
                              })}
                            </div>
                          ) : (
                            <Button
                              variant='outline'
                              render={
                                <a
                                  href={item.url}
                                  target='_blank'
                                  rel='noopener noreferrer'
                                />
                              }
                            >
                              {t('Official download')}
                              <ArrowUpRight
                                aria-hidden='true'
                                data-icon='inline-end'
                                strokeWidth={2.25}
                              />
                            </Button>
                          )}
                        </section>
                      )
                    })}
                    <p className='pt-1 text-xs leading-5 text-[#6f685e] dark:text-[#cbc3b6]'>
                      {t(
                        'Downloads are provided by the software publishers. Availability and supported systems may vary.'
                      )}
                    </p>
                  </TabsContent>
                </Tabs>
              </div>
            )}

            {page === 'docs' && (
              <div className='mt-5'>
                <Tabs
                  value={docsTab}
                  onValueChange={(value) => setDocsTab(String(value))}
                >
                  <TabsList className='grid h-auto w-full grid-cols-2 gap-1 rounded-xl bg-[#efede5] p-1 group-data-horizontal/tabs:h-auto sm:grid-cols-4 dark:bg-[#1c1b19]'>
                    {[
                      ['endpoints', t('API endpoints')],
                      ['curl', t('cURL & SDK')],
                      ['agent', t('Agent configuration')],
                      ['status', t('Status code reference')],
                    ].map(([value, label]) => (
                      <TabsTrigger
                        key={value}
                        value={value}
                        className={tabTriggerClass}
                      >
                        {label}
                      </TabsTrigger>
                    ))}
                  </TabsList>
                  <TabsContent value={docsTab} className='mt-5'>
                    {docsTab === 'endpoints' && (
                      <>
                        <h2 className='text-lg font-bold'>
                          {t('Protocols and base URLs')}
                        </h2>
                        <p className='mt-2 text-sm leading-6 text-[#5f5a52] dark:text-[#cbc3b6]'>
                          <Link to='/keys' className={accentClass}>
                            {t('Create an API key')}
                          </Link>{' '}
                          {t(
                            'and choose a model available to your account. The endpoints below use this site’s configured address.'
                          )}
                        </p>
                        {base ? (
                          <div className='mt-4 grid gap-3 sm:grid-cols-3'>
                            {apiEndpoints.map((endpoint) => (
                              <section
                                key={endpoint.title}
                                className='rounded-2xl border border-[#e7dfd1] bg-[#f4f1e9] p-4 dark:border-[#494339] dark:bg-[#242320]'
                              >
                                <h3 className='text-sm font-semibold'>
                                  {t(endpoint.title)}
                                </h3>
                                <code
                                  className={`mt-2 block text-xs break-all ${accentClass}`}
                                >
                                  {endpoint.value}
                                </code>
                                <CopyButton
                                  value={endpoint.value}
                                  size='sm'
                                  variant='outline'
                                  className='mt-3 rounded-md border-[#eabda8] text-[#b94e2d] dark:text-[#f29d7c]'
                                >
                                  {t('Copy address')}
                                </CopyButton>
                              </section>
                            ))}
                          </div>
                        ) : (
                          <p className='mt-4 text-sm'>
                            {t(
                              'The site administrator has not configured the public API address yet.'
                            )}
                          </p>
                        )}
                        <div className='mt-5 space-y-3'>
                          {(base
                            ? [
                                [
                                  'Chat Completions',
                                  `${base}/chat/completions`,
                                ],
                                ['OpenAI Responses', `${base}/responses`],
                                ['Anthropic Messages', `${api}/v1/messages`],
                              ]
                            : []
                          ).map(([name, url]) => (
                            <div
                              key={name}
                              className='flex flex-wrap items-center gap-2 text-sm'
                            >
                              <span>• {name}</span>
                              <code className='max-w-full rounded bg-[#efede5] px-2 py-1 text-xs break-all dark:bg-[#1c1b19]'>
                                POST {url}
                              </code>
                              <CopyButton
                                value={url}
                                size='sm'
                                variant='outline'
                                className='rounded-md border-[#eabda8] text-[#b94e2d] dark:text-[#f29d7c]'
                              >
                                {t('Copy address')}
                              </CopyButton>
                            </div>
                          ))}
                        </div>
                      </>
                    )}
                    {docsTab === 'curl' &&
                      (base ? (
                        <div className='space-y-4'>
                          {[
                            [t('cURL example'), curl],
                            [t('Python SDK example'), python],
                          ].map(([title, code]) => (
                            <section
                              key={title}
                              className='rounded-xl border border-[#e7dfd1] bg-[#f4f1e9] p-4 dark:border-[#494339] dark:bg-[#242320]'
                            >
                              <div className='flex items-center justify-between gap-3'>
                                <h2 className='font-semibold'>{title}</h2>
                                <CopyButton value={code} />
                              </div>
                              <pre className='mt-3 overflow-auto rounded-lg bg-[#fbfaf7] p-3 text-xs leading-6 dark:bg-[#1c1b19]'>
                                <code>{code}</code>
                              </pre>
                            </section>
                          ))}
                        </div>
                      ) : (
                        <p className='text-sm'>
                          {t(
                            'The site administrator has not configured the public API address yet.'
                          )}
                        </p>
                      ))}
                    {docsTab === 'agent' && (
                      <section className='rounded-xl border border-[#e7dfd1] bg-[#f4f1e9] p-4 dark:border-[#494339] dark:bg-[#242320]'>
                        <h2 className='font-semibold'>
                          {t('OpenAI-compatible environment variables')}
                        </h2>
                        <p className='mt-2 text-sm leading-6 text-[#5f5a52] dark:text-[#cbc3b6]'>
                          {t(
                            'Set the base URL, API key, and model in your client. Keep credentials in environment variables and never commit them to a repository.'
                          )}
                        </p>
                        {base && (
                          <pre className='mt-4 overflow-auto rounded-lg bg-[#fbfaf7] p-4 text-xs leading-6 dark:bg-[#1c1b19]'>
                            <code>{agentConfig}</code>
                          </pre>
                        )}
                        {base && (
                          <div className='mt-2'>
                            <CopyButton value={agentConfig} />
                          </div>
                        )}
                      </section>
                    )}
                    {docsTab === 'status' && (
                      <section className='overflow-hidden rounded-xl border border-[#e7dfd1] dark:border-[#494339]'>
                        <div className='grid grid-cols-[90px_1fr] gap-3 bg-[#f4f1e9] px-4 py-3 text-xs font-semibold dark:bg-[#242320]'>
                          <span>{t('Status code')}</span>
                          <span>{t('Meaning and next step')}</span>
                        </div>
                        {[
                          [
                            '400',
                            t(
                              'The request is invalid. Check the endpoint and request parameters.'
                            ),
                          ],
                          [
                            '401',
                            t('The API key is missing, invalid, or expired.'),
                          ],
                          [
                            '403',
                            t(
                              'The account or API key does not have permission for this model.'
                            ),
                          ],
                          [
                            '429',
                            t(
                              'Rate limit or available balance reached. Check your account usage.'
                            ),
                          ],
                          [
                            '500',
                            t(
                              'The service encountered an error. Retry later or contact the site administrator.'
                            ),
                          ],
                        ].map(([code, meaning]) => (
                          <div
                            key={code}
                            className='grid grid-cols-[90px_1fr] gap-3 border-t border-[#e7dfd1] px-4 py-3 text-sm dark:border-[#494339]'
                          >
                            <code className={accentClass}>{code}</code>
                            <span>{meaning}</span>
                          </div>
                        ))}
                      </section>
                    )}
                  </TabsContent>
                </Tabs>
              </div>
            )}
          </section>
        </div>
      </main>
    </SimplePublicLayout>
  )
}
