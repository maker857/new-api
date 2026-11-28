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
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { DetailRow } from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { formatDriftSeconds } from '@/features/usage-logs/lib/signature-drift'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsCard } from '../../components/settings-card'
import { decodeSignature, type SignatureDecodeResult } from './api'

function platformLabel(
  result: SignatureDecodeResult,
  t: (key: string) => string
): string {
  if (result.platform == null) return t('Absent (first party)')
  if (result.platform === 1) return t('1 (Bedrock)')
  return String(result.platform)
}

function verdictLabel(
  result: SignatureDecodeResult,
  t: (key: string) => string
): string {
  if (result.exceeded == null) return '—'
  if (!result.exceeded) return t('Within the current limits')
  return result.direction === 'late'
    ? t('Signed later than allowed')
    : t('Signed earlier than allowed')
}

/**
 * Decodes a pasted thinking signature with the gateway's own parser, to check
 * what a signature carries and how the current limits would judge it.
 */
export function SignatureDecodeTool() {
  const { t } = useTranslation()
  const [signature, setSignature] = useState('')
  const [requestId, setRequestId] = useState('')
  const decode = useMutation({
    mutationFn: () => decodeSignature(signature.trim(), requestId.trim()),
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })
  const result = decode.data

  return (
    <SettingsCard
      title={t('Signature parsing tool')}
      description={t(
        'Paste a thinking signature to see what it carries. With a request ID, the drift is measured from that request’s receive time and judged against the current limits; without one, from now.'
      )}
    >
      <div className='space-y-4'>
        <div className='space-y-2'>
          <Label htmlFor='signature-decode-input'>{t('Signature')}</Label>
          <Textarea
            id='signature-decode-input'
            rows={4}
            className='font-mono text-xs'
            placeholder='EmIK...'
            value={signature}
            onChange={(event) => setSignature(event.target.value)}
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor='signature-decode-request-id'>
            {t('Request ID (optional)')}
          </Label>
          <Input
            id='signature-decode-request-id'
            className='font-mono'
            placeholder='20261127090253914701796...'
            value={requestId}
            onChange={(event) => setRequestId(event.target.value)}
          />
        </div>
        <Button
          type='button'
          variant='outline'
          disabled={signature.trim() === '' || decode.isPending}
          onClick={() => decode.mutate()}
        >
          {t('Parse')}
        </Button>

        {result && (
          <div className='space-y-1 rounded-md border p-3'>
            {result.error && (
              <DetailRow label={t('Parse error')} value={result.error} mono />
            )}
            <DetailRow
              label={t('Signature length')}
              value={`${result.signature_length} B`}
              mono
            />
            <DetailRow
              label={t('Header version (f1)')}
              value={result.version ?? '—'}
              mono
            />
            <DetailRow
              label={t('Platform (f2)')}
              value={platformLabel(result, t)}
              mono
            />
            <DetailRow
              label={t('Model (f6)')}
              value={result.model || '—'}
              mono
            />
            <DetailRow
              label={t('Marker (f8)')}
              value={result.marker || '—'}
              mono
            />
            <DetailRow
              label={t('Identity (f11)')}
              value={result.identity || '—'}
              mono
            />
            <DetailRow
              label={t('Signed at (f21)')}
              value={
                result.issued_at ? formatTimestampToDate(result.issued_at) : '—'
              }
              mono
            />
            {result.issued_at != null && (
              <>
                <DetailRow
                  label={
                    result.base_source === 'request_id'
                      ? t('Request received')
                      : t('Compared with now')
                  }
                  value={
                    result.request_time_ms
                      ? formatTimestampToDate(
                          result.request_time_ms,
                          'milliseconds'
                        )
                      : t('Now')
                  }
                  mono
                />
                <DetailRow
                  label={t('Drift')}
                  value={formatDriftSeconds(result.drift_ms)}
                  mono
                />
                <DetailRow
                  label={t('Current limits')}
                  value={verdictLabel(result, t)}
                />
              </>
            )}
          </div>
        )}
      </div>
    </SettingsCard>
  )
}
