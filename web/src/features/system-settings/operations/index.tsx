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
import { useStatus } from '@/hooks/use-status'

import { SettingsPage } from '../components/settings-page'
import type { OperationsSettings } from '../types'
import {
  OPERATIONS_DEFAULT_SECTION,
  getOperationsSectionContent,
  getOperationsSectionMeta,
} from './section-registry.tsx'

const defaultOperationsSettings: OperationsSettings = {
  'signature_drift_setting.enabled': false,
  'signature_drift_setting.mode': 'observe',
  'signature_drift_setting.base_time': 'attempt_start',
  'signature_drift_setting.max_early_seconds': 120,
  'signature_drift_setting.max_late_seconds': 120,
  'signature_drift_setting.decode_failure_action': 'pass',
  'signature_drift_setting.channel_ids': '',
  'signature_drift_setting.models': '',
  'signature_drift_setting.final_error_message': '',
  'signature_drift_setting.rate_limit_tier': 'build',
  'signature_drift_setting.rate_limit_tokens_per_minute': '{}',
  'signature_drift_setting.rate_limit_org_id': '',
  'signature_drift_setting.channel_policies': 'null',
  'signature_drift_setting.official_proxy': '',
  'signature_drift_setting.official_timeout_ms': 5000,
  'signature_drift_setting.official_retry_times': 1,
  SignatureOfficialApiKeyCount: 0,
  SignatureOfficialApiKeyLast4: '[]',
  'feishu_notify_setting.enabled': false,
  'feishu_notify_setting.notify_intercept': true,
  'feishu_notify_setting.rate_limit_per_minute': 20,
  FeishuWebhookConfigured: false,
  FeishuSignSecretConfigured: false,
  DefaultCollapseSidebar: false,
  DemoSiteEnabled: false,
  SelfUseModeEnabled: false,
  QuotaRemindEnabled: true,
  QuotaRemindThreshold: '',
  EmailProvider: 'smtp',
  ResendApiKey: '',
  ResendKeyConfigured: false,
  ResendFrom: '',
  SMTPServer: '',
  SMTPPort: '',
  SMTPAccount: '',
  SMTPFrom: '',
  SMTPToken: '',
  SMTPSSLEnabled: false,
  SMTPStartTLSEnabled: false,
  SMTPInsecureSkipVerify: false,
  SMTPForceAuthLogin: false,
  WorkerUrl: '',
  WorkerValidKey: '',
  WorkerAllowHttpImageRequestEnabled: false,
  LogConsumeEnabled: false,
  DiagnosticCaptureEnabled: false,
  DiagnosticCaptureMode: 'full',
  DiagnosticCaptureDir: 'captures',
  DiagnosticCaptureTempRetentionMinutes: 60,
  DiagnosticCaptureAutoCleanupEnabled: false,
  DiagnosticCaptureMaxStorageBytes: 0,
  DiagnosticCaptureCleanupPercent: 0,
  DiagnosticCaptureCleanupRateMB: 0,
  DiagnosticCaptureMinRetentionMinutes: 0,
  DiagnosticCaptureIncompleteTimeoutMinutes: 1440,
  DiagnosticCaptureReconciliationEnabled: true,
  DiagnosticCaptureReconciliationMode: 'daily',
  DiagnosticCaptureReconciliationHour: 3,
  DiagnosticCaptureReconciliationMinute: 0,
  DiagnosticCaptureReconciliationWeekday: 1,
  DiagnosticCaptureReconciliationMonthday: 1,
  DiagnosticCaptureMinRetentionHours: 0,
  DiagnosticCaptureIncompleteTimeoutHours: 24,
  DiagnosticCapturePaths:
    '/v1/*,/v1beta/*,/pg/*,/mj/*,*/mj/*,/suno/*,/kling/v1/*,/jimeng/*',
  ErrorRewriteEnabled: false,
  ErrorRewriteSource: 'local',
  ErrorRewriteRulesJSON: '[]',
  ErrorRewriteMonitorRulesJSON: '[]',
  ErrorRewriteMonitorRulesVersion: '0',
  ErrorRewriteMonitorLastPullAt: '0',
  ErrorRewriteSyncToken: '',
  ErrorRewriteRulesURL: '',
  ErrorRewriteFallbackMessage: 'request blocked by monitoring system',
  ErrorRewriteRefreshSeconds: 60,
  ErrorRewriteRequestTimeoutMS: 3000,
  ErrorRewriteSQLDriver: 'mysql',
  ErrorRewriteSQLQuery:
    'SELECT keyword, rule_type FROM error_rewrite_rules WHERE enabled = 1',
  'log_setting.user_export_enabled': true,
  'log_setting.max_range_days': 365,
  'performance_setting.disk_cache_enabled': false,
  'performance_setting.disk_cache_threshold_mb': 10,
  'performance_setting.disk_cache_max_size_mb': 1024,
  'performance_setting.disk_cache_path': '',
  'performance_setting.monitor_enabled': false,
  'performance_setting.monitor_cpu_threshold': 90,
  'performance_setting.monitor_memory_threshold': 90,
  'performance_setting.monitor_disk_threshold': 95,
  'perf_metrics_setting.enabled': true,
  'perf_metrics_setting.flush_interval': 5,
  'perf_metrics_setting.bucket_time': 'hour',
  'perf_metrics_setting.retention_days': 0,
}

export function OperationsSettings() {
  const { status } = useStatus()

  return (
    <SettingsPage
      routePath='/_authenticated/system-settings/operations/$section'
      defaultSettings={defaultOperationsSettings}
      defaultSection={OPERATIONS_DEFAULT_SECTION}
      getSectionContent={getOperationsSectionContent}
      getSectionMeta={getOperationsSectionMeta}
      extraArgs={[
        status?.version as string | undefined,
        status?.start_time as number | null | undefined,
      ]}
      loadingMessage='Loading maintenance settings...'
    />
  )
}
