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
import { describe, expect, it } from 'vitest'

import {
  getSignatureCheckKind,
  getSignatureDriftKind,
  getSignatureDriftLevelKind,
  officialVerdictLabel,
} from '../lib/signature-drift'
import type { LogOtherData, SignatureDriftCheck } from '../types'

function check(patch: Partial<SignatureDriftCheck>): SignatureDriftCheck {
  return {
    attempt: 1,
    channel_id: 140,
    block: 0,
    outcome: 'passed',
    request_time_ms: 1_700_000_000_000,
    attempt_time_ms: 1_700_000_000_100,
    checked_at_ms: 1_700_000_000_200,
    base_time: 'request_id',
    max_early_seconds: 120,
    max_late_seconds: 120,
    fingerprint: 'abcdefgh…12345678/len=40/sha=000000000000',
    ...patch,
  }
}

function other(
  flag: string,
  checks: SignatureDriftCheck[]
): LogOtherData {
  return {
    admin_info: {
      signature_drift_flag: flag,
      signature_drift: { intercepted: 1, flagged: 0, checks },
    },
  }
}

describe('signature check kind', () => {
  it('treats a timestamp violation as a time check', () => {
    expect(getSignatureCheckKind(check({ reason: 'early' }))).toBe('time')
    expect(getSignatureCheckKind(check({ reason: 'late' }))).toBe('time')
  })

  it('treats a forged reason or verdict as an authenticity check', () => {
    expect(getSignatureCheckKind(check({ reason: 'forged' }))).toBe(
      'authenticity'
    )
    expect(
      getSignatureCheckKind(check({ official: { verdict: 'forged' } }))
    ).toBe('authenticity')
  })

  it('keeps a genuine or missing verdict out of the authenticity branch', () => {
    expect(
      getSignatureCheckKind(check({ official: { verdict: 'genuine' } }))
    ).toBe('time')
    expect(
      getSignatureCheckKind(check({ official: { verdict: 'unverified' } }))
    ).toBe('time')
  })
})

describe('signature drift kind', () => {
  it('returns null without checks', () => {
    expect(getSignatureDriftKind([])).toBeNull()
  })

  it('prefers authenticity when any check was judged forged', () => {
    expect(
      getSignatureDriftKind([
        check({ reason: 'early', outcome: 'flagged' }),
        check({ reason: 'forged', outcome: 'intercepted' }),
      ])
    ).toBe('authenticity')
  })

  it('is a time check when every check compared timestamps', () => {
    expect(getSignatureDriftKind([check({ reason: 'late' })])).toBe('time')
  })
})

describe('marker level kind', () => {
  it('reports authenticity for a forged intercept attempt', () => {
    const result = getSignatureDriftLevelKind(
      other('intercept_attempt', [
        check({ reason: 'forged', outcome: 'intercepted' }),
      ]),
      true
    )
    expect(result).toEqual({ level: 'intercepted', kind: 'authenticity' })
  })

  it('reports time drift for a timestamp violation', () => {
    const result = getSignatureDriftLevelKind(
      other('flagged', [check({ reason: 'early', outcome: 'flagged' })]),
      true
    )
    expect(result).toEqual({ level: 'flagged', kind: 'time' })
  })

  it('shows nothing to non-admins or unmarked logs', () => {
    const data = other('intercepted', [
      check({ reason: 'forged', outcome: 'intercepted' }),
    ])
    expect(getSignatureDriftLevelKind(data, false)).toBeNull()
    expect(getSignatureDriftLevelKind({}, true)).toBeNull()
  })
})

describe('official verdict label', () => {
  it('maps every verdict', () => {
    expect(officialVerdictLabel({ verdict: 'genuine' })).toBe('Genuine')
    expect(officialVerdictLabel({ verdict: 'forged' })).toBe('Forged')
    expect(officialVerdictLabel({ verdict: 'unverified' })).toBe(
      'Not verified'
    )
  })
})
