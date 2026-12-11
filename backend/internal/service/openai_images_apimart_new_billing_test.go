package service

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAPIMartSeedreamQuotesConfiguredPricesAndRequiresMatchingCredits(t *testing.T) {
	svc := &OpenAIGatewayService{resolver: &ModelPricingResolver{}}
	low, middle, high, reference := 0.020, 0.035, 0.079, 0.008
	pricing := &ResolvedPricing{RequestTiers: []PricingInterval{
		{TierLabel: "1K", PerRequestPrice: &low},
		{TierLabel: "2K", PerRequestPrice: &middle},
		{TierLabel: "4K", PerRequestPrice: &high},
		{TierLabel: "reference", PerRequestPrice: &reference},
	}}
	for _, test := range []struct {
		tier       string
		references int
		credits    string
		cost       float64
	}{
		{tier: "1K", credits: "0.16", cost: 0.1344},
		{tier: "2K", credits: "0.266", cost: 0.2352},
		{tier: "4K", credits: "0.5688", cost: 0.53088},
		{tier: "2K", references: 2, credits: "0.3876", cost: 0.34272},
	} {
		t.Run(test.tier+"/"+test.credits, func(t *testing.T) {
			quote, err := svc.quoteAPIMartSeedream(pricing, test.tier, test.references)
			require.NoError(t, err)
			require.True(t, quote.matchesCredits([]byte(test.credits)))
			for _, invalid := range []string{"", "0", "\"0.16\"", "NaN", "Inf", "0.283"} {
				require.False(t, quote.matchesCredits([]byte(invalid)), invalid)
			}
			cost, err := quote.cost(6.72)
			require.NoError(t, err)
			require.Equal(t, string(BillingModeImage), cost.BillingMode)
			require.InDelta(t, test.cost, cost.ActualCost, 1e-10)
		})
	}

	quote, err := svc.quoteAPIMartSeedream(pricing, "2K", 1)
	require.NoError(t, err)
	require.False(t, quote.matchesCredits([]byte("0.28")), "a reference must be included")
	require.False(t, quote.matchesCredits([]byte("0.16")), "another output tier must not be accepted")
	_, err = quote.cost(math.Inf(1))
	require.Error(t, err)
	pricing.RequestTiers = pricing.RequestTiers[:3]
	_, err = svc.quoteAPIMartSeedream(pricing, "1K", 1)
	require.Error(t, err)
	_, err = svc.quoteAPIMartSeedream(pricing, "unknown", 0)
	require.Error(t, err)
}

func TestAPIMartNanoBanana3BillsActualTextAndImageTokenUsage(t *testing.T) {
	raw := []byte(`{"input_tokens":1125,"output_tokens":1500,"total_tokens":2625,"input_tokens_details":{"text_tokens":5,"image_tokens":1120},"output_tokens_details":{"text_tokens":500,"image_tokens":1000,"reasoning_tokens":450}}`)
	usage, err := parseAPIMartImageUsageForModel(raw, true, apimartNanoBananaModel)
	require.NoError(t, err)
	require.Equal(t, 1500, usage.OutputTokens)
	require.Equal(t, 1000, usage.ImageOutputTokens)
	_, err = parseAPIMartImageUsage(raw, true)
	require.Error(t, err, "the other Token adapters still reject non-image output")
	for _, invalid := range []string{
		`{}`,
		`{"input_tokens":1125,"output_tokens":1500,"input_tokens_details":{"text_tokens":5,"image_tokens":1120},"output_tokens_details":{"text_tokens":501,"image_tokens":1000}}`,
		`{"input_tokens":1125,"output_tokens":1500,"input_tokens_details":{"text_tokens":5,"image_tokens":1120},"output_tokens_details":{"text_tokens":500,"image_tokens":1000,"reasoning_tokens":501}}`,
	} {
		_, err := parseAPIMartImageUsageForModel([]byte(invalid), true, apimartNanoBananaModel)
		require.Error(t, err)
	}

	input, output, imageInput, imageOutput := 1.5e-6, 7.5e-6, 1.5e-6, 30e-6
	channel := &ChannelModelPricing{
		InputPrice: &input, OutputPrice: &output, ImageInputPrice: &imageInput, ImageOutputPrice: &imageOutput,
	}
	resolved := &ResolvedPricing{
		Mode: BillingModeToken, Source: PricingSourceChannel,
		channelPricing: channel,
	}
	svc := &OpenAIGatewayService{resolver: &ModelPricingResolver{}, billingService: &BillingService{}}
	svc.resolver.applyTokenOverrides(channel, resolved)
	key := &APIKey{Group: &Group{RateMultiplier: 6.72}}
	tokens := UsageTokens{
		InputTokens: usage.InputTokens, ImageInputTokens: usage.ImageInputTokens,
		OutputTokens: usage.OutputTokens, ImageOutputTokens: usage.ImageOutputTokens,
	}
	cost, err := svc.calculateAPIMartImageCost(t.Context(), key, apimartNanoBananaModel, resolved, tokens, time.Time{})
	require.NoError(t, err)
	require.Equal(t, string(BillingModeToken), cost.BillingMode)
	require.InDelta(t, (1125*input+500*output+1000*imageOutput)*6.72, cost.ActualCost, 1e-10)
	channel.OutputPrice = nil
	_, err = svc.calculateAPIMartImageCost(t.Context(), key, apimartNanoBananaModel, resolved, tokens, time.Time{})
	require.Error(t, err)
}
