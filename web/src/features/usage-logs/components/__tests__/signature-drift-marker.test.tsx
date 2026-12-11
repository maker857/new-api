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
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import {
  getSignatureDriftChecks,
  getSignatureDriftLevel,
} from '../../lib/signature-drift'
import type { LogOtherData, SignatureDriftCheck } from '../../types'
import { SignatureDriftDialog } from '../dialogs/signature-drift-dialog'
import {
  SignatureDriftMarker,
  SignatureInterceptCost,
} from '../signature-drift-marker'

function otherWithFlag(
  flag: 'intercepted' | 'flagged' | 'intercept_attempt' | 'unverified'
): LogOtherData {
  return { admin_info: { signature_drift_flag: flag } }
}

describe('signature drift marker', () => {
  test.each([
    ['intercepted', 'intercepted'],
    ['intercept_attempt', 'intercepted'],
    ['flagged', 'flagged'],
    ['unverified', 'unverified'],
  ] as const)(
    'admin view with flag %s shows the %s marker',
    (flag, expected) => {
      expect(getSignatureDriftLevel(otherWithFlag(flag), true)).toBe(expected)
    }
  )

  test('non-admin view never shows a marker even if admin_info leaks', () => {
    expect(getSignatureDriftLevel(otherWithFlag('intercepted'), false)).toBe(
      null
    )
  })

  test('request without signature checks shows no marker', () => {
    expect(getSignatureDriftLevel({ admin_info: {} }, true)).toBe(null)
    expect(getSignatureDriftLevel(null, true)).toBe(null)
  })

  test('intercepted marker is an accessible danger badge', () => {
    render(
      <SignatureDriftMarker
        other={otherWithFlag('intercepted')}
        level='intercepted'
      />
    )
    const marker = screen.getByRole('img', {
      name: 'Signature time drift: intercepted',
    })
    expect(marker).toHaveAttribute('data-signature-drift', 'intercepted')
  })

  test('withheld attempt cost shows the would-be amount as not charged', () => {
    render(
      <SignatureInterceptCost
        other={{
          admin_info: {
            signature_intercept: {
              check: {
                attempt: 1,
                channel_id: 140,
                block: 0,
                outcome: 'intercepted',
                request_time_ms: 0,
                attempt_time_ms: 0,
                checked_at_ms: 0,
                base_time: 'attempt_start',
                max_early_seconds: 120,
                max_late_seconds: 120,
                fingerprint: 'x',
              },
              would_be_quota: 500000,
              final: false,
            },
          },
        }}
      />
    )
    expect(screen.getByText('Not charged')).toBeInTheDocument()
    expect(screen.getByTitle('Would-be cost (estimated)')).toHaveClass(
      'line-through'
    )
  })
})

const decodedCheck: SignatureDriftCheck = {
  attempt: 2,
  channel_id: 140,
  block: 0,
  outcome: 'intercepted',
  reason: 'early',
  sig_time: 1764081073,
  request_time_ms: 1764081450000,
  attempt_time_ms: 1764081451000,
  checked_at_ms: 1764081460000,
  drift_ms_request_id: -377000,
  drift_ms_attempt: -378000,
  base_time: 'attempt_start',
  max_early_seconds: 120,
  max_late_seconds: 0,
  header_version: 3,
  header_model: 'claude-opus-5',
  identity: '12345678-1234-1234-1234-123456789012',
  signature_length: 120,
  fingerprint: 'EmIKPggD…AAAA/len=120/sha=abc',
}

describe('signature parsing dialog', () => {
  test('a log without signature checks has nothing to parse', () => {
    expect(getSignatureDriftChecks({ admin_info: {} })).toEqual([])
  })

  test('a withheld attempt log offers its own check', () => {
    const other: LogOtherData = {
      admin_info: {
        signature_intercept: {
          check: decodedCheck,
          would_be_quota: 1,
          final: true,
        },
      },
    }
    expect(getSignatureDriftChecks(other)).toEqual([decodedCheck])
  })

  test('open dialog shows the decoded header, times and drift', () => {
    render(
      <SignatureDriftDialog
        open
        onOpenChange={() => {}}
        other={{
          admin_info: {
            signature_drift: {
              intercepted: 1,
              flagged: 0,
              checks: [decodedCheck],
            },
          },
        }}
      />
    )
    expect(screen.getByText('claude-opus-5')).toBeInTheDocument()
    expect(
      screen.getByText('12345678-1234-1234-1234-123456789012')
    ).toBeInTheDocument()
    // Only the base chosen in the settings is shown: attempt start here.
    expect(screen.getByText('-378.0s')).toBeInTheDocument()
    expect(screen.queryByText('-377.0s')).not.toBeInTheDocument()
    expect(screen.getByText('Attempt started')).toBeInTheDocument()
    expect(screen.queryByText('Request received')).not.toBeInTheDocument()
    expect(screen.getByText(/No limit/)).toBeInTheDocument()
  })
})
