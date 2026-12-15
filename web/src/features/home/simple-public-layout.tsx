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
import type { ReactNode } from 'react'

import { PublicLayout } from '@/components/layout'
import { Footer } from '@/components/layout/components/footer'

const resourceLinks = [
  { title: 'Getting started guide', href: '/getting-started' },
  { title: 'Software download', href: '/client-downloads' },
  { title: 'Developer documentation', href: '/developer-guide' },
  { title: 'Go to Dashboard', href: '/dashboard' },
]

export function SimplePublicLayout({
  children,
  showFooter = true,
}: {
  children: ReactNode
  showFooter?: boolean
}) {
  return (
    <PublicLayout
      showMainContainer={false}
      navLinks={resourceLinks}
      showNotifications={false}
      headerProps={{
        preferProvidedNavLinks: true,
        showSystemUpdateAction: false,
        className:
          'border-b border-[#e7dfd1] bg-[#f4f1e9]/95 text-[#191919] backdrop-blur dark:border-[#494339] dark:bg-[#1c1b19]/95 dark:text-[#f5f2ec] [&>div]:max-w-[1008px] [&>div]:pt-0 [&_nav]:h-16 [&_nav]:rounded-none [&_nav]:bg-transparent [&_nav]:shadow-none [&_nav]:ring-0 [&_a[href="/dashboard"]]:rounded-full [&_a[href="/dashboard"]]:bg-[#c75f3e] [&_a[href="/dashboard"]]:text-white [&_a[aria-current=page]]:bg-[#eeece4] dark:[&_a[aria-current=page]]:bg-[#34312c]',
      }}
    >
      {children}
      {showFooter && <Footer />}
    </PublicLayout>
  )
}
