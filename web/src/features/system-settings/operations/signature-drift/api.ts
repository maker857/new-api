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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

type Response<T> = { success: boolean; message?: string; data: T }

export async function getSignatureDriftPresets() {
  const response = await api.get<
    Response<{
      rate_limit_template: string
      tier_itpm: Record<string, { fable: number; general: number }>
    }>
  >('/api/option/signature_drift/presets')
  return requireServerSuccess(response.data).data
}

export type SignatureDecodeResult = {
  signature_length: number
  version?: number
  platform?: number
  model?: string
  marker?: string
  identity?: string
  error?: string
  issued_at?: number
  request_time_ms?: number
  base_source?: 'request_id' | 'now'
  drift_ms?: number
  exceeded?: boolean
  direction?: string
  max_early_seconds?: number
  max_late_seconds?: number
}

export async function decodeSignature(signature: string, requestId: string) {
  const response = await api.post<Response<SignatureDecodeResult>>(
    '/api/option/signature_drift/decode',
    { signature, request_id: requestId }
  )
  return requireServerSuccess(response.data).data
}

/** Sends the sample intercept alert of one check kind. */
export async function testFeishuNotify(kind: 'time' | 'official') {
  const response = await api.post<Response<unknown>>('/api/option/feishu/test', {
    kind,
  })
  return requireServerSuccess(response.data)
}

export type OfficialKeyTestResult = {
  last4: string
  ok: boolean
  status?: number
  latency_ms: number
  detail?: string
}

/**
 * Sends the minimal count_tokens request the remote precheck uses with each
 * key, proving key, proxy and network work. Typed keys and proxy are tested
 * before saving; no keys means the saved ones.
 */
export async function testOfficialKeys(params: {
  model: string
  keys: string[]
  proxy: string
}) {
  const response = await api.post<
    Response<{ results: OfficialKeyTestResult[] }>
  >('/api/option/signature_drift/official_test', params)
  return requireServerSuccess(response.data).data.results
}

/** Parses the saved keys' last four characters shown for reconciliation. */
export function parseKeyLast4(raw: string): string[] {
  try {
    const parsed: unknown = JSON.parse(raw || '[]')
    return Array.isArray(parsed)
      ? parsed.filter((value): value is string => typeof value === 'string')
      : []
  } catch {
    return []
  }
}
