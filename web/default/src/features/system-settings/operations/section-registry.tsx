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
import { CPASettingsSection } from '../integrations/cpa-settings-section'
import { EmailSettingsSection } from '../integrations/email-settings-section'
import { IntelligenceSettingsSection } from '../integrations/intelligence-settings-section'
import { MonitoringSettingsSection } from '../integrations/monitoring-settings-section'
import { OpenRouterCatalogSettingsSection } from '../integrations/openrouter-catalog-settings-section'
import { PoeLogSettingsSection } from '../integrations/poe-log-settings-section'
import { WorkerSettingsSection } from '../integrations/worker-settings-section'
import { LogSettingsSection } from '../maintenance/log-settings-section'
import { PerformanceSection } from '../maintenance/performance-section'
import { PlaygroundSettingsSection } from '../maintenance/playground-section'
import { TrafficCaptureSection } from '../maintenance/traffic-capture-section'
import { UpdateCheckerSection } from '../maintenance/update-checker-section'
import type { OperationsSettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'

const OPERATIONS_SECTIONS = [
  {
    id: 'behavior',
    titleKey: 'System Behavior',
    build: (settings: OperationsSettings) => (
      <SystemBehaviorSection
        defaultValues={{
          RetryTimes: settings.RetryTimes,
          DefaultCollapseSidebar: settings.DefaultCollapseSidebar,
          DemoSiteEnabled: settings.DemoSiteEnabled,
          SelfUseModeEnabled: settings.SelfUseModeEnabled,
        }}
      />
    ),
  },
  {
    id: 'monitoring',
    titleKey: 'Monitoring & Alerts',
    build: (settings: OperationsSettings) => (
      <MonitoringSettingsSection
        defaultValues={{
          ChannelDisableThreshold: settings.ChannelDisableThreshold,
          QuotaRemindThreshold: settings.QuotaRemindThreshold,
          AutomaticDisableChannelEnabled:
            settings.AutomaticDisableChannelEnabled,
          AutomaticEnableChannelEnabled: settings.AutomaticEnableChannelEnabled,
          AutoBanChannelOnZeroBalance: settings.AutoBanChannelOnZeroBalance,
          AutomaticDisableKeywords: settings.AutomaticDisableKeywords,
          ContentPolicyWarningKeywords: settings.ContentPolicyWarningKeywords,
          AutomaticDisableStatusCodes: settings.AutomaticDisableStatusCodes,
          AutomaticRetryStatusCodes: settings.AutomaticRetryStatusCodes,
          'monitor_setting.auto_test_channel_enabled':
            settings['monitor_setting.auto_test_channel_enabled'],
          'monitor_setting.auto_test_channel_minutes':
            settings['monitor_setting.auto_test_channel_minutes'],
          'monitor_setting.auto_test_disabled_channels_only':
            settings['monitor_setting.auto_test_disabled_channels_only'],
          'monitor_setting.auto_ban_optimistic_minutes':
            settings['monitor_setting.auto_ban_optimistic_minutes'],
          'monitor_setting.auto_unban_balance_threshold':
            settings['monitor_setting.auto_unban_balance_threshold'],
        }}
      />
    ),
  },
  {
    id: 'email',
    titleKey: 'SMTP Email',
    build: (settings: OperationsSettings) => (
      <EmailSettingsSection
        defaultValues={{
          SMTPServer: settings.SMTPServer,
          SMTPPort: settings.SMTPPort,
          SMTPAccount: settings.SMTPAccount,
          SMTPFrom: settings.SMTPFrom,
          SMTPToken: settings.SMTPToken,
          SMTPSSLEnabled: settings.SMTPSSLEnabled,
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
    id: 'cpa',
    titleKey: 'CPA Service',
    build: (settings: OperationsSettings) => (
      <CPASettingsSection
        defaultValues={{
          CPAUrl: settings.CPAUrl,
          CPAManagementKey: settings.CPAManagementKey,
          CPASyncInterval: settings.CPASyncInterval,
          CPATypeOrder: settings.CPATypeOrder,
        }}
      />
    ),
  },
  {
    id: 'poe-log',
    titleKey: 'Poe Log Sync',
    build: (settings: OperationsSettings) => (
      <PoeLogSettingsSection
        defaultValues={{
          'poe_log_setting.enabled': settings['poe_log_setting.enabled'] ?? false,
          'poe_log_setting.sync_interval': settings['poe_log_setting.sync_interval'] ?? 300,
          'poe_log_setting.key_deduplicate': settings['poe_log_setting.key_deduplicate'] ?? true,
          'poe_log_setting.free_models': settings['poe_log_setting.free_models'] ?? [],
          'poe_log_setting.sync_to_consume_log': settings['poe_log_setting.sync_to_consume_log'] ?? true,
          'poe_log_setting.sync_tokens': settings['poe_log_setting.sync_tokens'] ?? true,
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
          'log_retention_setting.consume_days':
            settings['log_retention_setting.consume_days'] ?? 0,
          'log_retention_setting.warning_days':
            settings['log_retention_setting.warning_days'] ?? 0,
          'log_retention_setting.poe_days':
            settings['log_retention_setting.poe_days'] ?? 0,
        }}
      />
    ),
  },
  {
    id: 'intelligence',
    titleKey: 'Intelligence Sync',
    build: (settings: OperationsSettings) => (
      <IntelligenceSettingsSection
        defaultValues={{
          'intelligence_setting.enabled':
            settings['intelligence_setting.enabled'] ?? false,
          'intelligence_setting.refresh_interval':
            settings['intelligence_setting.refresh_interval'] ?? 60,
          'intelligence_setting.auto_effort_enabled':
            settings['intelligence_setting.auto_effort_enabled'] ?? false,
          'intelligence_setting.disabled_auto_efforts':
            settings['intelligence_setting.disabled_auto_efforts'] ?? [],
        }}
      />
    ),
  },
  {
    id: 'openrouter-catalog',
    titleKey: 'OpenRouter Model Metadata',
    build: (settings: OperationsSettings) => (
      <OpenRouterCatalogSettingsSection
        defaultValues={{
          'openrouter_catalog_setting.enabled':
            settings['openrouter_catalog_setting.enabled'] ?? true,
          'openrouter_catalog_setting.refresh_interval':
            settings['openrouter_catalog_setting.refresh_interval'] ?? 360,
          'openrouter_catalog_setting.models_url':
            settings['openrouter_catalog_setting.models_url'] ??
            'https://openrouter.ai/api/v1/models',
          'openrouter_catalog_setting.proxy':
            settings['openrouter_catalog_setting.proxy'] ?? '',
        }}
      />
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
          'performance_setting.log_level':
            settings['performance_setting.log_level'] ?? 'auto',
          'performance_setting.log_max_files':
            settings['performance_setting.log_max_files'] ?? 0,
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
    id: 'traffic-capture',
    titleKey: 'Traffic Capture',
    build: (settings: OperationsSettings) => (
      <TrafficCaptureSection
        defaultValues={{
          'traffic_capture_setting.enabled':
            settings['traffic_capture_setting.enabled'] ?? false,
          'traffic_capture_setting.capture_upstream':
            settings['traffic_capture_setting.capture_upstream'] ?? true,
          'traffic_capture_setting.record_mode':
            settings['traffic_capture_setting.record_mode'] ?? 'all',
          'traffic_capture_setting.user_ids':
            settings['traffic_capture_setting.user_ids'] ?? [],
          'traffic_capture_setting.ttl_minutes':
            settings['traffic_capture_setting.ttl_minutes'] ?? 1440,
          'traffic_capture_setting.retention_size_mb':
            settings['traffic_capture_setting.retention_size_mb'] ?? 2048,
          'traffic_capture_setting.max_body_mb':
            settings['traffic_capture_setting.max_body_mb'] ?? 2,
        }}
      />
    ),
  },
  {
    id: 'playground',
    titleKey: 'Playground Sessions',
    build: (settings: OperationsSettings) => (
      <PlaygroundSettingsSection
        defaultValues={{
          'playground_setting.max_sessions_per_user':
            settings['playground_setting.max_sessions_per_user'] ?? 500,
          'playground_setting.max_session_size_mb':
            settings['playground_setting.max_session_size_mb'] ?? 32,
          'playground_setting.session_ttl_days':
            settings['playground_setting.session_ttl_days'] ?? 0,
          'playground_setting.image_model_keywords':
            settings['playground_setting.image_model_keywords'] ?? [],
          'playground_setting.data_masking_enabled':
            settings['playground_setting.data_masking_enabled'] ?? false,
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
