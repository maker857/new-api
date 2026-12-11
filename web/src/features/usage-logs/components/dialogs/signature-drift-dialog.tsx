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
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { formatLogQuota, formatTimestampToDate } from '@/lib/format'

import {
  formatDriftSeconds,
  getSignatureDriftChecks,
} from '../../lib/signature-drift'
import type { LogOtherData, SignatureDriftCheck } from '../../types'
import { DetailRow, DetailSection } from './log-detail-layout'

const OUTCOME_LABELS: Record<SignatureDriftCheck['outcome'], string> = {
  passed: 'Passed',
  intercepted: 'Intercepted',
  flagged: 'Flagged, delivered to client',
  decode_failed: 'Signature could not be decoded',
}

const DIRECTION_LABELS: Record<string, string> = {
  early: 'Signed earlier than allowed',
  late: 'Signed later than allowed',
}

const OFFICIAL_VERDICT_LABELS: Record<string, string> = {
  genuine: 'Genuine',
  forged: 'Forged',
  unverified: 'Not verified (inconclusive)',
  pending: 'Checking, refresh later',
}

type SignatureDriftDialogProps = {
  other: LogOtherData | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

function formatMs(ms: number | undefined): string {
  return ms ? formatTimestampToDate(ms, 'milliseconds') : '—'
}

function CheckSection(props: { check: SignatureDriftCheck }) {
  const { t } = useTranslation()
  const check = props.check
  const byRequestID = check.base_time === 'request_id'
  const limit = (seconds: number) =>
    seconds > 0 ? `${seconds}s` : t('No limit')
  let platform = t('Absent (first party)')
  if (check.platform === 1) platform = t('1 (Bedrock)')
  else if (check.platform != null) platform = String(check.platform)
  let reason: string | undefined
  if (check.reason === 'forged') {
    reason = t('Forged signature')
  } else if (check.outcome === 'decode_failed' || !check.sig_time) {
    reason = check.reason
  } else {
    reason = DIRECTION_LABELS[check.reason ?? ''] ?? check.reason
  }

  return (
    <DetailSection
      label={t('Attempt {{attempt}} · channel #{{channel}}', {
        attempt: check.attempt,
        channel: check.channel_id || '—',
      })}
      variant={check.outcome === 'intercepted' ? 'danger' : undefined}
    >
      <DetailRow
        label={t('Result')}
        value={t(OUTCOME_LABELS[check.outcome] ?? check.outcome)}
      />
      {reason && <DetailRow label={t('Reason')} value={t(reason)} />}

      <DetailRow
        label={t('Signature')}
        value={`${check.fingerprint}${check.signature_length ? ` · ${check.signature_length} B` : ''}`}
        mono
      />
      <DetailRow
        label={t('Header version (f1)')}
        value={check.header_version ?? '—'}
        mono
      />
      <DetailRow label={t('Platform (f2)')} value={platform} mono />
      <DetailRow
        label={t('Model (f6)')}
        value={check.header_model || '—'}
        mono
      />
      <DetailRow label={t('Marker (f8)')} value={check.marker || '—'} mono />
      <DetailRow
        label={t('Identity (f11)')}
        value={check.identity || '—'}
        mono
      />

      <DetailRow
        label={t('Signed at (f21)')}
        value={check.sig_time ? formatMs(check.sig_time * 1000) : '—'}
        mono
      />
      {/* Only the base chosen in the settings when this check ran. */}
      <DetailRow
        label={byRequestID ? t('Request received') : t('Attempt started')}
        value={formatMs(
          byRequestID ? check.request_time_ms : check.attempt_time_ms
        )}
        mono
      />
      <DetailRow
        label={t('Drift')}
        value={formatDriftSeconds(
          byRequestID ? check.drift_ms_request_id : check.drift_ms_attempt
        )}
        mono
      />
      <DetailRow
        label={t('Limit')}
        value={`${t('Early')} ${limit(check.max_early_seconds)} / ${t('Late')} ${limit(check.max_late_seconds)}`}
        mono
      />
      {check.upstream_message_id && (
        <DetailRow
          label={t('Upstream message ID')}
          value={check.upstream_message_id}
          mono
        />
      )}
      {check.official && (
        <>
          <DetailRow
            label={t('Official verdict')}
            value={t(
              OFFICIAL_VERDICT_LABELS[check.official.verdict] ??
                check.official.verdict
            )}
          />
          {check.official.status != null && (
            <DetailRow
              label={t('Official HTTP status')}
              value={String(check.official.status)}
              mono
            />
          )}
          {check.official.verdict !== 'pending' &&
            check.official.latency_ms != null && (
              <DetailRow
                label={t('Official latency')}
                value={
                  (check.official.attempts ?? 0) > 1
                    ? t('{{ms}} ms in {{attempts}} tries', {
                        ms: check.official.latency_ms,
                        attempts: check.official.attempts,
                      })
                    : `${check.official.latency_ms} ms`
                }
                mono
              />
            )}
          {check.official.cached && (
            <DetailRow label={t('Official')} value={t('Cached result')} />
          )}
          {check.official.detail && (
            <DetailRow
              label={t('Official detail')}
              value={check.official.detail}
            />
          )}
        </>
      )}
    </DetailSection>
  )
}

/** Admin-only view of how each thinking signature of a request was parsed. */
export function SignatureDriftDialog(props: SignatureDriftDialogProps) {
  const { t } = useTranslation()
  const intercept = props.other?.admin_info?.signature_intercept
  const checks = getSignatureDriftChecks(props.other)

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Signature parsing')}
      description={t(
        'How each thinking signature of this request was decoded and compared. Times are shown in your local time zone.'
      )}
      contentClassName='sm:max-w-lg'
      contentHeight='min(72dvh, 720px)'
      bodyClassName='pr-2 sm:pr-4'
    >
      <div className='space-y-3 py-1'>
        {intercept && (
          <DetailSection label={t('Withheld attempt')} variant='danger'>
            <DetailRow
              label={t('Would-be cost (estimated)')}
              value={`${formatLogQuota(intercept.would_be_quota)} · ${t('Not charged')}`}
              mono
            />
            {intercept.stream_truncated && (
              <DetailRow
                label={t('Handling')}
                value={t('Stream cut off with an error, not retried')}
              />
            )}
            {intercept.upstream_usage && (
              <DetailRow
                label={t('Upstream usage')}
                value={t(
                  'Input {{input}}, output ~{{output}}, cache read {{cacheRead}}',
                  {
                    input: intercept.upstream_usage.prompt_tokens,
                    output: intercept.upstream_usage.completion_tokens,
                    cacheRead: intercept.upstream_usage.cache_read_tokens,
                  }
                )}
                mono
              />
            )}
          </DetailSection>
        )}
        {checks.map((check) => (
          <CheckSection
            key={`${check.attempt}-${check.block}-${check.checked_at_ms}`}
            check={check}
          />
        ))}
      </div>
    </Dialog>
  )
}
