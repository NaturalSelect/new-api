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
import type {
  TierPreview,
  TierPreviewRequest,
  TierSyncState,
  TierSyncUpdate,
} from './models/service-tier-sync-helpers'
import type {
  ConfirmPaymentComplianceResponse,
  DeleteLogsResponse,
  FetchUpstreamRatiosRequest,
  SystemOptionsResponse,
  TrafficCaptureStatsResponse,
  UpdateOptionRequest,
  UpdateOptionResponse,
  UpstreamChannelsResponse,
  UpstreamRatiosResponse,
} from './types'

export async function getSystemOptions() {
  const res = await api.get<SystemOptionsResponse>('/api/option/')
  return res.data
}

export async function updateSystemOption(request: UpdateOptionRequest) {
  const res = await api.put<UpdateOptionResponse>('/api/option/', request)
  return res.data
}

export async function confirmPaymentCompliance() {
  const res = await api.post<ConfirmPaymentComplianceResponse>(
    '/api/option/payment_compliance',
    { confirmed: true }
  )
  return res.data
}

export async function deleteLogsBefore(targetTimestamp: number) {
  const res = await api.delete<DeleteLogsResponse>('/api/log/', {
    params: { target_timestamp: targetTimestamp },
  })
  return res.data
}

export async function getTrafficCaptureStats() {
  const res = await api.get<TrafficCaptureStatsResponse>(
    '/api/traffic_capture/stats'
  )
  return res.data
}

export async function clearTrafficCapture() {
  const res = await api.delete<DeleteLogsResponse>('/api/traffic_capture/')
  return res.data
}

export async function resetModelRatios() {
  const res = await api.post<UpdateOptionResponse>(
    '/api/option/rest_model_ratio'
  )
  return res.data
}

export async function getUpstreamChannels() {
  const res = await api.get<UpstreamChannelsResponse>(
    '/api/ratio_sync/channels'
  )
  return res.data
}

const tierSyncPath = '/api/ratio_sync/service_tier'

type TierResponse<T> = { success: boolean; message: string; data: T }

function tierData<T>({ success, message, data }: TierResponse<T>) {
  if (!success) throw new Error(message)
  return data
}

export async function getServiceTierSync() {
  const res = await api.get<TierResponse<TierSyncState>>(tierSyncPath)
  return tierData(res.data)
}

export async function previewServiceTierSync(
  request: TierPreviewRequest,
  signal: AbortSignal
) {
  const res = await api.post<TierResponse<TierPreview>>(
    `${tierSyncPath}/preview`,
    request,
    { signal, skipBusinessError: true, skipErrorHandler: true }
  )
  return tierData(res.data)
}

export async function applyServiceTierSync(request: TierSyncUpdate) {
  const res = await api.post<TierResponse<TierSyncState>>(
    `${tierSyncPath}/apply`,
    request
  )
  return tierData(res.data)
}

export async function fetchUpstreamRatios(request: FetchUpstreamRatiosRequest) {
  const res = await api.post<UpstreamRatiosResponse>(
    '/api/ratio_sync/fetch',
    request
  )
  return res.data
}
