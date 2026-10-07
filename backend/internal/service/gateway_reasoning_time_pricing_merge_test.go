//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRecordUsageImageTokensCombineReasoningAndRequestTimePricing(t *testing.T) {
	for _, gateway := range []string{"openai", "gateway"} {
		for _, source := range []string{PricingSourceChannel, PricingSourceGroup} {
			for _, slot := range []struct {
				name string
				hour int
				rate float64
			}{
				{name: "busy", hour: 9, rate: 4},
				{name: "regular", hour: 13, rate: 0.5},
			} {
				t.Run(gateway+"/"+source+"/"+slot.name, func(t *testing.T) {
					const groupID = int64(811)
					const model = "gpt-image-2"
					resolver := newOpenAITokenImageChannelPricingResolverForTest(t, groupID, model)
					cache := resolver.channelService.cache.Load().(*channelCache)
					pricing := cache.pricingByGroupModel[channelModelKey{groupID: groupID, platform: PlatformOpenAI, model: model}]
					regularRate := 0.5
					pricing.Models = []string{model}
					pricing.ReasoningEffortMultipliers = map[string]float64{"high": 2}
					pricing.TimePricing = &TimePricing{
						Enabled: true, Timezone: "Asia/Shanghai", DefaultLabel: "regular", DefaultMultiplier: &regularRate,
						Rules: []TimePricingRule{{Label: "busy", StartTime: "09:00", EndTime: "12:00", Multiplier: 4}},
					}
					group := &Group{ID: groupID, Platform: PlatformOpenAI, Hydrated: true, RateMultiplier: 0.3}
					if source == PricingSourceGroup {
						group.ModelPricing = []ChannelModelPricing{pricing.Clone()}
						// A matched group card must not stack the channel's reasoning rate.
						pricing.ReasoningEffortMultipliers = map[string]float64{"high": 7}
					}
					key := &APIKey{ID: 21, GroupID: i64p(groupID), Group: group}
					user := &User{ID: 22}
					account := &Account{ID: 23, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
					usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
					userRepo := &openAIRecordUsageUserRepoStub{}
					subRepo := &openAIRecordUsageSubRepoStub{}
					effort := "high"
					pricingAt := atShanghai(t, slot.hour, 30)
					if gateway == "openai" {
						svc := newOpenAIRecordUsageServiceForTest(usageRepo, userRepo, subRepo, nil)
						svc.resolver = resolver
						require.NoError(t, svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
							Result: &OpenAIForwardResult{
								RequestID: "image_reasoning_time", Model: model, Duration: time.Second,
								ImageCount: 1, ReasoningEffort: &effort,
								Usage: OpenAIUsage{InputTokens: 1000, OutputTokens: 100, ImageOutputTokens: 100},
							},
							APIKey: key, User: user, Account: account, PricingAt: pricingAt,
						}))
					} else {
						svc := newGatewayRecordUsageServiceForTest(usageRepo, userRepo, subRepo)
						svc.resolver = resolver
						require.NoError(t, svc.RecordUsage(context.Background(), &RecordUsageInput{
							Result: &ForwardResult{
								RequestID: "image_reasoning_time", Model: model, Duration: time.Second,
								ImageCount: 1, ReasoningEffort: &effort,
								Usage: ClaudeUsage{InputTokens: 1000, OutputTokens: 100, ImageOutputTokens: 100},
							},
							APIKey: key, User: user, Account: account, PricingAt: pricingAt,
						}))
					}
					// $0.003 input + $0.0015 image output, multiplied by high=2.
					// The request-time schedule replaces the group/customer rate only.
					require.NotNil(t, usageRepo.lastLog)
					require.InDelta(t, 0.009, usageRepo.lastLog.TotalCost, 1e-12)
					require.InDelta(t, 0.009*slot.rate, usageRepo.lastLog.ActualCost, 1e-12)
					require.InDelta(t, 0.009*slot.rate, userRepo.lastAmount, 1e-12)
					require.InDelta(t, slot.rate, usageRepo.lastLog.RateMultiplier, 1e-12)
					require.Equal(t, &effort, usageRepo.lastLog.ReasoningEffort)
					require.Equal(t, string(BillingModeToken), *usageRepo.lastLog.BillingMode)
				})
			}
		}
	}
}

func TestAudioPerRequestReasoningDoesNotApplyTokenTimePricing(t *testing.T) {
	for _, gateway := range []string{"openai", "gateway"} {
		t.Run(gateway, func(t *testing.T) {
			const groupID = int64(812)
			const model = "audio-model"
			resolver := newOpenAIImageChannelPricingResolverForTest(t, groupID, model, 0.25)
			cache := resolver.channelService.cache.Load().(*channelCache)
			pricing := cache.pricingByGroupModel[channelModelKey{groupID: groupID, platform: PlatformOpenAI, model: model}]
			pricing.BillingMode = BillingModePerRequest
			pricing.ReasoningEffortMultipliers = map[string]float64{"high": 2}
			pricing.TimePricing = &TimePricing{
				Enabled: true, Timezone: "Asia/Shanghai",
				Rules: []TimePricingRule{{Label: "busy", StartTime: "09:00", EndTime: "12:00", Multiplier: 4}},
			}
			key := &APIKey{GroupID: i64p(groupID), Group: &Group{ID: groupID, Platform: PlatformOpenAI, Hydrated: true}}
			effort := "high"
			pricingAt := atShanghai(t, 9, 30)
			var cost *CostBreakdown
			if gateway == "openai" {
				svc := &OpenAIGatewayService{billingService: resolver.billingService, resolver: resolver}
				var err error
				cost, err = svc.calculateOpenAIRecordUsageCost(context.Background(), &OpenAIForwardResult{
					ReasoningEffort: &effort, AudioUsage: &AudioUsage{Mode: "tts", DurationOrUnits: 2},
				}, key, []string{model}, 0.5, 0.5, 0.5, 0.5, UsageTokens{}, "", nil, pricingAt)
				require.NoError(t, err)
			} else {
				svc := &GatewayService{billingService: resolver.billingService, resolver: resolver}
				cost = svc.calculateRecordUsageCost(context.Background(), &ForwardResult{
					ReasoningEffort: &effort, AudioUsage: &AudioUsage{Mode: "tts", DurationOrUnits: 2},
				}, key, model, 0.5, 0.5, pricingAt, nil)
			}
			// Two units at $0.25, high=2, customer rate=0.5. A token-only
			// time schedule must not multiply this independent per-request price.
			require.NotNil(t, cost)
			require.InDelta(t, 1, cost.TotalCost, 1e-12)
			require.InDelta(t, 0.5, cost.ActualCost, 1e-12)
			require.Empty(t, cost.TimePricingLabel)
		})
	}
}
