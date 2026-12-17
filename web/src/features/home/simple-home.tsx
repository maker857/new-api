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
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'

import { SimplePublicLayout } from './simple-public-layout'
import {
  safeHomepageActionTarget,
  safeHomePageUrl,
  type HomePageStyleConfig,
} from './style-config'

export function SimpleHome({ config }: { config: HomePageStyleConfig }) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const siteName = status?.system_name || 'New API'
  const api = safeHomePageUrl(config.apiBase)
  const tutorialTarget =
    safeHomepageActionTarget(config.tutorialUrl) ?? '/getting-started'
  const downloadTarget =
    safeHomepageActionTarget(config.downloadUrl) ?? '/client-downloads'
  const cards = [
    [config.card1Title, config.card1Text, 'first'],
    [config.card2Title, config.card2Text, 'second'],
    [config.card3Title, config.card3Text, 'third'],
  ].filter(([title, text]) => title || text)

  return (
    <SimplePublicLayout showFooter={false}>
      <main className='min-h-svh bg-[#f4f1e9] px-4 pt-24 pb-8 text-[#191919] dark:bg-[#1c1b19] dark:text-[#f5f2ec]'>
        <div className='mx-auto max-w-4xl'>
          <section className='rounded-[26px] border border-[#e7dfd1] bg-[#fbfaf7] px-6 py-14 text-center shadow-sm sm:px-12 dark:border-[#494339] dark:bg-[#292723]'>
            <span className='inline-block rounded-full border border-[#eabda8] bg-[#f9ede8] px-4 py-1 text-sm font-semibold text-[#b94e2d] dark:bg-[#493025] dark:text-[#f9b79c]'>
              {siteName}
            </span>
            <h1 className='mt-6 text-4xl font-bold tracking-tight sm:text-5xl'>
              {config.title || t('One key for AI')}{' '}
              <span className='text-[#c75f3e] dark:text-[#f29d7c]'>
                {config.highlight || t('Connect to leading models')}
              </span>
            </h1>
            <p className='mx-auto mt-5 max-w-2xl text-base leading-7 whitespace-pre-line text-[#5f5a52] sm:text-lg dark:text-[#cbc3b6]'>
              {config.description ||
                t(
                  'Connect your applications to AI models through one unified API.'
                )}
            </p>
            <div className='mt-8 flex flex-wrap justify-center gap-3'>
              <Button
                className='h-12 rounded-xl bg-[#c75f3e] px-5 text-white hover:bg-[#a94b2d]'
                render={
                  tutorialTarget === '/getting-started' ? (
                    <Link to='/getting-started' />
                  ) : (
                    <a
                      href={tutorialTarget}
                      target={
                        tutorialTarget.startsWith('/') ? undefined : '_blank'
                      }
                      rel='noreferrer'
                    />
                  )
                }
              >
                {t('Getting started guide')}
                <ArrowRight
                  aria-hidden='true'
                  data-icon='inline-end'
                  strokeWidth={2.25}
                />
              </Button>
              <Button
                className='h-12 rounded-xl'
                variant='outline'
                render={
                  downloadTarget === '/client-downloads' ? (
                    <Link to='/client-downloads' />
                  ) : (
                    <a
                      href={downloadTarget}
                      target={
                        downloadTarget.startsWith('/') ? undefined : '_blank'
                      }
                      rel='noreferrer'
                    />
                  )
                }
              >
                {t('Software download')}
              </Button>
              <Button
                className='h-12 rounded-xl'
                variant='outline'
                render={<Link to='/developer-guide' />}
              >
                {t('Developer documentation')}
              </Button>
              <Button
                className='h-12 rounded-xl'
                variant='outline'
                render={<Link to='/dashboard' />}
              >
                {t('Go to Dashboard')}
              </Button>
            </div>{' '}
            {api && (
              <div className='mx-auto mt-6 inline-flex max-w-full items-center gap-2 rounded-xl border border-[#e7dfd1] bg-[#f4f1e9] px-3 text-sm dark:border-[#494339] dark:bg-[#1c1b19]'>
                <span className='font-semibold text-[#786f62] dark:text-[#c7bca9]'>
                  API BASE
                </span>
                <span className='min-w-0 overflow-hidden font-mono text-ellipsis'>
                  {api}
                </span>
                <CopyButton value={api} />
              </div>
            )}
          </section>
          {cards.length > 0 && (
            <div className='mt-5 grid gap-4 md:grid-cols-3'>
              {cards.map(([title, text, id], index) => (
                <section
                  key={id}
                  className='rounded-[20px] border border-[#e7dfd1] bg-[#fbfaf7] p-6 dark:border-[#494339] dark:bg-[#292723]'
                >
                  <span className='text-xs font-bold text-[#b94e2d] dark:text-[#f29d7c]'>
                    {String(index + 1).padStart(2, '0')}
                  </span>
                  <h2 className='mt-2 text-lg font-semibold'>{t(title)}</h2>
                  <p className='mt-2 text-sm leading-6 whitespace-pre-line text-[#6f685e] dark:text-[#cbc3b6]'>
                    {t(text)}
                  </p>
                </section>
              ))}
            </div>
          )}
        </div>
      </main>
    </SimplePublicLayout>
  )
}
