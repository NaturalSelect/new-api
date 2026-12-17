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
  RetryTimes: 0,
  DefaultCollapseSidebar: false,
  DemoSiteEnabled: false,
  SelfUseModeEnabled: false,
  ChannelDisableThreshold: '',
  QuotaRemindThreshold: '',
  AutomaticDisableChannelEnabled: false,
  AutomaticEnableChannelEnabled: false,
  AutoBanChannelOnZeroBalance: true,
  AutomaticDisableKeywords: '',
  ContentPolicyWarningKeywords: '',
  AutomaticDisableStatusCodes: '401',
  AutomaticRetryStatusCodes:
    '100-199,300-399,401-407,409-499,500-503,505-523,525-599',
  'monitor_setting.auto_test_channel_enabled': false,
  'monitor_setting.auto_test_channel_minutes': 10,
  'monitor_setting.auto_test_disabled_channels_only': false,
  'monitor_setting.auto_ban_optimistic_minutes': 30,
  'monitor_setting.auto_unban_balance_threshold': 0,
  SMTPServer: '',
  SMTPPort: '',
  SMTPAccount: '',
  SMTPFrom: '',
  SMTPToken: '',
  SMTPSSLEnabled: false,
  SMTPForceAuthLogin: false,
  WorkerUrl: '',
  WorkerValidKey: '',
  WorkerAllowHttpImageRequestEnabled: false,
  CPAUrl: '',
  CPAManagementKey: '',
  CPASyncInterval: 180,
  CPATypeOrder: 'claude,codex',
  LogConsumeEnabled: false,
  'log_retention_setting.consume_days': 0,
  'log_retention_setting.warning_days': 0,
  'log_retention_setting.poe_days': 0,
  'performance_setting.disk_cache_enabled': false,
  'performance_setting.disk_cache_threshold_mb': 10,
  'performance_setting.disk_cache_max_size_mb': 1024,
  'performance_setting.disk_cache_path': '',
  'performance_setting.monitor_enabled': false,
  'performance_setting.monitor_cpu_threshold': 90,
  'performance_setting.monitor_memory_threshold': 90,
  'performance_setting.monitor_disk_threshold': 95,
  'performance_setting.log_level': 'auto',
  'performance_setting.log_max_files': 0,
  'perf_metrics_setting.enabled': true,
  'perf_metrics_setting.flush_interval': 5,
  'perf_metrics_setting.bucket_time': 'hour',
  'perf_metrics_setting.retention_days': 0,
  'traffic_capture_setting.enabled': false,
  'traffic_capture_setting.capture_upstream': true,
  'traffic_capture_setting.record_mode': 'all',
  'traffic_capture_setting.user_ids': [],
  'traffic_capture_setting.ttl_minutes': 1440,
  'traffic_capture_setting.retention_size_mb': 2048,
  'traffic_capture_setting.max_body_mb': 2,
  'poe_log_setting.enabled': false,
  'poe_log_setting.sync_interval': 300,
  'poe_log_setting.key_deduplicate': true,
  'poe_log_setting.free_models': [],
  'poe_log_setting.sync_to_consume_log': true,
  'poe_log_setting.sync_tokens': true,
  'intelligence_setting.enabled': false,
  'intelligence_setting.refresh_interval': 60,
  'intelligence_setting.auto_effort_enabled': false,
  'intelligence_setting.disabled_auto_efforts': [],
  'openrouter_catalog_setting.enabled': true,
  'openrouter_catalog_setting.refresh_interval': 360,
  'openrouter_catalog_setting.models_url':
    'https://openrouter.ai/api/v1/models',
  'openrouter_catalog_setting.proxy': '',
  'playground_setting.max_sessions_per_user': 500,
  'playground_setting.max_session_size_mb': 32,
  'playground_setting.session_ttl_days': 0,
  'playground_setting.image_model_keywords': [],
  'playground_setting.data_masking_enabled': false,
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
