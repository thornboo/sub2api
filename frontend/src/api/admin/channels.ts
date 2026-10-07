/**
 * Admin Channels API endpoints
 * Handles channel management for administrators
 */

import { apiClient } from '../client'
import type { BillingMode, ChannelStatus, BillingModelSource } from '@/constants/channel'
import { normalizeAvailableChannels, type UserAvailableChannel } from '@/api/channels'
import type { GroupPlatform } from '@/types'

export type { BillingMode } from '@/constants/channel'

export interface PricingInterval {
  id?: number
  min_tokens: number
  max_tokens: number | null
  tier_label: string
  input_price: number | null
  output_price: number | null
  cache_write_price: number | null
  cache_write_1h_price?: number | null
  cache_read_price: number | null
  input_multiplier: number | null
  output_multiplier: number | null
  cache_write_multiplier: number | null
  cache_read_multiplier: number | null
  per_request_price: number | null
  sort_order: number
}

export interface TimePricingRule {
  label: string
  start_time: string
  end_time: string
  multiplier: number
}

export interface TimePricing {
  enabled: boolean
  timezone: string
  default_label: string
  /** Missing on legacy records; billing treats omission as 1x. */
  default_multiplier?: number
  rules: TimePricingRule[]
  /** true means explicit windows apply only on Monday-Friday in the configured timezone. */
  weekdays_only?: boolean
}

export interface ChannelModelPricing {
  id?: number
  sort_order?: number // display order within the pricing entry's platform
  platform: string
  models: string[]
  billing_mode: BillingMode
  input_price: number | null
  output_price: number | null
  cache_write_price: number | null
  cache_write_1h_price?: number | null
  cache_read_price: number | null
  fast_multiplier?: number | null
  flex_multiplier?: number | null
  reasoning_effort_multipliers?: Record<string, number> | null
  image_input_price: number | null
  image_output_price: number | null
  per_request_price: number | null
  intervals: PricingInterval[]
  time_pricing?: TimePricing
  self_check_enabled_models: string[]
}

export interface AccountStatsPricingRule {
  id?: number
  name: string
  group_ids: number[]
  account_ids: number[]
  pricing: ChannelModelPricing[]
}

export interface Channel {
  id: number
  name: string
  description: string
  status: ChannelStatus
  billing_model_source: BillingModelSource
  restrict_models: boolean
  features_config?: Record<string, unknown>
  group_ids: number[]
  model_pricing: ChannelModelPricing[]
  model_mapping: Record<string, Record<string, string>> // platform → {src→dst}
  model_mapping_order?: Record<string, string[]> // platform → ordered source model keys (display only)
  apply_pricing_to_account_stats: boolean
  account_stats_pricing_rules: AccountStatsPricingRule[]
  created_at: string
  updated_at: string
}

export interface AdminAvailableChannel extends UserAvailableChannel {
  id: number
  status: ChannelStatus
}

export type ModelDeliveryStatus = 'deliverable' | 'partial' | 'no_endpoint' | 'no_route'
export type ModelDeliveryMode = 'native' | 'compatibility' | 'mixed'
export type ModelDeliveryProtocolStatus = 'available' | 'blocked'

export interface ChannelModelDeliveryEndpoint {
  protocol: string
  path: string
  mode: ModelDeliveryMode
  group_ids: number[]
}

export interface ChannelModelDeliveryRouteEndpoint {
  protocol: string
  path: string
  mode: ModelDeliveryMode
  source?: string
}

export interface ChannelModelDeliveryProtocolDecision {
  protocol: string
  path: string
  status: ModelDeliveryProtocolStatus
  mode?: ModelDeliveryMode
  channel_mapped_model?: string
  upstream_model?: string
  upstream_protocol?: string
  source?: string
  reason_codes: string[]
  group_ids?: number[]
}

export interface ChannelModelDeliveryRoute {
  account_id: number
  account_name: string
  channel_mapped_model: string
  upstream_model: string
  endpoints: ChannelModelDeliveryRouteEndpoint[]
  protocols: ChannelModelDeliveryProtocolDecision[]
}

export interface ChannelModelDeliveryGroup {
  id: number
  name: string
  platform: GroupPlatform
  status: Exclude<ModelDeliveryStatus, 'partial'>
  route_count: number
  routes: ChannelModelDeliveryRoute[]
  protocols: ChannelModelDeliveryProtocolDecision[]
}

export interface ChannelModelDelivery {
  name: string
  platform: GroupPlatform
  status: ModelDeliveryStatus
  deliverable_group_count: number
  total_group_count: number
  route_count: number
  endpoints: ChannelModelDeliveryEndpoint[]
  protocols: ChannelModelDeliveryProtocolDecision[]
  groups: ChannelModelDeliveryGroup[]
}

export interface ChannelModelDeliveryResponse {
  channel_id: number
  channel_name: string
  models: ChannelModelDelivery[]
  warnings: string[]
}

export interface CreateChannelRequest {
  name: string
  description?: string
  group_ids?: number[]
  model_pricing?: ChannelModelPricing[]
  model_mapping?: Record<string, Record<string, string>>
  model_mapping_order?: Record<string, string[]>
  billing_model_source?: string
  restrict_models?: boolean
  features_config?: Record<string, unknown>
  apply_pricing_to_account_stats?: boolean
  account_stats_pricing_rules?: AccountStatsPricingRule[]
}

export interface UpdateChannelRequest {
  name?: string
  description?: string
  status?: string
  group_ids?: number[]
  model_pricing?: ChannelModelPricing[]
  model_mapping?: Record<string, Record<string, string>>
  model_mapping_order?: Record<string, string[]>
  billing_model_source?: string
  restrict_models?: boolean
  features_config?: Record<string, unknown>
  apply_pricing_to_account_stats?: boolean
  account_stats_pricing_rules?: AccountStatsPricingRule[]
}

interface PaginatedResponse<T> {
  items: T[]
  total: number
}

/**
 * List channels with pagination
 */
export async function list(
  page: number = 1,
  pageSize: number = 20,
  filters?: {
    status?: string
    search?: string
    sort_by?: string
    sort_order?: 'asc' | 'desc'
  },
  options?: { signal?: AbortSignal }
): Promise<PaginatedResponse<Channel>> {
  const { data } = await apiClient.get<PaginatedResponse<Channel>>('/admin/channels', {
    params: {
      page,
      page_size: pageSize,
      ...filters
    },
    signal: options?.signal
  })
  return data
}

/**
 * Get channel by ID
 */
export async function getById(id: number): Promise<Channel> {
  const { data } = await apiClient.get<Channel>(`/admin/channels/${id}`)
  return data
}

export async function getModelDelivery(id: number): Promise<ChannelModelDeliveryResponse> {
  const { data } = await apiClient.get<ChannelModelDeliveryResponse>(`/admin/channels/${id}/model-delivery`)
  return data
}

/**
 * Create a new channel
 */
export async function create(req: CreateChannelRequest): Promise<Channel> {
  const { data } = await apiClient.post<Channel>('/admin/channels', req)
  return data
}

/**
 * Update a channel
 */
export async function update(id: number, req: UpdateChannelRequest): Promise<Channel> {
  const { data } = await apiClient.put<Channel>(`/admin/channels/${id}`, req)
  return data
}

/**
 * Delete a channel
 */
export async function remove(id: number): Promise<void> {
  await apiClient.delete(`/admin/channels/${id}`)
}

export interface ModelDefaultPricing {
  found: boolean
  input_price?: number    // per-token price
  output_price?: number
  cache_write_price?: number
  cache_write_1h_price?: number | null
  cache_read_price?: number
  image_input_price?: number
  image_output_price?: number
  reasoning_effort_multipliers?: Record<string, number> | null
}

export async function getModelDefaultPricing(model: string): Promise<ModelDefaultPricing> {
  const { data } = await apiClient.get<ModelDefaultPricing>('/admin/channels/model-pricing', {
    params: { model }
  })
  return data
}

/**
 * List the full admin-visible available-channel catalog for quotation/export.
 */
export async function getAvailableCatalog(options?: { signal?: AbortSignal }): Promise<AdminAvailableChannel[]> {
  const { data } = await apiClient.get<AdminAvailableChannel[]>('/admin/channels/available-catalog', {
    signal: options?.signal
  })
  return normalizeAvailableChannels(data)
}

export interface SyncPricingModelsResult {
  models: string[]
}

/**
 * Fetch the latest model names from the LiteLLM pricing catalog for the given platform
 */
export async function syncPricingModels(platform: string): Promise<SyncPricingModelsResult> {
  const { data } = await apiClient.get<SyncPricingModelsResult>('/admin/channels/pricing/sync-models', {
    params: { platform }
  })
  return data
}

const channelsAPI = {
  list,
  getById,
  getModelDelivery,
  create,
  update,
  remove,
  getModelDefaultPricing,
  getAvailableCatalog,
  syncPricingModels
}
export default channelsAPI
