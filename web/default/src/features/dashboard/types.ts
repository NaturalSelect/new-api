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
import type { TimeGranularity } from '@/lib/time'

// ============================================================================
// Quota & Usage Data Types
// ============================================================================

export interface QuotaDataItem {
  id?: number
  user_id?: number
  username?: string
  model_name?: string
  created_at: number
  token_used?: number
  count?: number
  quota?: number
}

// ============================================================================
// Uptime Monitoring Types
// ============================================================================

export interface UptimeMonitor {
  name: string
  uptime: number
  status: number
  group?: string
}

export interface UptimeGroupResult {
  categoryName: string
  monitors: UptimeMonitor[]
}

// ============================================================================
// Dashboard Filter Types
// ============================================================================

export interface DashboardFilters {
  start_timestamp?: Date
  end_timestamp?: Date
  time_granularity?: TimeGranularity
  username?: string
}

export type ConsumptionDistributionChartType = 'bar' | 'area'

export type ConsumptionDistributionMode = 'quota' | 'token'

export type ModelAnalyticsChartTab = 'trend' | 'proportion' | 'top'

export type TimeRangePresetValue =
  | 'today'
  | 'yesterday'
  | 'month'
  | '1d'
  | '7d'
  | '14d'
  | '29d'

export interface DashboardChartPreferences {
  version: number
  consumptionDistributionChart: ConsumptionDistributionChartType
  consumptionDistributionMode: ConsumptionDistributionMode
  modelAnalyticsChart: ModelAnalyticsChartTab
  defaultTimeRange: TimeRangePresetValue
  defaultTimeGranularity: TimeGranularity
}

// ============================================================================
// API Info Types
// ============================================================================

export interface ApiInfoItem {
  url: string
  route: string
  description: string
  color: string
}

export interface PingStatus {
  latency: number | null
  testing: boolean
  error: boolean
}

export type PingStatusMap = Record<string, PingStatus>

// ============================================================================
// Chart Types
// ============================================================================

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type VChartSpec = Record<string, any>

export interface ProcessedChartData {
  spec_pie: VChartSpec
  spec_line: VChartSpec
  spec_area: VChartSpec
  spec_model_line: VChartSpec
  spec_rank_bar: VChartSpec
  totalQuotaDisplay: string
  totalCountDisplay: string
}

export interface ProcessedUserChartData {
  spec_user_rank: VChartSpec
  spec_user_trend: VChartSpec
}

export interface TokenDistributionDataItem {
  created_at: number
  model_name: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  count: number
}

export interface ProcessedTokenDistributionChartData {
  spec_line: VChartSpec
  spec_area: VChartSpec
  totalTokensDisplay: string
}

export interface KeyDistributionDataItem {
  token_id: number
  token_name: string
  model_name: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  total_tokens: number
  count: number
  quota: number
}

// ============================================================================
// Model Intelligence Types
// ============================================================================

export interface IntelligenceScoreItem {
  model: string
  effort: string
  iq: number
  passed: number
  valid_tasks: number
  average_price_usd: number
  average_minutes: number
  latest_graded_at: string
}

export interface ProcessedIntelligenceChartData {
  spec_intelligence_line: VChartSpec
}

// ============================================================================
// CPA Credential Usage Types
// ============================================================================

export interface CPAUsageWindow {
  percent: number
  reset_at: string
}

export interface CPAUsageItem {
  id: string
  name: string
  type: string
  group?: string
  usage_7d?: CPAUsageWindow
  usage_5h?: CPAUsageWindow
  usage_monthly?: CPAUsageWindow
  observed_at: string
}

export interface OCGOUsageWindow {
  status: string
  percent: number
  reset_at: string
}

export interface OCGOUsageItem {
  id: string
  channel_id: number
  name: string
  rolling?: OCGOUsageWindow
  weekly?: OCGOUsageWindow
  monthly?: OCGOUsageWindow
  error?: string
}

// ============================================================================
// Announcement Types
// ============================================================================

export interface AnnouncementItem {
  id?: number
  content: string
  publishDate?: string
  type?: 'default' | 'ongoing' | 'success' | 'warning' | 'error'
  extra?: string
}

// ============================================================================
// FAQ Types
// ============================================================================

export interface FAQItem {
  id?: number
  question: string
  answer: string
}
