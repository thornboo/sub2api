package admin

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// ChannelHandler handles admin channel management
type ChannelHandler struct {
	channelService *service.ChannelService
	billingService *service.BillingService
	pricingService *service.PricingService
	modelDelivery  *service.ModelDeliveryService
}

// NewChannelHandler creates a new admin channel handler
func NewChannelHandler(channelService *service.ChannelService, billingService *service.BillingService, pricingService *service.PricingService, modelDelivery *service.ModelDeliveryService) *ChannelHandler {
	return &ChannelHandler{channelService: channelService, billingService: billingService, pricingService: pricingService, modelDelivery: modelDelivery}
}

// --- Request / Response types ---

type createChannelRequest struct {
	Name                       string                           `json:"name" binding:"required,max=100"`
	Description                string                           `json:"description"`
	GroupIDs                   []int64                          `json:"group_ids"`
	ModelPricing               []channelModelPricingRequest     `json:"model_pricing"`
	ModelMapping               map[string]map[string]string     `json:"model_mapping"`
	ModelMappingOrder          map[string][]string              `json:"model_mapping_order"`
	BillingModelSource         string                           `json:"billing_model_source" binding:"omitempty,oneof=requested upstream channel_mapped response_model"`
	RestrictModels             bool                             `json:"restrict_models"`
	Features                   string                           `json:"features"`
	FeaturesConfig             map[string]any                   `json:"features_config"`
	ApplyPricingToAccountStats bool                             `json:"apply_pricing_to_account_stats"`
	AccountStatsPricingRules   []accountStatsPricingRuleRequest `json:"account_stats_pricing_rules"`
}

type updateChannelRequest struct {
	Name                       string                            `json:"name" binding:"omitempty,max=100"`
	Description                *string                           `json:"description"`
	Status                     string                            `json:"status" binding:"omitempty,oneof=active disabled"`
	GroupIDs                   *[]int64                          `json:"group_ids"`
	ModelPricing               *[]channelModelPricingRequest     `json:"model_pricing"`
	ModelMapping               map[string]map[string]string      `json:"model_mapping"`
	ModelMappingOrder          map[string][]string               `json:"model_mapping_order"`
	BillingModelSource         string                            `json:"billing_model_source" binding:"omitempty,oneof=requested upstream channel_mapped response_model"`
	RestrictModels             *bool                             `json:"restrict_models"`
	Features                   *string                           `json:"features"`
	FeaturesConfig             map[string]any                    `json:"features_config"`
	ApplyPricingToAccountStats *bool                             `json:"apply_pricing_to_account_stats"`
	AccountStatsPricingRules   *[]accountStatsPricingRuleRequest `json:"account_stats_pricing_rules"`
}

type channelModelPricingRequest struct {
	SortOrder                  *int                     `json:"sort_order" binding:"omitempty,min=0"`
	Platform                   string                   `json:"platform" binding:"omitempty,max=50"`
	Models                     []string                 `json:"models" binding:"required,min=1,max=100"`
	BillingMode                string                   `json:"billing_mode" binding:"omitempty,oneof=token per_request image"`
	InputPrice                 *float64                 `json:"input_price" binding:"omitempty,min=0"`
	OutputPrice                *float64                 `json:"output_price" binding:"omitempty,min=0"`
	CacheWritePrice            *float64                 `json:"cache_write_price" binding:"omitempty,min=0"`
	CacheWrite1hPrice          *float64                 `json:"cache_write_1h_price" binding:"omitempty,min=0"`
	CacheReadPrice             *float64                 `json:"cache_read_price" binding:"omitempty,min=0"`
	FastMultiplier             *float64                 `json:"fast_multiplier" binding:"omitempty,gt=0"`
	FlexMultiplier             *float64                 `json:"flex_multiplier" binding:"omitempty,gt=0"`
	ReasoningEffortMultipliers map[string]float64       `json:"reasoning_effort_multipliers"`
	ImageInputPrice            *float64                 `json:"image_input_price" binding:"omitempty,min=0"`
	ImageOutputPrice           *float64                 `json:"image_output_price" binding:"omitempty,min=0"`
	PerRequestPrice            *float64                 `json:"per_request_price" binding:"omitempty,min=0"`
	Intervals                  []pricingIntervalRequest `json:"intervals"`
	TimePricing                *service.TimePricing     `json:"time_pricing,omitempty"`
	SelfCheckEnabledModels     []string                 `json:"self_check_enabled_models" binding:"omitempty,max=100"`
}

type pricingIntervalRequest struct {
	MinTokens            int      `json:"min_tokens"`
	MaxTokens            *int     `json:"max_tokens"`
	TierLabel            string   `json:"tier_label"`
	InputPrice           *float64 `json:"input_price"`
	OutputPrice          *float64 `json:"output_price"`
	CacheWritePrice      *float64 `json:"cache_write_price"`
	CacheWrite1hPrice    *float64 `json:"cache_write_1h_price"`
	CacheReadPrice       *float64 `json:"cache_read_price"`
	InputMultiplier      *float64 `json:"input_multiplier" binding:"omitempty,gt=0"`
	OutputMultiplier     *float64 `json:"output_multiplier" binding:"omitempty,gt=0"`
	CacheWriteMultiplier *float64 `json:"cache_write_multiplier" binding:"omitempty,gt=0"`
	CacheReadMultiplier  *float64 `json:"cache_read_multiplier" binding:"omitempty,gt=0"`
	PerRequestPrice      *float64 `json:"per_request_price"`
	SortOrder            int      `json:"sort_order"`
}

type accountStatsPricingRuleRequest struct {
	Name       string                       `json:"name"`
	GroupIDs   []int64                      `json:"group_ids"`
	AccountIDs []int64                      `json:"account_ids"`
	Pricing    []channelModelPricingRequest `json:"pricing"`
}

type channelResponse struct {
	ID                         int64                             `json:"id"`
	Name                       string                            `json:"name"`
	Description                string                            `json:"description"`
	Status                     string                            `json:"status"`
	BillingModelSource         string                            `json:"billing_model_source"`
	RestrictModels             bool                              `json:"restrict_models"`
	Features                   string                            `json:"features"`
	FeaturesConfig             map[string]any                    `json:"features_config"`
	GroupIDs                   []int64                           `json:"group_ids"`
	ModelPricing               []channelModelPricingResponse     `json:"model_pricing"`
	ModelMapping               map[string]map[string]string      `json:"model_mapping"`
	ModelMappingOrder          map[string][]string               `json:"model_mapping_order"`
	ApplyPricingToAccountStats bool                              `json:"apply_pricing_to_account_stats"`
	AccountStatsPricingRules   []accountStatsPricingRuleResponse `json:"account_stats_pricing_rules"`
	CreatedAt                  string                            `json:"created_at"`
	UpdatedAt                  string                            `json:"updated_at"`
}

type availableCatalogGroupResponse struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	Platform         string  `json:"platform"`
	SubscriptionType string  `json:"subscription_type"`
	SortOrder        int     `json:"sort_order"`
	RateMultiplier   float64 `json:"rate_multiplier"`
	IsExclusive      bool    `json:"is_exclusive"`
}

type availableCatalogPricingResponse struct {
	BillingMode                string                             `json:"billing_mode"`
	InputPrice                 *float64                           `json:"input_price"`
	OutputPrice                *float64                           `json:"output_price"`
	CacheWritePrice            *float64                           `json:"cache_write_price"`
	CacheReadPrice             *float64                           `json:"cache_read_price"`
	ReasoningEffortMultipliers map[string]float64                 `json:"reasoning_effort_multipliers,omitempty"`
	ImageOutputPrice           *float64                           `json:"image_output_price"`
	PerRequestPrice            *float64                           `json:"per_request_price"`
	Intervals                  []availableCatalogIntervalResponse `json:"intervals"`
	TimePricing                *service.TimePricing               `json:"time_pricing,omitempty"`
}

type availableCatalogIntervalResponse struct {
	MinTokens       int      `json:"min_tokens"`
	MaxTokens       *int     `json:"max_tokens"`
	TierLabel       string   `json:"tier_label,omitempty"`
	InputPrice      *float64 `json:"input_price"`
	OutputPrice     *float64 `json:"output_price"`
	CacheWritePrice *float64 `json:"cache_write_price"`
	CacheReadPrice  *float64 `json:"cache_read_price"`
	PerRequestPrice *float64 `json:"per_request_price"`
}

type availableCatalogModelResponse struct {
	Name          string                           `json:"name"`
	Platform      string                           `json:"platform"`
	Pricing       *availableCatalogPricingResponse `json:"pricing"`
	RouteGroupIDs []int64                          `json:"route_group_ids"`
}

type availableCatalogPlatformSectionResponse struct {
	Platform        string                          `json:"platform"`
	Groups          []availableCatalogGroupResponse `json:"groups"`
	SupportedModels []availableCatalogModelResponse `json:"supported_models"`
}

type availableCatalogChannelResponse struct {
	ID          int64                                     `json:"id"`
	Name        string                                    `json:"name"`
	Description string                                    `json:"description"`
	Status      string                                    `json:"status"`
	Platforms   []availableCatalogPlatformSectionResponse `json:"platforms"`
}

type channelModelDeliveryEndpointResponse struct {
	Protocol string  `json:"protocol"`
	Path     string  `json:"path"`
	Mode     string  `json:"mode"`
	GroupIDs []int64 `json:"group_ids"`
}

type channelModelDeliveryRouteEndpointResponse struct {
	Protocol string `json:"protocol"`
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Source   string `json:"source,omitempty"`
}

type channelModelDeliveryProtocolDecisionResponse struct {
	Protocol           string   `json:"protocol"`
	Path               string   `json:"path"`
	Status             string   `json:"status"`
	Mode               string   `json:"mode,omitempty"`
	ChannelMappedModel string   `json:"channel_mapped_model,omitempty"`
	UpstreamModel      string   `json:"upstream_model,omitempty"`
	UpstreamProtocol   string   `json:"upstream_protocol,omitempty"`
	Source             string   `json:"source,omitempty"`
	ReasonCodes        []string `json:"reason_codes"`
	GroupIDs           []int64  `json:"group_ids,omitempty"`
}

type channelModelDeliveryRouteResponse struct {
	AccountID          int64                                          `json:"account_id"`
	AccountName        string                                         `json:"account_name"`
	ChannelMappedModel string                                         `json:"channel_mapped_model"`
	UpstreamModel      string                                         `json:"upstream_model"`
	Endpoints          []channelModelDeliveryRouteEndpointResponse    `json:"endpoints"`
	Protocols          []channelModelDeliveryProtocolDecisionResponse `json:"protocols"`
}

type channelModelDeliveryGroupResponse struct {
	ID         int64                                          `json:"id"`
	Name       string                                         `json:"name"`
	Platform   string                                         `json:"platform"`
	Status     string                                         `json:"status"`
	RouteCount int                                            `json:"route_count"`
	Routes     []channelModelDeliveryRouteResponse            `json:"routes"`
	Protocols  []channelModelDeliveryProtocolDecisionResponse `json:"protocols"`
}

type channelModelDeliveryResponse struct {
	Name                  string                                         `json:"name"`
	Platform              string                                         `json:"platform"`
	Status                string                                         `json:"status"`
	DeliverableGroupCount int                                            `json:"deliverable_group_count"`
	TotalGroupCount       int                                            `json:"total_group_count"`
	RouteCount            int                                            `json:"route_count"`
	Endpoints             []channelModelDeliveryEndpointResponse         `json:"endpoints"`
	Protocols             []channelModelDeliveryProtocolDecisionResponse `json:"protocols"`
	Groups                []channelModelDeliveryGroupResponse            `json:"groups"`
}

type channelModelPricingResponse struct {
	ID                         int64                     `json:"id"`
	SortOrder                  int                       `json:"sort_order"`
	Platform                   string                    `json:"platform"`
	Models                     []string                  `json:"models"`
	BillingMode                string                    `json:"billing_mode"`
	InputPrice                 *float64                  `json:"input_price"`
	OutputPrice                *float64                  `json:"output_price"`
	CacheWritePrice            *float64                  `json:"cache_write_price"`
	CacheWrite1hPrice          *float64                  `json:"cache_write_1h_price"`
	CacheReadPrice             *float64                  `json:"cache_read_price"`
	FastMultiplier             *float64                  `json:"fast_multiplier"`
	FlexMultiplier             *float64                  `json:"flex_multiplier"`
	ReasoningEffortMultipliers map[string]float64        `json:"reasoning_effort_multipliers"`
	ImageInputPrice            *float64                  `json:"image_input_price"`
	ImageOutputPrice           *float64                  `json:"image_output_price"`
	PerRequestPrice            *float64                  `json:"per_request_price"`
	Intervals                  []pricingIntervalResponse `json:"intervals"`
	TimePricing                *service.TimePricing      `json:"time_pricing,omitempty"`
	SelfCheckEnabledModels     []string                  `json:"self_check_enabled_models"`
}

type pricingIntervalResponse struct {
	ID                   int64    `json:"id"`
	MinTokens            int      `json:"min_tokens"`
	MaxTokens            *int     `json:"max_tokens"`
	TierLabel            string   `json:"tier_label,omitempty"`
	InputPrice           *float64 `json:"input_price"`
	OutputPrice          *float64 `json:"output_price"`
	CacheWritePrice      *float64 `json:"cache_write_price"`
	CacheWrite1hPrice    *float64 `json:"cache_write_1h_price"`
	CacheReadPrice       *float64 `json:"cache_read_price"`
	InputMultiplier      *float64 `json:"input_multiplier"`
	OutputMultiplier     *float64 `json:"output_multiplier"`
	CacheWriteMultiplier *float64 `json:"cache_write_multiplier"`
	CacheReadMultiplier  *float64 `json:"cache_read_multiplier"`
	PerRequestPrice      *float64 `json:"per_request_price"`
	SortOrder            int      `json:"sort_order"`
}

type accountStatsPricingRuleResponse struct {
	ID         int64                         `json:"id"`
	Name       string                        `json:"name"`
	GroupIDs   []int64                       `json:"group_ids"`
	AccountIDs []int64                       `json:"account_ids"`
	Pricing    []channelModelPricingResponse `json:"pricing"`
}

func channelToResponse(ch *service.Channel) *channelResponse {
	if ch == nil {
		return nil
	}
	resp := &channelResponse{
		ID:                ch.ID,
		Name:              ch.Name,
		Description:       ch.Description,
		Status:            ch.Status,
		RestrictModels:    ch.RestrictModels,
		Features:          ch.Features,
		FeaturesConfig:    ch.FeaturesConfig,
		GroupIDs:          ch.GroupIDs,
		ModelMapping:      ch.ModelMapping,
		ModelMappingOrder: ch.ModelMappingOrder,
		CreatedAt:         ch.CreatedAt.Format("2006-01-02T15:04:05Z"),
		UpdatedAt:         ch.UpdatedAt.Format("2006-01-02T15:04:05Z"),
	}
	resp.BillingModelSource = ch.BillingModelSource
	if resp.GroupIDs == nil {
		resp.GroupIDs = []int64{}
	}
	if resp.ModelMapping == nil {
		resp.ModelMapping = map[string]map[string]string{}
	}
	if resp.ModelMappingOrder == nil {
		resp.ModelMappingOrder = map[string][]string{}
	}

	resp.ModelPricing = make([]channelModelPricingResponse, 0, len(ch.ModelPricing))
	for _, p := range ch.ModelPricing {
		resp.ModelPricing = append(resp.ModelPricing, pricingToResponse(&p))
	}

	resp.ApplyPricingToAccountStats = ch.ApplyPricingToAccountStats
	resp.AccountStatsPricingRules = make([]accountStatsPricingRuleResponse, 0, len(ch.AccountStatsPricingRules))
	for _, rule := range ch.AccountStatsPricingRules {
		ruleResp := accountStatsPricingRuleResponse{
			ID:         rule.ID,
			Name:       rule.Name,
			GroupIDs:   rule.GroupIDs,
			AccountIDs: rule.AccountIDs,
			Pricing:    make([]channelModelPricingResponse, 0, len(rule.Pricing)),
		}
		if ruleResp.GroupIDs == nil {
			ruleResp.GroupIDs = []int64{}
		}
		if ruleResp.AccountIDs == nil {
			ruleResp.AccountIDs = []int64{}
		}
		for i := range rule.Pricing {
			ruleResp.Pricing = append(ruleResp.Pricing, pricingToResponse(&rule.Pricing[i]))
		}
		resp.AccountStatsPricingRules = append(resp.AccountStatsPricingRules, ruleResp)
	}

	return resp
}

func pricingToResponse(p *service.ChannelModelPricing) channelModelPricingResponse {
	models := p.Models
	if models == nil {
		models = []string{}
	}
	selfCheckEnabledModels := p.SelfCheckEnabledModels
	if selfCheckEnabledModels == nil {
		selfCheckEnabledModels = []string{}
	}
	billingMode := string(p.BillingMode)
	if billingMode == "" {
		billingMode = string(service.BillingModeToken)
	}
	platform := p.Platform
	if platform == "" {
		platform = service.PlatformAnthropic
	}
	intervals := make([]pricingIntervalResponse, 0, len(p.Intervals))
	for _, iv := range p.Intervals {
		intervals = append(intervals, intervalToResponse(iv))
	}
	return channelModelPricingResponse{
		ID:                         p.ID,
		SortOrder:                  p.SortOrder,
		Platform:                   platform,
		Models:                     models,
		BillingMode:                billingMode,
		InputPrice:                 p.InputPrice,
		OutputPrice:                p.OutputPrice,
		CacheWritePrice:            p.CacheWritePrice,
		CacheWrite1hPrice:          p.CacheWrite1hPrice,
		CacheReadPrice:             p.CacheReadPrice,
		FastMultiplier:             p.FastMultiplier,
		FlexMultiplier:             p.FlexMultiplier,
		ReasoningEffortMultipliers: p.ReasoningEffortMultipliers,
		ImageInputPrice:            p.ImageInputPrice,
		ImageOutputPrice:           p.ImageOutputPrice,
		PerRequestPrice:            p.PerRequestPrice,
		Intervals:                  intervals,
		TimePricing:                p.TimePricing,
		SelfCheckEnabledModels:     selfCheckEnabledModels,
	}
}

func intervalToResponse(iv service.PricingInterval) pricingIntervalResponse {
	return pricingIntervalResponse{
		ID:                   iv.ID,
		MinTokens:            iv.MinTokens,
		MaxTokens:            iv.MaxTokens,
		TierLabel:            iv.TierLabel,
		InputPrice:           iv.InputPrice,
		OutputPrice:          iv.OutputPrice,
		CacheWritePrice:      iv.CacheWritePrice,
		CacheWrite1hPrice:    iv.CacheWrite1hPrice,
		CacheReadPrice:       iv.CacheReadPrice,
		InputMultiplier:      iv.InputMultiplier,
		OutputMultiplier:     iv.OutputMultiplier,
		CacheWriteMultiplier: iv.CacheWriteMultiplier,
		CacheReadMultiplier:  iv.CacheReadMultiplier,
		PerRequestPrice:      iv.PerRequestPrice,
		SortOrder:            iv.SortOrder,
	}
}

func availableCatalogToResponse(ch service.AvailableChannel) availableCatalogChannelResponse {
	sections := buildAvailableCatalogPlatformSections(ch)
	if sections == nil {
		sections = []availableCatalogPlatformSectionResponse{}
	}
	return availableCatalogChannelResponse{
		ID:          ch.ID,
		Name:        ch.Name,
		Description: ch.Description,
		Status:      ch.Status,
		Platforms:   sections,
	}
}

func buildAvailableCatalogPlatformSections(ch service.AvailableChannel) []availableCatalogPlatformSectionResponse {
	groupsByPlatform := make(map[string][]availableCatalogGroupResponse, 4)
	for _, group := range ch.Groups {
		if group.Platform == "" {
			continue
		}
		groupsByPlatform[group.Platform] = append(groupsByPlatform[group.Platform], availableCatalogGroupResponse{
			ID:               group.ID,
			Name:             group.Name,
			Platform:         group.Platform,
			SubscriptionType: group.SubscriptionType,
			SortOrder:        group.SortOrder,
			RateMultiplier:   group.RateMultiplier,
			IsExclusive:      group.IsExclusive,
		})
	}

	platformSet := make(map[string]struct{}, len(groupsByPlatform)+len(ch.SupportedModels))
	for platform := range groupsByPlatform {
		platformSet[platform] = struct{}{}
	}
	for _, model := range ch.SupportedModels {
		if model.Platform == "" {
			continue
		}
		platformSet[model.Platform] = struct{}{}
	}
	if len(platformSet) == 0 {
		return nil
	}

	platforms := make([]string, 0, len(platformSet))
	for platform := range platformSet {
		platforms = append(platforms, platform)
	}
	sort.Strings(platforms)

	sections := make([]availableCatalogPlatformSectionResponse, 0, len(platforms))
	for _, platform := range platforms {
		groups := groupsByPlatform[platform]
		if groups == nil {
			groups = []availableCatalogGroupResponse{}
		}
		sort.SliceStable(groups, func(i, j int) bool {
			if groups[i].SortOrder == groups[j].SortOrder {
				return groups[i].ID < groups[j].ID
			}
			return groups[i].SortOrder < groups[j].SortOrder
		})
		sections = append(sections, availableCatalogPlatformSectionResponse{
			Platform:        platform,
			Groups:          groups,
			SupportedModels: availableCatalogSupportedModels(ch.SupportedModels, platform),
		})
	}
	return sections
}

func availableCatalogSupportedModels(src []service.SupportedModel, platform string) []availableCatalogModelResponse {
	models := make([]availableCatalogModelResponse, 0, len(src))
	for i := range src {
		model := src[i]
		if model.Platform != platform {
			continue
		}
		models = append(models, availableCatalogModelResponse{
			Name:          model.Name,
			Platform:      model.Platform,
			Pricing:       availableCatalogPricing(model.Pricing),
			RouteGroupIDs: []int64{},
		})
	}
	return models
}

func availableCatalogDeliveryInputs(channels []availableCatalogChannelResponse) ([]int64, []string) {
	groupSet := make(map[int64]struct{})
	modelSet := make(map[string]struct{})
	for channelIndex := range channels {
		for sectionIndex := range channels[channelIndex].Platforms {
			section := &channels[channelIndex].Platforms[sectionIndex]
			for _, group := range section.Groups {
				if group.ID > 0 {
					groupSet[group.ID] = struct{}{}
				}
			}
			for _, model := range section.SupportedModels {
				if model.Name != "" {
					modelSet[model.Name] = struct{}{}
				}
			}
		}
	}

	groupIDs := make([]int64, 0, len(groupSet))
	for groupID := range groupSet {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })

	modelIDs := make([]string, 0, len(modelSet))
	for modelID := range modelSet {
		modelIDs = append(modelIDs, modelID)
	}
	sort.Strings(modelIDs)
	return groupIDs, modelIDs
}

func attachAvailableCatalogRouteGroupIDs(
	channels []availableCatalogChannelResponse,
	callableGroupIDs func(string) []int64,
) {
	for channelIndex := range channels {
		for sectionIndex := range channels[channelIndex].Platforms {
			section := &channels[channelIndex].Platforms[sectionIndex]
			sectionGroupIDs := make(map[int64]struct{}, len(section.Groups))
			for _, group := range section.Groups {
				sectionGroupIDs[group.ID] = struct{}{}
			}

			for modelIndex := range section.SupportedModels {
				model := &section.SupportedModels[modelIndex]
				model.RouteGroupIDs = []int64{}
				if callableGroupIDs == nil {
					continue
				}
				for _, groupID := range callableGroupIDs(model.Name) {
					if _, ok := sectionGroupIDs[groupID]; ok {
						model.RouteGroupIDs = append(model.RouteGroupIDs, groupID)
					}
				}
				sort.Slice(model.RouteGroupIDs, func(i, j int) bool {
					return model.RouteGroupIDs[i] < model.RouteGroupIDs[j]
				})
			}
		}
	}
}

func availableCatalogPricing(p *service.ChannelModelPricing) *availableCatalogPricingResponse {
	if p == nil {
		return nil
	}
	intervals := make([]availableCatalogIntervalResponse, 0, len(p.Intervals))
	for _, interval := range p.Intervals {
		intervals = append(intervals, availableCatalogIntervalResponse{
			MinTokens:       interval.MinTokens,
			MaxTokens:       interval.MaxTokens,
			TierLabel:       interval.TierLabel,
			InputPrice:      interval.InputPrice,
			OutputPrice:     interval.OutputPrice,
			CacheWritePrice: interval.CacheWritePrice,
			CacheReadPrice:  interval.CacheReadPrice,
			PerRequestPrice: interval.PerRequestPrice,
		})
	}
	billingMode := string(p.BillingMode)
	if billingMode == "" {
		billingMode = string(service.BillingModeToken)
	}
	return &availableCatalogPricingResponse{
		BillingMode:                billingMode,
		InputPrice:                 p.InputPrice,
		OutputPrice:                p.OutputPrice,
		CacheWritePrice:            p.CacheWritePrice,
		CacheReadPrice:             p.CacheReadPrice,
		ReasoningEffortMultipliers: p.ReasoningEffortMultipliers,
		ImageOutputPrice:           p.ImageOutputPrice,
		PerRequestPrice:            p.PerRequestPrice,
		Intervals:                  intervals,
		TimePricing:                p.TimePricing,
	}
}

func pricingRequestToService(reqs []channelModelPricingRequest, allowChannelMultipliers bool) []service.ChannelModelPricing {
	result := make([]service.ChannelModelPricing, 0, len(reqs))
	nextSortOrder := make(map[string]int)
	for _, r := range reqs {
		billingMode := service.BillingMode(r.BillingMode)
		if billingMode == "" {
			billingMode = service.BillingModeToken
		}
		platform := r.Platform
		sortPlatform := strings.TrimSpace(platform)
		if sortPlatform == "" {
			sortPlatform = service.PlatformAnthropic
		}
		sortOrder := nextSortOrder[sortPlatform]
		nextSortOrder[sortPlatform]++
		intervals := make([]service.PricingInterval, 0, len(r.Intervals))
		for _, iv := range r.Intervals {
			var inputMultiplier, outputMultiplier, cacheWriteMultiplier, cacheReadMultiplier *float64
			if allowChannelMultipliers {
				inputMultiplier = iv.InputMultiplier
				outputMultiplier = iv.OutputMultiplier
				cacheWriteMultiplier = iv.CacheWriteMultiplier
				cacheReadMultiplier = iv.CacheReadMultiplier
			}
			intervals = append(intervals, service.PricingInterval{
				MinTokens:            iv.MinTokens,
				MaxTokens:            iv.MaxTokens,
				TierLabel:            iv.TierLabel,
				InputPrice:           iv.InputPrice,
				OutputPrice:          iv.OutputPrice,
				CacheWritePrice:      iv.CacheWritePrice,
				CacheWrite1hPrice:    iv.CacheWrite1hPrice,
				CacheReadPrice:       iv.CacheReadPrice,
				InputMultiplier:      inputMultiplier,
				OutputMultiplier:     outputMultiplier,
				CacheWriteMultiplier: cacheWriteMultiplier,
				CacheReadMultiplier:  cacheReadMultiplier,
				PerRequestPrice:      iv.PerRequestPrice,
				SortOrder:            iv.SortOrder,
			})
		}
		var fastMultiplier, flexMultiplier *float64
		if allowChannelMultipliers {
			fastMultiplier = r.FastMultiplier
			flexMultiplier = r.FlexMultiplier
		}
		result = append(result, service.ChannelModelPricing{
			Platform:                   platform,
			SortOrder:                  sortOrder,
			Models:                     r.Models,
			BillingMode:                billingMode,
			InputPrice:                 r.InputPrice,
			OutputPrice:                r.OutputPrice,
			CacheWritePrice:            r.CacheWritePrice,
			CacheWrite1hPrice:          r.CacheWrite1hPrice,
			CacheReadPrice:             r.CacheReadPrice,
			FastMultiplier:             fastMultiplier,
			FlexMultiplier:             flexMultiplier,
			ReasoningEffortMultipliers: r.ReasoningEffortMultipliers,
			ImageInputPrice:            r.ImageInputPrice,
			ImageOutputPrice:           r.ImageOutputPrice,
			PerRequestPrice:            r.PerRequestPrice,
			Intervals:                  intervals,
			TimePricing:                r.TimePricing,
			SelfCheckEnabledModels:     r.SelfCheckEnabledModels,
		})
	}
	return result
}

func accountStatsPricingRuleRequestToService(r accountStatsPricingRuleRequest) service.AccountStatsPricingRule {
	pricing := pricingRequestToService(r.Pricing, false)
	for i := range pricing {
		pricing[i].TimePricing = nil
	}
	return service.AccountStatsPricingRule{
		Name:       r.Name,
		GroupIDs:   r.GroupIDs,
		AccountIDs: r.AccountIDs,
		Pricing:    pricing,
	}
}

// --- Handlers ---

// List handles listing channels with pagination
// GET /api/v1/admin/channels
func (h *ChannelHandler) List(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)
	status := c.Query("status")
	search := strings.TrimSpace(c.Query("search"))
	if len(search) > 100 {
		search = search[:100]
	}

	channels, pag, err := h.channelService.List(c.Request.Context(), pagination.PaginationParams{
		Page:      page,
		PageSize:  pageSize,
		SortBy:    c.DefaultQuery("sort_by", "created_at"),
		SortOrder: c.DefaultQuery("sort_order", "desc"),
	}, status, search)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	out := make([]*channelResponse, 0, len(channels))
	for i := range channels {
		out = append(out, channelToResponse(&channels[i]))
	}
	response.Paginated(c, out, pag.Total, page, pageSize)
}

// ListAvailableCatalog returns the full admin-visible available-channel catalog.
// GET /api/v1/admin/channels/available-catalog
func (h *ChannelHandler) ListAvailableCatalog(c *gin.Context) {
	channels, err := h.channelService.ListAvailable(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	out := make([]availableCatalogChannelResponse, 0, len(channels))
	for _, ch := range channels {
		out = append(out, availableCatalogToResponse(ch))
	}
	if h.modelDelivery == nil {
		response.InternalError(c, "Model delivery service is not configured")
		return
	}
	groupIDs, modelIDs := availableCatalogDeliveryInputs(out)
	delivery, err := h.modelDelivery.ResolveForGroups(c.Request.Context(), groupIDs, modelIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	attachAvailableCatalogRouteGroupIDs(out, delivery.CallableGroupIDs)
	response.Success(c, out)
}

// GetByID handles getting a channel by ID
// GET /api/v1/admin/channels/:id
func (h *ChannelHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_CHANNEL_ID", "Invalid channel ID"))
		return
	}

	channel, err := h.channelService.GetByID(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, channelToResponse(channel))
}

// GetModelDelivery resolves administrator-only stable delivery routes for all
// public models configured on one channel.
// GET /api/v1/admin/channels/:id/model-delivery
func (h *ChannelHandler) GetModelDelivery(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_CHANNEL_ID", "Invalid channel ID"))
		return
	}
	channel, err := h.channelService.GetByID(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if h.modelDelivery == nil {
		response.InternalError(c, "Model delivery service is not configured")
		return
	}
	models := channel.SupportedModels()
	modelIDs := make([]string, 0, len(models))
	for _, model := range models {
		modelIDs = append(modelIDs, model.Name)
	}
	delivery, err := h.modelDelivery.ResolveForGroups(c.Request.Context(), channel.GroupIDs, modelIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	result := make([]channelModelDeliveryResponse, 0, len(models))
	for _, model := range models {
		row := channelModelDeliveryResponse{Name: model.Name, Platform: model.Platform}
		endpointGroups := make(map[service.ModelProtocol][]int64)
		endpointModes := make(map[service.ModelProtocol]service.ModelDeliveryMode)
		protocolDecisions := make(map[service.ModelProtocol]channelModelDeliveryProtocolDecisionResponse)
		stableRouteGroupCount := 0
		for _, groupID := range channel.GroupIDs {
			group := delivery.Group(model.Name, groupID)
			if group == nil || group.Platform != model.Platform {
				continue
			}
			row.TotalGroupCount++
			groupRow := channelModelDeliveryGroupResponse{
				ID:        group.GroupID,
				Name:      group.GroupName,
				Platform:  group.Platform,
				Status:    "no_route",
				Routes:    []channelModelDeliveryRouteResponse{},
				Protocols: []channelModelDeliveryProtocolDecisionResponse{},
			}
			if group.StableRouteAvailable() {
				stableRouteGroupCount++
			}
			if group.Deliverable() {
				groupRow.Status = "deliverable"
				row.DeliverableGroupCount++
			} else if group.StableRouteAvailable() {
				groupRow.Status = "no_endpoint"
			}
			for protocol, mode := range group.Endpoints {
				endpointGroups[protocol] = append(endpointGroups[protocol], group.GroupID)
				endpointModes[protocol] = mergeChannelDeliveryMode(endpointModes[protocol], mode)
			}
			for _, protocol := range service.AllModelProtocols {
				decision, ok := group.Decisions[protocol]
				if !ok {
					continue
				}
				decisionRow := channelModelDeliveryDecisionToResponse(decision, nil)
				groupRow.Protocols = append(groupRow.Protocols, decisionRow)
				protocolDecisions[protocol] = mergeChannelModelProtocolDecision(
					protocolDecisions[protocol],
					decisionRow,
					group.GroupID,
				)
			}
			for _, route := range group.Routes {
				routeRow := channelModelDeliveryRouteResponse{
					AccountID:          route.AccountID,
					AccountName:        route.AccountName,
					ChannelMappedModel: summarizeRouteDecisionModel(route.Decisions, false),
					UpstreamModel:      summarizeRouteDecisionModel(route.Decisions, true),
					Endpoints:          []channelModelDeliveryRouteEndpointResponse{},
					Protocols:          []channelModelDeliveryProtocolDecisionResponse{},
				}
				for _, endpoint := range route.Endpoints {
					routeRow.Endpoints = append(routeRow.Endpoints, channelModelDeliveryRouteEndpointResponse{
						Protocol: string(endpoint.Protocol),
						Path:     service.PublicPathForModelProtocol(endpoint.Protocol),
						Mode:     string(endpoint.Mode),
						Source:   endpoint.Source,
					})
				}
				for _, protocol := range service.AllModelProtocols {
					decision, ok := route.Decisions[protocol]
					if !ok {
						continue
					}
					routeRow.Protocols = append(routeRow.Protocols, channelModelDeliveryDecisionToResponse(decision, nil))
				}
				groupRow.Routes = append(groupRow.Routes, routeRow)
				row.RouteCount++
			}
			groupRow.RouteCount = len(groupRow.Routes)
			row.Groups = append(row.Groups, groupRow)
		}
		switch {
		case row.DeliverableGroupCount == 0:
			if stableRouteGroupCount > 0 {
				row.Status = "no_endpoint"
			} else {
				row.Status = "no_route"
			}
		case row.DeliverableGroupCount < row.TotalGroupCount:
			row.Status = "partial"
		default:
			row.Status = "deliverable"
		}
		for _, protocol := range service.AllModelProtocols {
			if decision, ok := protocolDecisions[protocol]; ok {
				row.Protocols = append(row.Protocols, decision)
			}
			groupIDs := endpointGroups[protocol]
			if len(groupIDs) == 0 {
				continue
			}
			sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
			row.Endpoints = append(row.Endpoints, channelModelDeliveryEndpointResponse{
				Protocol: string(protocol),
				Path:     service.PublicPathForModelProtocol(protocol),
				Mode:     string(endpointModes[protocol]),
				GroupIDs: groupIDs,
			})
		}
		sort.SliceStable(row.Groups, func(i, j int) bool { return row.Groups[i].Name < row.Groups[j].Name })
		result = append(result, row)
	}
	warnings := delivery.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	response.Success(c, gin.H{
		"channel_id":   channel.ID,
		"channel_name": channel.Name,
		"models":       result,
		"warnings":     warnings,
	})
}

func channelModelDeliveryDecisionToResponse(decision service.ModelDeliveryDecision, groupIDs []int64) channelModelDeliveryProtocolDecisionResponse {
	reasons := make([]string, 0, len(decision.ReasonCodes))
	for _, reason := range decision.ReasonCodes {
		reasons = append(reasons, string(reason))
	}
	status := "blocked"
	if decision.Eligible {
		status = "available"
	}
	return channelModelDeliveryProtocolDecisionResponse{
		Protocol:           string(decision.InboundProtocol),
		Path:               service.PublicPathForModelProtocol(decision.InboundProtocol),
		Status:             status,
		Mode:               string(decision.Mode),
		ChannelMappedModel: decision.ChannelMappedModel,
		UpstreamModel:      decision.UpstreamModel,
		UpstreamProtocol:   string(decision.UpstreamProtocol),
		Source:             decision.CapabilitySource,
		ReasonCodes:        reasons,
		GroupIDs:           append([]int64(nil), groupIDs...),
	}
}

func summarizeRouteDecisionModel(decisions map[service.ModelProtocol]service.ModelDeliveryDecision, upstream bool) string {
	summary := ""
	for _, protocol := range service.AllModelProtocols {
		decision, ok := decisions[protocol]
		if !ok {
			continue
		}
		value := decision.ChannelMappedModel
		if upstream {
			value = decision.UpstreamModel
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if summary == "" {
			summary = value
			continue
		}
		if summary != value {
			return ""
		}
	}
	return summary
}

func mergeChannelModelProtocolDecision(
	current channelModelDeliveryProtocolDecisionResponse,
	next channelModelDeliveryProtocolDecisionResponse,
	groupID int64,
) channelModelDeliveryProtocolDecisionResponse {
	if current.Protocol == "" {
		current = next
	}
	if next.Status == "available" {
		if current.Status != "available" {
			current = next
		} else if current.UpstreamProtocol != next.UpstreamProtocol {
			// A model-level row may aggregate routes that use different upstream
			// transports. Leaving the first route's protocol here would make the
			// summary look deterministic when it is not; route rows retain the
			// precise per-account value.
			current.UpstreamProtocol = ""
		}
		if current.ChannelMappedModel != next.ChannelMappedModel {
			current.ChannelMappedModel = ""
		}
		if current.UpstreamModel != next.UpstreamModel {
			current.UpstreamModel = ""
		}
		current.Status = "available"
		current.Mode = string(mergeChannelDeliveryMode(service.ModelDeliveryMode(current.Mode), service.ModelDeliveryMode(next.Mode)))
		current.ReasonCodes = []string{}
		current.GroupIDs = appendUniqueSortedInt64(current.GroupIDs, groupID)
		return current
	}
	if current.Status == "available" {
		return current
	}
	current.ReasonCodes = mergeUniqueStrings(current.ReasonCodes, next.ReasonCodes)
	return current
}

func appendUniqueSortedInt64(values []int64, value int64) []int64 {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	values = append(values, value)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values
}

func mergeUniqueStrings(existing, additions []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(additions))
	result := make([]string, 0, len(existing)+len(additions))
	for _, values := range [][]string{existing, additions} {
		for _, value := range values {
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func mergeChannelDeliveryMode(current, next service.ModelDeliveryMode) service.ModelDeliveryMode {
	if current == "" || current == next {
		return next
	}
	return service.ModelDeliveryModeMixed
}

// Create handles creating a new channel
// POST /api/v1/admin/channels
func (h *ChannelHandler) Create(c *gin.Context) {
	var req createChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}

	pricing := pricingRequestToService(req.ModelPricing, true)
	// Main model_pricing requires a platform; default to anthropic for backward compatibility.
	for i := range pricing {
		if pricing[i].Platform == "" {
			pricing[i].Platform = service.PlatformAnthropic
		}
	}

	var statsRules []service.AccountStatsPricingRule
	for i, r := range req.AccountStatsPricingRules {
		if len(r.GroupIDs) == 0 && len(r.AccountIDs) == 0 {
			response.ErrorFrom(c, infraerrors.BadRequest("PRICING_RULE_EMPTY_SCOPE",
				fmt.Sprintf("pricing rule #%d must have at least one group or account", i+1)))
			return
		}
		if len(r.Pricing) == 0 {
			response.ErrorFrom(c, infraerrors.BadRequest("PRICING_RULE_EMPTY_PRICING",
				fmt.Sprintf("pricing rule #%d must have at least one pricing entry", i+1)))
			return
		}
		rule := accountStatsPricingRuleRequestToService(r)
		rule.SortOrder = i
		statsRules = append(statsRules, rule)
	}

	channel, err := h.channelService.Create(c.Request.Context(), &service.CreateChannelInput{
		Name:                       req.Name,
		Description:                req.Description,
		GroupIDs:                   req.GroupIDs,
		ModelPricing:               pricing,
		ModelMapping:               req.ModelMapping,
		ModelMappingOrder:          req.ModelMappingOrder,
		BillingModelSource:         req.BillingModelSource,
		RestrictModels:             req.RestrictModels,
		Features:                   req.Features,
		FeaturesConfig:             req.FeaturesConfig,
		ApplyPricingToAccountStats: req.ApplyPricingToAccountStats,
		AccountStatsPricingRules:   statsRules,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, channelToResponse(channel))
}

// Update handles updating a channel
// PUT /api/v1/admin/channels/:id
func (h *ChannelHandler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_CHANNEL_ID", "Invalid channel ID"))
		return
	}

	var req updateChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("VALIDATION_ERROR", err.Error()))
		return
	}

	input := &service.UpdateChannelInput{
		Name:                       req.Name,
		Description:                req.Description,
		Status:                     req.Status,
		GroupIDs:                   req.GroupIDs,
		ModelMapping:               req.ModelMapping,
		ModelMappingOrder:          req.ModelMappingOrder,
		BillingModelSource:         req.BillingModelSource,
		RestrictModels:             req.RestrictModels,
		Features:                   req.Features,
		FeaturesConfig:             req.FeaturesConfig,
		ApplyPricingToAccountStats: req.ApplyPricingToAccountStats,
	}
	if req.ModelPricing != nil {
		pricing := pricingRequestToService(*req.ModelPricing, true)
		for i := range pricing {
			if pricing[i].Platform == "" {
				pricing[i].Platform = service.PlatformAnthropic
			}
		}
		input.ModelPricing = &pricing
	}
	if req.AccountStatsPricingRules != nil {
		statsRules := make([]service.AccountStatsPricingRule, 0, len(*req.AccountStatsPricingRules))
		for i, r := range *req.AccountStatsPricingRules {
			if len(r.GroupIDs) == 0 && len(r.AccountIDs) == 0 {
				response.ErrorFrom(c, infraerrors.BadRequest("PRICING_RULE_EMPTY_SCOPE",
					fmt.Sprintf("pricing rule #%d must have at least one group or account", i+1)))
				return
			}
			if len(r.Pricing) == 0 {
				response.ErrorFrom(c, infraerrors.BadRequest("PRICING_RULE_EMPTY_PRICING",
					fmt.Sprintf("pricing rule #%d must have at least one pricing entry", i+1)))
				return
			}
			rule := accountStatsPricingRuleRequestToService(r)
			rule.SortOrder = i
			statsRules = append(statsRules, rule)
		}
		input.AccountStatsPricingRules = &statsRules
	}

	channel, err := h.channelService.Update(c.Request.Context(), id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, channelToResponse(channel))
}

// Delete handles deleting a channel
// DELETE /api/v1/admin/channels/:id
func (h *ChannelHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("INVALID_CHANNEL_ID", "Invalid channel ID"))
		return
	}

	if err := h.channelService.Delete(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, gin.H{"message": "Channel deleted successfully"})
}

// GetModelDefaultPricing 获取模型的默认定价（用于前端自动填充）
// GET /api/v1/admin/channels/model-pricing?model=claude-sonnet-4
func (h *ChannelHandler) GetModelDefaultPricing(c *gin.Context) {
	model := strings.TrimSpace(c.Query("model"))
	if model == "" {
		response.ErrorFrom(c, infraerrors.BadRequest("MISSING_PARAMETER", "model parameter is required").
			WithMetadata(map[string]string{"param": "model"}))
		return
	}

	pricing, err := h.billingService.GetModelPricing(model)
	if err != nil {
		// 模型不在定价列表中
		response.Success(c, gin.H{"found": false})
		return
	}
	cacheWritePrice := pricing.CacheCreationPricePerToken
	var cacheWrite1hPrice *float64
	if pricing.SupportsCacheBreakdown {
		if pricing.CacheCreation5mPrice > 0 {
			cacheWritePrice = pricing.CacheCreation5mPrice
		}
		cacheWrite1hPrice = &pricing.CacheCreation1hPrice
	}

	response.Success(c, gin.H{
		"found":                        true,
		"input_price":                  pricing.InputPricePerToken,
		"output_price":                 pricing.OutputPricePerToken,
		"cache_write_price":            cacheWritePrice,
		"cache_write_1h_price":         cacheWrite1hPrice,
		"cache_read_price":             pricing.CacheReadPricePerToken,
		"reasoning_effort_multipliers": pricing.ReasoningEffortMultipliers,
		"image_input_price":            pricing.ImageInputPricePerToken,
		"image_output_price":           pricing.ImageOutputPricePerToken,
	})
}

// platformToLiteLLMProvider maps a channel platform name to the corresponding
// LiteLLM provider string used as the key in the pricing catalog.
var platformToLiteLLMProvider = map[string]string{
	service.PlatformAnthropic:   "anthropic",
	service.PlatformOpenAI:      "openai",
	service.PlatformGemini:      "gemini",
	service.PlatformAntigravity: "anthropic",
	service.PlatformGrok:        "xai",
	service.PlatformKimi:        "moonshot",
	service.PlatformZhipu:       "zhipu",
	service.PlatformDeepseek:    "deepseek",
	service.PlatformMiniMax:     "minimax",
	service.PlatformOpenCodeGo:  "opencode-go",
	service.PlatformTypeSafe:    "typesafe",
}

// SyncPricingModels 返回 LiteLLM 定价目录中指定平台的最新模型列表
// GET /api/v1/admin/channels/pricing/sync-models?platform=anthropic
func (h *ChannelHandler) SyncPricingModels(c *gin.Context) {
	platform := strings.ToLower(strings.TrimSpace(c.Query("platform")))
	if platform == "" {
		response.ErrorFrom(c, infraerrors.BadRequest("MISSING_PARAMETER", "platform parameter is required").
			WithMetadata(map[string]string{"param": "platform"}))
		return
	}

	provider, ok := platformToLiteLLMProvider[platform]
	if !ok {
		response.ErrorFrom(c, infraerrors.BadRequest("UNSUPPORTED_PLATFORM",
			fmt.Sprintf("unsupported platform: %s", platform)).
			WithMetadata(map[string]string{"param": "platform"}))
		return
	}

	models := h.pricingService.ListModelNamesByProvider(provider)
	response.Success(c, gin.H{"models": models})
}
