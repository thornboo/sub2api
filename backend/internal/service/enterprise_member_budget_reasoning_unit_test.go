//go:build unit

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseMemberBudgetEstimateAppliesReasoningAndTimePricingUpperBound(t *testing.T) {
	groupID := int64(87)
	pricingAt := time.Date(2026, time.October, 7, 9, 30, 0, 0, time.UTC)
	body := []byte(`{"max_tokens":100,"reasoning":{"effort":"high"}}`)
	pricing := ChannelModelPricing{
		Platform:    PlatformOpenAI,
		Models:      []string{"gpt-budget-rt"},
		BillingMode: BillingModeToken,
		InputPrice:  testPtrFloat64(1e-6),
		OutputPrice: testPtrFloat64(2e-6),
		ReasoningEffortMultipliers: map[string]float64{
			"high": 2,
		},
		TimePricing: &TimePricing{Enabled: true, Timezone: "UTC", DefaultMultiplier: testPtrFloat64(0.3), DefaultLabel: "base", Rules: []TimePricingRule{{
			Label: "expensive", StartTime: "09:00", EndTime: "10:00", Multiplier: 4,
		}}},
	}
	channel := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{groupID}, ModelPricing: []ChannelModelPricing{pricing}}
	resolver := NewModelPricingResolver(newTestChannelService(makeStandardRepo(channel, map[int64]string{groupID: PlatformOpenAI})), NewBillingService(&config.Config{}, nil))
	budgetService := &EnterpriseMemberBudgetService{pricingResolver: resolver}
	input := EnterpriseMemberBudgetEstimateInput{
		APIKey:         &APIKey{UserID: 1, Member: &EnterpriseMember{ID: 9, MonthlyLimitUSD: 100, Groups: []Group{{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1}}}},
		RequestedModel: "gpt-budget-rt",
		Method:         "POST",
		Endpoint:       "/v1/responses",
		Body:           body,
		PricingAt:      pricingAt,
	}

	cost, err := budgetService.estimateUpperBound(context.Background(), input)

	require.NoError(t, err)
	base := (float64(len(body))*1e-6 + 100*2e-6)
	require.InDelta(t, math.Ceil(base*4*2*1.25*1e8)/1e8, cost, 1e-12)
}

func TestEnterpriseMemberBudgetEstimateUsesMaxReasoningMultiplierWhenRequestEffortUnknown(t *testing.T) {
	groupID := int64(88)
	body := []byte(`{"max_tokens":100}`)
	pricing := ChannelModelPricing{
		Platform:    PlatformOpenAI,
		Models:      []string{"gpt-budget-max"},
		BillingMode: BillingModeToken,
		InputPrice:  testPtrFloat64(1e-6),
		OutputPrice: testPtrFloat64(2e-6),
		ReasoningEffortMultipliers: map[string]float64{
			"medium": 1.5,
			"high":   3,
		},
	}
	channel := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{groupID}, ModelPricing: []ChannelModelPricing{pricing}}
	resolver := NewModelPricingResolver(newTestChannelService(makeStandardRepo(channel, map[int64]string{groupID: PlatformOpenAI})), NewBillingService(&config.Config{}, nil))
	budgetService := &EnterpriseMemberBudgetService{pricingResolver: resolver}
	input := EnterpriseMemberBudgetEstimateInput{
		APIKey:         &APIKey{UserID: 1, Member: &EnterpriseMember{ID: 9, MonthlyLimitUSD: 100, Groups: []Group{{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1}}}},
		RequestedModel: "gpt-budget-max",
		Method:         "POST",
		Endpoint:       "/v1/responses",
		Body:           body,
	}

	cost, err := budgetService.estimateUpperBound(context.Background(), input)

	require.NoError(t, err)
	base := (float64(len(body))*1e-6 + 100*2e-6)
	require.InDelta(t, math.Ceil(base*3*1.25*1e8)/1e8, cost, 2e-8)
}

func TestEnterpriseMemberBudgetEstimateUsesMaxTimePricingWhenPricingAtUnknown(t *testing.T) {
	groupID := int64(89)
	body := []byte(`{"max_tokens":100}`)
	baseMultiplier := 0.3
	group := Group{
		ID:             groupID,
		Platform:       PlatformOpenAI,
		RateMultiplier: 0.3,
		ModelPricing: []ChannelModelPricing{{
			Platform:    PlatformOpenAI,
			Models:      []string{"gpt-budget-time-unknown"},
			BillingMode: BillingModeToken,
			InputPrice:  testPtrFloat64(1e-6),
			OutputPrice: testPtrFloat64(2e-6),
			ReasoningEffortMultipliers: map[string]float64{
				"high": 2,
			},
			TimePricing: &TimePricing{Enabled: true, Timezone: "UTC", DefaultMultiplier: &baseMultiplier, DefaultLabel: "base", Rules: []TimePricingRule{{
				Label: "expensive", StartTime: "09:00", EndTime: "10:00", Multiplier: 4,
			}}},
		}},
	}
	resolver := NewModelPricingResolver(nil, NewBillingService(&config.Config{}, nil))
	budgetService := &EnterpriseMemberBudgetService{pricingResolver: resolver}
	input := EnterpriseMemberBudgetEstimateInput{
		APIKey:          &APIKey{UserID: 1, GroupID: &groupID, Group: &group, Member: &EnterpriseMember{ID: 9, MonthlyLimitUSD: 100, Groups: []Group{group}}},
		RequestedModel:  "gpt-budget-time-unknown",
		Method:          "POST",
		Endpoint:        "/v1/responses",
		Body:            body,
		ReasoningEffort: "high",
	}

	cost, err := budgetService.estimateUpperBound(context.Background(), input)

	require.NoError(t, err)
	base := (float64(len(body))*1e-6 + 100*2e-6)
	require.InDelta(t, math.Ceil(base*4*2*1.25*1e8)/1e8, cost, 1e-12)
}
