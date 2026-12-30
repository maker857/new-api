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
import { Alert02Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatLogQuota } from '@/lib/format'

import {
  formatDriftSeconds,
  getSignatureDriftChecks,
  getSignatureDriftLevelKind,
  officialVerdictLabel,
  type SignatureDriftLevel,
} from '../lib/signature-drift'
import type { LogOtherData, SignatureDriftCheck } from '../types'

function largestDrift(checks: SignatureDriftCheck[]): number | undefined {
  let largest: number | undefined
  for (const check of checks) {
    const drift = check.drift_ms_request_id
    if (drift == null) continue
    if (largest == null || Math.abs(drift) > Math.abs(largest)) {
      largest = drift
    }
  }
  return largest
}

type SignatureDriftMarkerProps = {
  other: LogOtherData | null
  level: SignatureDriftLevel
}

export function SignatureDriftMarker(props: SignatureDriftMarkerProps) {
  const { t } = useTranslation()
  const lk = getSignatureDriftLevelKind(props.other, true)
  const kind = lk?.kind ?? 'time'
  const summary = props.other?.admin_info?.signature_drift
  const checks = getSignatureDriftChecks(props.other)
  const first = checks[0]

  let label: string
  if (props.level === 'unverified') {
    label = t('Signature authenticity: not verified, let through')
  } else if (props.level === 'intercepted') {
    label =
      kind === 'authenticity'
        ? t('Signature authenticity: intercepted')
        : t('Signature time drift: intercepted')
  } else {
    label =
      kind === 'authenticity'
        ? t('Signature authenticity: flagged, not intercepted')
        : t('Signature time drift: flagged, not intercepted')
  }

  // Show official verdict in tooltip when available on the first check.
  const official = first?.official
  const metrics = [
    summary &&
      t('Intercepted {{intercepted}}, flagged {{flagged}}', {
        intercepted: summary.intercepted,
        flagged: summary.flagged,
      }),
    kind === 'time' &&
      t('Largest drift: {{drift}}', {
        drift: formatDriftSeconds(largestDrift(checks)),
      }),
    kind === 'time' &&
      first &&
      t('Limit: early {{early}}s / late {{late}}s', {
        early: first.max_early_seconds,
        late: first.max_late_seconds,
      }),
    official &&
      t('Official: {{verdict}}', {
        verdict: t(officialVerdictLabel(official)),
      }),
  ].filter(Boolean)

  let variant: 'destructive' | 'warning' | 'secondary' = 'warning'
  if (props.level === 'intercepted') variant = 'destructive'
  else if (props.level === 'unverified') variant = 'secondary'

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            variant={variant}
            className='h-5 min-w-5 shrink-0 cursor-help rounded-full px-1'
            role='img'
            aria-label={label}
            tabIndex={0}
            data-signature-drift={props.level}
          >
            <HugeiconsIcon
              icon={Alert02Icon}
              strokeWidth={2}
              aria-hidden='true'
            />
          </Badge>
        }
      />
      <TooltipContent className='max-w-sm py-2'>
        <div className='flex flex-col gap-1 text-left'>
          <div className='font-medium'>{label}</div>
          {metrics.map((line) => (
            <div key={String(line)} className='text-background/85'>
              {line}
            </div>
          ))}
          {official?.detail && (
            <div className='border-background/15 text-background/80 mt-0.5 border-t pt-1 font-mono text-[11px] leading-snug break-words'>
              {official.detail}
            </div>
          )}
        </div>
      </TooltipContent>
    </Tooltip>
  )
}

type SignatureInterceptCostProps = {
  other: LogOtherData | null
}

/** Cost cell of a withheld attempt: what it would have cost, never charged. */
export function SignatureInterceptCost(props: SignatureInterceptCostProps) {
  const { t } = useTranslation()
  const wouldBe = props.other?.admin_info?.signature_intercept?.would_be_quota
  return (
    <span className='inline-flex items-center gap-1.5'>
      {wouldBe != null && (
        <span
          className='text-muted-foreground font-mono text-xs line-through'
          title={t('Would-be cost (estimated)')}
        >
          {formatLogQuota(wouldBe)}
        </span>
      )}
      <Badge variant='secondary' className='h-5 px-1.5 text-[10px]'>
        {t('Not charged')}
      </Badge>
    </span>
  )
}
