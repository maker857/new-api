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
import type {
  LogOtherData,
  OfficialVerifyInfo,
  SignatureDriftCheck,
} from '../types'

export type SignatureDriftLevel = 'intercepted' | 'flagged' | 'unverified'

/** Which check decided the outcome: the official verdict or the timestamp. */
export type SignatureCheckKind = 'authenticity' | 'time'

/**
 * A check is an authenticity verdict when Anthropic rejected the signature as
 * unreadable ("forged"), or when the stored verdict says so. Everything else
 * is the timestamp comparison.
 */
export function getSignatureCheckKind(
  check: SignatureDriftCheck
): SignatureCheckKind {
  if (check.reason === 'forged') return 'authenticity'
  if (check.official?.verdict === 'forged') return 'authenticity'
  return 'time'
}

/** Kind of a log's checks, authenticity when any check was judged forged. */
export function getSignatureDriftKind(
  checks: SignatureDriftCheck[]
): SignatureCheckKind | null {
  if (checks.length === 0) return null
  return checks.some((check) => getSignatureCheckKind(check) === 'authenticity')
    ? 'authenticity'
    : 'time'
}

/** Row label of the official verdict. */
export function officialVerdictLabel(official: OfficialVerifyInfo): string {
  switch (official.verdict) {
    case 'genuine':
      return 'Genuine'
    case 'forged':
      return 'Forged'
    case 'pending':
      return 'Checking, refresh later'
    default:
      return 'Not verified'
  }
}


/**
 * Severity of the signature drift marker. Red when an attempt was withheld
 * (or the row is the withheld attempt), yellow when a drift reached the client
 * without being withheld, grey when the authenticity check could not conclude
 * (timeout, unreachable proxy) and the response was let through. Admin-only: the backend strips admin_info for log
 * owners, and callers also gate on the admin view.
 */
export function getSignatureDriftLevel(
  other: LogOtherData | null,
  isAdmin: boolean
): SignatureDriftLevel | null {
  if (!isAdmin) return null
  const flag = other?.admin_info?.signature_drift_flag
  if (flag === 'intercepted' || flag === 'intercept_attempt') {
    return 'intercepted'
  }
  if (flag === 'flagged') return 'flagged'
  if (flag === 'unverified') return 'unverified'
  return null
}

/**
 * Whether the intercepted / flagged marker shows "authenticity" (forged) or
 * "time drift". Returns null when there is no marker.
 */
export function getSignatureDriftLevelKind(
  other: LogOtherData | null,
  isAdmin: boolean
): { level: SignatureDriftLevel; kind: SignatureCheckKind } | null {
  const level = getSignatureDriftLevel(other, isAdmin)
  if (!level) return null
  const checks = getSignatureDriftChecks(other)
  const kind = getSignatureDriftKind(checks) ?? 'time'
  return { level, kind }
}

export function formatDriftSeconds(ms: number | undefined): string {
  if (ms == null || !Number.isFinite(ms)) return '—'
  const seconds = ms / 1000
  return `${seconds > 0 ? '+' : ''}${seconds.toFixed(1)}s`
}

/** Every signature check recorded on a log, including a withheld attempt's. */
export function getSignatureDriftChecks(
  other: LogOtherData | null
): SignatureDriftCheck[] {
  const adminInfo = other?.admin_info
  if (adminInfo?.signature_drift?.checks?.length) {
    return adminInfo.signature_drift.checks
  }
  return adminInfo?.signature_intercept
    ? [adminInfo.signature_intercept.check]
    : []
}
