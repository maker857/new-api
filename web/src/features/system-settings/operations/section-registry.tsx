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
import { SystemBehaviorSection } from '../general/system-behavior-section'
import { EmailSettingsSection } from '../integrations/email-settings-section'
import { MonitoringSettingsSection } from '../integrations/monitoring-settings-section'
import { WorkerSettingsSection } from '../integrations/worker-settings-section'
import { DiagnosticCaptureSettingsSection } from '../maintenance/diagnostic-capture-settings-section'
import { LogSettingsSection } from '../maintenance/log-settings-section'
import { PerformanceSection } from '../maintenance/performance-section'
import { UpdateCheckerSection } from '../maintenance/update-checker-section'
import type { OperationsSettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'
import { SignatureDecodeTool } from './signature-drift/decode-tool'
import { FeishuNotifySection } from './signature-drift/feishu-section'
import { SignatureDriftSection } from './signature-drift/section'

// Log capture (diagnostic request/response files and error rewrite rules) is a
// model-router feature; log maintenance uses the upstream section.
function buildDiagnosticCaptureSection(settings: OperationsSettings) {
  return (
    <DiagnosticCaptureSettingsSection
      mode='capture'
      defaultEnabled={Boolean(settings.LogConsumeEnabled)}
      diagnosticDefaults={{
        DiagnosticCaptureEnabled: Boolean(settings.DiagnosticCaptureEnabled),
        DiagnosticCaptureMode: settings.DiagnosticCaptureMode ?? 'full',
        DiagnosticCaptureDir: settings.DiagnosticCaptureDir ?? 'captures',
        DiagnosticCaptureTempRetentionMinutes:
          settings.DiagnosticCaptureTempRetentionMinutes ?? 60,
        DiagnosticCaptureAutoCleanupEnabled: Boolean(
          settings.DiagnosticCaptureAutoCleanupEnabled
        ),
        DiagnosticCaptureMaxStorageBytes:
          settings.DiagnosticCaptureMaxStorageBytes ?? 0,
        DiagnosticCaptureCleanupPercent:
          settings.DiagnosticCaptureCleanupPercent ?? 0,
        DiagnosticCaptureCleanupRateMB:
          settings.DiagnosticCaptureCleanupRateMB ?? 0,
        DiagnosticCaptureMinRetentionMinutes:
          settings.DiagnosticCaptureMinRetentionMinutes === 0 &&
          (settings.DiagnosticCaptureMinRetentionHours ?? 0) > 0
            ? (settings.DiagnosticCaptureMinRetentionHours ?? 0) * 60
            : (settings.DiagnosticCaptureMinRetentionMinutes ?? 0),
        DiagnosticCaptureIncompleteTimeoutMinutes:
          settings.DiagnosticCaptureIncompleteTimeoutMinutes === 1440 &&
          (settings.DiagnosticCaptureIncompleteTimeoutHours ?? 24) !== 24
            ? (settings.DiagnosticCaptureIncompleteTimeoutHours ?? 24) * 60
            : (settings.DiagnosticCaptureIncompleteTimeoutMinutes ?? 1440),
        DiagnosticCaptureReconciliationEnabled:
          settings.DiagnosticCaptureReconciliationEnabled ?? true,
        DiagnosticCaptureReconciliationMode:
          settings.DiagnosticCaptureReconciliationMode ?? 'daily',
        DiagnosticCaptureReconciliationHour:
          settings.DiagnosticCaptureReconciliationHour ?? 3,
        DiagnosticCaptureReconciliationMinute:
          settings.DiagnosticCaptureReconciliationMinute ?? 0,
        DiagnosticCaptureReconciliationWeekday:
          settings.DiagnosticCaptureReconciliationWeekday ?? 1,
        DiagnosticCaptureReconciliationMonthday:
          settings.DiagnosticCaptureReconciliationMonthday ?? 1,
        DiagnosticCaptureMinRetentionHours:
          settings.DiagnosticCaptureMinRetentionHours ?? 0,
        DiagnosticCaptureIncompleteTimeoutHours:
          settings.DiagnosticCaptureIncompleteTimeoutHours ?? 24,
        DiagnosticCapturePaths: settings.DiagnosticCapturePaths ?? '',
        ErrorRewriteEnabled: Boolean(settings.ErrorRewriteEnabled),
        ErrorRewriteSource: settings.ErrorRewriteSource ?? 'local',
        ErrorRewriteRulesJSON: settings.ErrorRewriteRulesJSON ?? '[]',
        ErrorRewriteMonitorRulesJSON:
          settings.ErrorRewriteMonitorRulesJSON ?? '[]',
        ErrorRewriteMonitorRulesVersion:
          settings.ErrorRewriteMonitorRulesVersion ?? '0',
        ErrorRewriteMonitorLastPullAt:
          settings.ErrorRewriteMonitorLastPullAt ?? '0',
        ErrorRewriteSyncToken: settings.ErrorRewriteSyncToken ?? '',
        ErrorRewriteRulesURL: settings.ErrorRewriteRulesURL ?? '',
        ErrorRewriteFallbackMessage:
          settings.ErrorRewriteFallbackMessage ??
          'request blocked by monitoring system',
        ErrorRewriteRefreshSeconds: settings.ErrorRewriteRefreshSeconds ?? 60,
        ErrorRewriteRequestTimeoutMS:
          settings.ErrorRewriteRequestTimeoutMS ?? 3000,
        ErrorRewriteSQLDriver: settings.ErrorRewriteSQLDriver ?? 'mysql',
        ErrorRewriteSQLQuery:
          settings.ErrorRewriteSQLQuery ??
          'SELECT keyword, rule_type, message FROM error_rewrite_rules WHERE enabled = 1',
      }}
    />
  )
}

const OPERATIONS_SECTIONS = [
  {
    id: 'behavior',
    titleKey: 'System Behavior',
    build: (settings: OperationsSettings) => (
      <SystemBehaviorSection
        defaultValues={{
          DefaultCollapseSidebar: settings.DefaultCollapseSidebar,
          DemoSiteEnabled: settings.DemoSiteEnabled,
          SelfUseModeEnabled: settings.SelfUseModeEnabled,
        }}
      />
    ),
  },
  {
    id: 'alerts',
    titleKey: 'Model performance metrics',
    build: (settings: OperationsSettings) => (
      <MonitoringSettingsSection
        defaultValues={{
          'perf_metrics_setting.enabled':
            settings['perf_metrics_setting.enabled'] ?? true,
          'perf_metrics_setting.flush_interval':
            settings['perf_metrics_setting.flush_interval'] ?? 5,
          'perf_metrics_setting.bucket_time':
            settings['perf_metrics_setting.bucket_time'] ?? 'hour',
          'perf_metrics_setting.retention_days':
            settings['perf_metrics_setting.retention_days'] ?? 0,
        }}
      />
    ),
  },
  {
    id: 'email',
    titleKey: 'Email & Notifications',
    build: (settings: OperationsSettings) => (
      <EmailSettingsSection
        defaultValues={{
          QuotaRemindEnabled: settings.QuotaRemindEnabled,
          QuotaRemindThreshold: settings.QuotaRemindThreshold,
          EmailProvider: settings.EmailProvider,
          ResendApiKey: settings.ResendApiKey,
          ResendKeyConfigured: settings.ResendKeyConfigured,
          ResendFrom: settings.ResendFrom,
          SMTPServer: settings.SMTPServer,
          SMTPPort: settings.SMTPPort,
          SMTPAccount: settings.SMTPAccount,
          SMTPFrom: settings.SMTPFrom,
          SMTPToken: settings.SMTPToken,
          SMTPSSLEnabled: settings.SMTPSSLEnabled,
          SMTPStartTLSEnabled: settings.SMTPStartTLSEnabled,
          SMTPInsecureSkipVerify: settings.SMTPInsecureSkipVerify,
          SMTPForceAuthLogin: settings.SMTPForceAuthLogin,
        }}
      />
    ),
  },
  {
    id: 'worker',
    titleKey: 'Worker Proxy',
    build: (settings: OperationsSettings) => (
      <WorkerSettingsSection
        defaultValues={{
          WorkerUrl: settings.WorkerUrl,
          WorkerValidKey: settings.WorkerValidKey,
          WorkerAllowHttpImageRequestEnabled:
            settings.WorkerAllowHttpImageRequestEnabled,
        }}
      />
    ),
  },
  {
    id: 'logs',
    titleKey: 'Log Maintenance',
    build: (settings: OperationsSettings) => (
      <LogSettingsSection
        defaultValues={{
          LogConsumeEnabled: Boolean(settings.LogConsumeEnabled),
          'log_setting.user_export_enabled':
            settings['log_setting.user_export_enabled'] ?? true,
          'log_setting.max_range_days':
            settings['log_setting.max_range_days'] ?? 365,
        }}
      />
    ),
  },
  {
    id: 'capture',
    titleKey: 'Log Capture',
    build: (settings: OperationsSettings) =>
      buildDiagnosticCaptureSection(settings),
  },
  {
    id: 'signature-check',
    titleKey: 'Signature time check',
    build: (settings: OperationsSettings) => (
      // One block: cards clip their overflow, so as separate items of the
      // page's flex column they would shrink to their borders.
      <div className='flex flex-col gap-4'>
        <SignatureDriftSection defaultValues={settings} />
        <SignatureDecodeTool />
        <FeishuNotifySection defaultValues={settings} />
      </div>
    ),
  },
  {
    id: 'performance',
    titleKey: 'Performance',
    build: (settings: OperationsSettings) => (
      <PerformanceSection
        defaultValues={{
          'performance_setting.disk_cache_enabled':
            settings['performance_setting.disk_cache_enabled'] ?? false,
          'performance_setting.disk_cache_threshold_mb':
            settings['performance_setting.disk_cache_threshold_mb'] ?? 10,
          'performance_setting.disk_cache_max_size_mb':
            settings['performance_setting.disk_cache_max_size_mb'] ?? 1024,
          'performance_setting.disk_cache_path':
            settings['performance_setting.disk_cache_path'] ?? '',
          'performance_setting.monitor_enabled':
            settings['performance_setting.monitor_enabled'] ?? false,
          'performance_setting.monitor_cpu_threshold':
            settings['performance_setting.monitor_cpu_threshold'] ?? 90,
          'performance_setting.monitor_memory_threshold':
            settings['performance_setting.monitor_memory_threshold'] ?? 90,
          'performance_setting.monitor_disk_threshold':
            settings['performance_setting.monitor_disk_threshold'] ?? 95,
        }}
      />
    ),
  },
  {
    id: 'update-checker',
    titleKey: 'System maintenance',
    build: (
      _settings: OperationsSettings,
      currentVersion?: string | null,
      startTime?: number | null
    ) => (
      <UpdateCheckerSection
        currentVersion={currentVersion}
        startTime={startTime}
      />
    ),
  },
] as const

export type OperationsSectionId = (typeof OPERATIONS_SECTIONS)[number]['id']

const operationsRegistry = createSectionRegistry<
  OperationsSectionId,
  OperationsSettings,
  [string | null | undefined, number | null | undefined]
>({
  sections: OPERATIONS_SECTIONS,
  defaultSection: 'behavior',
  basePath: '/system-settings/operations',
  urlStyle: 'path',
})

export const OPERATIONS_SECTION_IDS = operationsRegistry.sectionIds
export const OPERATIONS_DEFAULT_SECTION = operationsRegistry.defaultSection
export const getOperationsSectionNavItems =
  operationsRegistry.getSectionNavItems
export const getOperationsSectionContent = operationsRegistry.getSectionContent
export const getOperationsSectionMeta = operationsRegistry.getSectionMeta
