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
import { ArrowRight, Check, KeyRound, Wallet } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { useAuthStore } from '@/stores/auth-store'

export function SimpleGuideDetails({
  step,
  siteName,
  apiBase,
}: {
  step?: number
  siteName?: string
  apiBase?: string
}) {
  const { t } = useTranslation()
  const isAuthenticated = useAuthStore((s) => Boolean(s.auth.user))
  if (step === undefined) {
    return (
      <Accordion className='space-y-3'>
        {[
          [
            t('Cannot sign in?'),
            t(
              'Check the sign-in methods enabled by this site. If verification is required, check your spam folder or contact the site administrator.'
            ),
          ],
          [
            t('The client cannot connect?'),
            t(
              'Check the API address, API key, model access, and available balance. Use the developer guide to compare your configuration.'
            ),
          ],
          [
            t('The download is unavailable?'),
            t(
              'Try the official download page for your operating system. New releases may not support every system or architecture.'
            ),
          ],
        ].map(([title, text]) => (
          <AccordionItem
            key={title}
            value={title}
            className='rounded-xl border border-[#e7dfd1] px-4 dark:border-[#494339]'
          >
            <AccordionTrigger>{title}</AccordionTrigger>
            <AccordionContent>
              <p className='text-sm leading-7'>{text}</p>
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
    )
  }

  const labels = [
    t('Create your account'),
    t('Account balance'),
    t('Create an API key'),
    t('Connect your client'),
  ]
  const routes = [
    isAuthenticated ? '/dashboard' : '/sign-in',
    '/wallet',
    '/keys',
    '/developer-guide',
  ] as const
  const titles = [
    isAuthenticated ? t('Go to Dashboard') : t('Open sign-in page'),
    t('Open wallet'),
    t('Create an API key'),
    t('Developer documentation'),
  ]
  const hints = [
    t('Register or sign in using the methods enabled by this site.'),
    t(
      'Payment methods and minimum amounts are configured by the site administrator.'
    ),
    t(
      'Keep your API key private. Do not share it or include it in screenshots.'
    ),
    t('Use the API base URL shown in the developer guide for this site.'),
  ]
  const fieldClass =
    'rounded-md border border-[#e9e7e2] bg-white px-2.5 py-2 text-[10px] text-[#77736c] dark:border-[#494339] dark:bg-[#292723] dark:text-[#cbc3b6]'
  const mockButtonClass =
    'rounded-md bg-[#42a5e8] px-3 py-1.5 text-center text-[10px] font-semibold text-white'
  return (
    <div className='mt-5 grid items-start gap-3 sm:grid-cols-2'>
      <div
        className='grid gap-3 min-[520px]:grid-cols-2'
        aria-label={labels[step]}
      >
        {step === 0 && (
          <>
            <figure className='overflow-hidden rounded-lg border border-[#e7dfd1] bg-white p-3 dark:border-[#494339] dark:bg-[#242320]'>
              <div className='mx-auto mb-3 flex max-w-40 rounded-full bg-[#f4f1e9] p-0.5 text-[9px]'>
                <span className='flex-1 rounded-full bg-white py-1 text-center font-semibold shadow-sm dark:bg-[#34312c]'>
                  {t('Register')}
                </span>
                <span className='flex-1 py-1 text-center text-[#77736c]'>
                  {t('Login')}
                </span>
              </div>
              <div className='space-y-2 text-[9px]'>
                <p className='font-semibold'>{siteName}</p>
                <label className='block space-y-1'>
                  <span>{t('Email')}</span>
                  <div className={fieldClass}>{t('Email or phone')}</div>
                </label>
                <label className='block space-y-1'>
                  <span>{t('Password')}</span>
                  <div className={fieldClass}>••••••••</div>
                </label>
                <div className={mockButtonClass}>{t('Create account')}</div>
              </div>
              <figcaption className='mt-2 text-center text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
                {t('Register')}
              </figcaption>
            </figure>
            <figure className='overflow-hidden rounded-lg border border-[#eabda8] bg-white p-3 dark:border-[#80543e] dark:bg-[#242320]'>
              <p className='mb-3 text-[10px] font-semibold'>{t('Login')}</p>
              <div className='space-y-2 text-[9px]'>
                <label className='block space-y-1'>
                  <span>{t('Email or phone')}</span>
                  <div className={fieldClass}>{t('Email or phone')}</div>
                </label>
                <label className='block space-y-1'>
                  <span>{t('Password')}</span>
                  <div className={fieldClass}>••••••••</div>
                </label>
                <div className={mockButtonClass}>{t('Login')}</div>
              </div>
              <figcaption className='mt-2 text-center text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
                {t('Sign in')}
              </figcaption>
            </figure>
          </>
        )}
        {step === 1 && (
          <figure className='col-span-full rounded-lg border border-[#e7dfd1] bg-white p-4 dark:border-[#494339] dark:bg-[#242320]'>
            <div className='flex items-center justify-between gap-3'>
              <div>
                <p className='text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
                  {siteName}
                </p>
                <p className='mt-1 text-sm font-semibold'>
                  {t('Account balance')}
                </p>
              </div>
              <span className='flex size-9 items-center justify-center rounded-full bg-[#f9ede8] text-[#c75f3e] dark:bg-[#493025] dark:text-[#f29d7c]'>
                <Wallet aria-hidden='true' className='size-4' />
              </span>
            </div>
            <div className='mt-4 grid grid-cols-2 gap-2'>
              <div className='rounded-md bg-[#f4f1e9] p-3 dark:bg-[#1c1b19]'>
                <p className='text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
                  {t('Balance')}
                </p>
                <p className='mt-1 font-semibold'>—</p>
              </div>
              <div className='rounded-md bg-[#f4f1e9] p-3 dark:bg-[#1c1b19]'>
                <p className='text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
                  {t('Payment methods')}
                </p>
                <p className='mt-1 font-semibold'>{t('Configured by site')}</p>
              </div>
            </div>
            <figcaption className='mt-3 text-center text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
              {t('Check balance and available payment methods')}
            </figcaption>
          </figure>
        )}
        {step === 2 && (
          <figure className='col-span-full rounded-lg border border-[#e7dfd1] bg-white p-4 dark:border-[#494339] dark:bg-[#242320]'>
            <p className='text-sm font-semibold'>{t('Create an API key')}</p>
            <div className='mt-3 space-y-2 text-[10px]'>
              <div className={fieldClass}>{t('Token name')}</div>
              <div className={fieldClass}>{t('Select a group')}</div>
              <div className='flex items-center justify-between gap-2 rounded-md border border-[#e9e7e2] px-2.5 py-2 font-mono dark:border-[#494339]'>
                <span>sk-••••••••••••••••</span>
                <KeyRound
                  aria-hidden='true'
                  className='size-3.5 text-[#c75f3e]'
                />
              </div>
              <div className={mockButtonClass}>{t('Create an API key')}</div>
            </div>
            <figcaption className='mt-3 text-center text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
              {t('Keep your API key private')}
            </figcaption>
          </figure>
        )}
        {step === 3 && (
          <figure className='col-span-full rounded-lg border border-[#e7dfd1] bg-white p-4 dark:border-[#494339] dark:bg-[#242320]'>
            <p className='text-sm font-semibold'>{t('Client configuration')}</p>
            <div className='mt-3 space-y-2 text-[10px]'>
              <label className='block space-y-1'>
                <span>{t('Base URL')}</span>
                <div className={`${fieldClass} font-mono break-all`}>
                  {apiBase ||
                    t('Configure the API address in the developer guide')}
                </div>
              </label>
              <label className='block space-y-1'>
                <span>{t('API Key')}</span>
                <div className={`${fieldClass} font-mono`}>sk-••••••••••••</div>
              </label>
              <label className='block space-y-1'>
                <span>{t('Model')}</span>
                <div className={fieldClass}>
                  {t('Choose an available model')}
                </div>
              </label>
            </div>
            <figcaption className='mt-3 text-center text-[10px] text-[#6f685e] dark:text-[#cbc3b6]'>
              {t('Enter the configured site address and your API key')}
            </figcaption>
          </figure>
        )}
      </div>
      <div className='flex min-h-40 flex-col justify-center rounded-xl border border-[#eabda8] bg-[#fbfaf7] p-4 dark:border-[#80543e] dark:bg-[#242320]'>
        <span className='mb-3 flex size-7 items-center justify-center rounded-full bg-[#f9ede8] text-[#c75f3e] dark:bg-[#493025] dark:text-[#f29d7c]'>
          <Check aria-hidden='true' className='size-4' />
        </span>
        <p className='text-sm leading-7 text-[#5f5a52] dark:text-[#cbc3b6]'>
          {hints[step]}
        </p>
        {step === 3 && apiBase && (
          <div className='mt-3 flex items-center gap-1 rounded-lg border border-[#e7dfd1] p-2 dark:border-[#494339]'>
            <code className='min-w-0 flex-1 text-xs break-all text-[#b94e2d] dark:text-[#f29d7c]'>
              {apiBase}
            </code>
            <CopyButton value={apiBase} />
          </div>
        )}
        <div className='mt-4 flex flex-wrap gap-2'>
          <Link
            to={routes[step]}
            target='_blank'
            rel='noopener noreferrer'
            className='inline-flex min-h-10 w-fit items-center gap-2 rounded-lg bg-[#c75f3e] px-3 py-2 text-xs font-semibold text-white hover:bg-[#a94b2d]'
          >
            {titles[step]}
            <ArrowRight
              aria-hidden='true'
              strokeWidth={2.25}
              className='size-4'
            />
          </Link>
          {step === 0 && !isAuthenticated && (
            <Link
              to='/sign-up'
              target='_blank'
              rel='noopener noreferrer'
              className='inline-flex min-h-10 w-fit items-center gap-2 rounded-lg border border-[#c75f3e] px-3 py-2 text-xs font-semibold text-[#b94e2d] hover:bg-[#f9ede8] dark:text-[#f29d7c] dark:hover:bg-[#493025]'
            >
              {t('Open sign-up page')}
              <ArrowRight
                aria-hidden='true'
                strokeWidth={2.25}
                className='size-4'
              />
            </Link>
          )}
        </div>
      </div>
    </div>
  )
}
