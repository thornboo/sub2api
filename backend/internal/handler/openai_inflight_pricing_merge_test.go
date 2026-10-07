package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type pricingTimeReservationCache struct {
	*handlerInflightCache
	pricingAt time.Time
	amount    float64
}

func (c *pricingTimeReservationCache) ReserveInflightBalance(ctx context.Context, _ int64, _ string, amount, _ float64, _ time.Duration) (bool, float64, error) {
	c.pricingAt = service.OpenAIPricingAtFromContext(ctx)
	c.amount = amount
	return false, 1, nil // Another request already holds the available balance.
}

func TestOpenAITokenEndpointsFreezePricingBeforeReservation(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		run              func(*OpenAIGatewayHandler, *gin.Context)
	}{
		{"chat", "/v1/chat/completions", `{"model":"gpt-priced","max_tokens":10,"messages":[{"role":"user","content":"hello"}]}`, (*OpenAIGatewayHandler).ChatCompletions},
		{"embeddings", "/v1/embeddings", `{"model":"gpt-priced","input":"hello"}`, (*OpenAIGatewayHandler).Embeddings},
		{"search", "/v1/alpha/search", `{"model":"gpt-priced","query":"hello","max_tokens":10}`, (*OpenAIGatewayHandler).AlphaSearch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
			cache := &pricingTimeReservationCache{handlerInflightCache: newHandlerInflightCache(1)}
			billingCache := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billingCache.Stop)
			billing := service.NewBillingService(cfg, nil)
			resolver := service.NewModelPricingResolver(nil, billing)
			gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, cfg,
				nil, nil, billing, nil, billingCache, nil, nil, nil, nil, resolver, nil, nil, nil, nil)
			h := newOpenAIHandlerForPreviousResponseIDValidation(t, nil)
			h.gatewayService, h.billingCacheService, h.cfg = gateway, billingCache, cfg
			price, multiplier := 0.001, 4.0
			groupID := int64(73)
			key := &service.APIKey{ID: 9, UserID: 42, User: &service.User{ID: 42, Balance: 1}, GroupID: &groupID,
				Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 0.3,
					ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"gpt-priced"},
						BillingMode: service.BillingModeToken, InputPrice: &price, OutputPrice: &price,
						TimePricing: &service.TimePricing{Enabled: true, Timezone: "UTC", DefaultMultiplier: &multiplier}}}}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Set(string(middleware2.ContextKeyAPIKey), key)
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 42, Concurrency: 1})
			tc.run(h, c)
			require.False(t, cache.pricingAt.IsZero(), "reservation must see the already-frozen billing time")
			require.Equal(t, cache.pricingAt, service.OpenAIPricingAtFromContext(c.Request.Context()))
			require.Greater(t, cache.amount, 0.0)
			require.NotEqual(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "balance")
		})
	}
}
