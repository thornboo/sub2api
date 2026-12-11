package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const openAIImagesAPIMartTestURL = "https://cdn.example.com/landscape.png?signature=test"
const openAIImagesAPIMartTestSunburst = "gpt-image-2.6-sunburst"
const openAIImagesAPIMartTestMAI = "mai-image-2.7"
const openAIImagesAPIMartTestSeedream = "seedream-5-5"
const openAIImagesAPIMartTestNano = "gemini-nano-banana-3"
const openAIImagesAPIMartTestAccountID = 123
const openAIImagesAPIMartTestTaskID = "task-unified-image-handler-1"

// Synthetic usage fixture for the supported adapter schema.
const openAIImagesAPIMartTestUsage = `{
	"input_tokens": 12, "output_tokens": 800, "total_tokens": 812,
	"input_tokens_details": {"text_tokens": 12, "image_tokens": 0},
	"output_tokens_details": {"image_tokens": 800}
}`

func TestOpenAIGatewayHandlerImagesAPIMart(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name                 string
		model                string
		mode                 service.BillingMode
		disabled             bool
		usage                string
		cachedTextTokens     int
		billingError         error
		usageLogMissing      bool
		wantImageOutputPrice float64
		wantStatus           int
		wantCode             string
		wantCalls            []string
		wantBilling          bool
	}{
		{
			name: "Sunburst completes at the group token multiplier", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, usage: openAIImagesAPIMartTestUsage,
			wantStatus: http.StatusOK, wantCalls: []string{http.MethodPost, http.MethodGet}, wantBilling: true, wantImageOutputPrice: 30e-6,
		},
		{
			name: "MAI completes at the group token multiplier", model: openAIImagesAPIMartTestMAI,
			mode: service.BillingModeToken, usage: openAIImagesAPIMartTestUsage,
			wantStatus: http.StatusOK, wantCalls: []string{http.MethodPost, http.MethodGet}, wantBilling: true, wantImageOutputPrice: 34e-6,
		},
		{
			name: "Sunburst cache input is charged once at its text cache price", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, cachedTextTokens: 4,
			usage: strings.Replace(openAIImagesAPIMartTestUsage, `"image_tokens": 0}`,
				`"image_tokens": 0, "cached_tokens": 4, "cached_tokens_details": {"text_tokens": 4, "image_tokens": 0}}`, 1),
			wantStatus: http.StatusOK, wantCalls: []string{http.MethodPost, http.MethodGet}, wantBilling: true, wantImageOutputPrice: 30e-6,
		},
		{
			name: "account opt-in defaults to disabled before submission", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, usage: openAIImagesAPIMartTestUsage, disabled: true,
			wantStatus: http.StatusServiceUnavailable, wantCode: "apimart_usage_unverified",
		},
		{
			name: "credits without token usage do not release images or charge", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, usage: `{"credits": 1.6}`,
			wantStatus: http.StatusBadGateway, wantCode: "apimart_usage_unavailable",
			wantCalls: []string{http.MethodPost, http.MethodGet},
		},
		{
			name: "Sunburst missing token usage does not release images or charge", model: openAIImagesAPIMartTestSunburst,
			mode:       service.BillingModeToken,
			wantStatus: http.StatusBadGateway, wantCode: "apimart_usage_unavailable",
			wantCalls: []string{http.MethodPost, http.MethodGet},
		},
		{
			name: "MAI missing token usage does not release images or charge", model: openAIImagesAPIMartTestMAI,
			mode:       service.BillingModeToken,
			wantStatus: http.StatusBadGateway, wantCode: "apimart_usage_unavailable",
			wantCalls: []string{http.MethodPost, http.MethodGet},
		},
		{
			name: "per-image channel pricing is rejected before submission", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeImage, usage: openAIImagesAPIMartTestUsage,
			wantStatus: http.StatusServiceUnavailable, wantCode: "apimart_channel_pricing_required",
		},
		{
			name: "failed settlement does not release images", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, usage: openAIImagesAPIMartTestUsage,
			billingError: errors.New("test billing write failed"), wantStatus: http.StatusBadGateway,
			wantCode: "apimart_billing_failed", wantCalls: []string{http.MethodPost, http.MethodGet}, wantBilling: true, wantImageOutputPrice: 30e-6,
		},
		{
			name: "missing usage log commit does not release images", model: openAIImagesAPIMartTestSunburst,
			mode: service.BillingModeToken, usage: openAIImagesAPIMartTestUsage,
			usageLogMissing: true, wantStatus: http.StatusBadGateway,
			wantCode: "apimart_billing_failed", wantCalls: []string{http.MethodPost, http.MethodGet}, wantBilling: true, wantImageOutputPrice: 30e-6,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(
				fmt.Sprintf(`{"model":%q,"prompt":"a mountain landscape","response_format":"url"}`, test.model),
			))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = request

			upstream := &openAIImagesAPIMartUpstream{
				model: test.model, usage: test.usage,
				beforeResponse: func() {
					require.False(t, c.Writer.Written(), "response started before APIMart finished")
				},
			}
			billingRepo := &openAIImagesAPIMartBillingRepo{
				err: test.billingError, usageLogMissing: test.usageLogMissing,
				beforeCommit: func() {
					require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
					require.False(t, c.Writer.Written(), "response started before billing finished")
				},
			}
			handler, apiKey := newOpenAIImagesAPIMartTestHandler(t, upstream, billingRepo, test.mode, test.model, !test.disabled)
			c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: apiKey.User.ID})

			handler.Images(c)

			require.Equal(t, test.wantCalls, upstream.methods)
			require.Equal(t, test.wantStatus, recorder.Code, recorder.Body.String())
			response := gjson.ParseBytes(recorder.Body.Bytes())
			if test.wantStatus == http.StatusOK {
				require.NotEmpty(t, response.Get("created").Raw)
				require.Equal(t, openAIImagesAPIMartTestURL, response.Get("data.0.url").String())
				require.EqualValues(t, 800, response.Get("usage.output_tokens").Int())
				require.False(t, response.Get("data.0.task_id").Exists())
			} else {
				require.Equal(t, test.wantCode, response.Get("error.code").String())
				require.False(t, response.Get("data").Exists())
			}
			if !test.wantBilling {
				require.Empty(t, billingRepo.commands)
				return
			}

			require.Len(t, billingRepo.commands, 1)
			command := billingRepo.commands[0]
			require.True(t, command.RequireAtomicUsageLog)
			require.NotNil(t, command.UsageLog)
			require.Equal(t, test.model, command.Model)
			require.Equal(t, 12-test.cachedTextTokens, command.InputTokens)
			require.Equal(t, test.cachedTextTokens, command.CacheReadTokens)
			require.Equal(t, 800, command.OutputTokens)
			require.Equal(t, 1, command.ImageCount)
			require.InDelta(t, 6.72, command.UsageLog.RateMultiplier, 1e-10)
			wantBaseCost := float64(12-test.cachedTextTokens)*5e-6 + float64(test.cachedTextTokens)*1.25e-6 + 800*test.wantImageOutputPrice
			require.InDelta(t, wantBaseCost*6.72, command.BalanceCost, 1e-10)
		})
	}
}

type openAIImagesAPIMartUpstream struct {
	service.HTTPUpstream
	model          string
	usage          string
	creditsCost    string
	beforeResponse func()
	methods        []string
}

func (u *openAIImagesAPIMartUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.methods = append(u.methods, req.Method)
	if u.beforeResponse != nil {
		u.beforeResponse()
	}
	if req.URL.Hostname() != "api.apimart.ai" || req.Header.Get("Authorization") != "Bearer apimart-test-key" {
		return nil, errors.New("unexpected APIMart host or authorization")
	}

	var response string
	switch {
	case req.Method == http.MethodPost && req.URL.Path == "/v1/images/generations":
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if gjson.GetBytes(body, "model").String() != u.model {
			return nil, errors.New("unexpected APIMart submission model")
		}
		response = fmt.Sprintf(`{"code":200,"data":[{"task_id":%q}]}`, openAIImagesAPIMartTestTaskID)
	case req.Method == http.MethodGet && req.URL.Path == "/v1/tasks/"+openAIImagesAPIMartTestTaskID:
		usage := ""
		if u.usage != "" {
			usage = `"usage":` + u.usage + ","
		}
		if u.creditsCost != "" {
			usage += `"credits_cost":` + u.creditsCost + ","
		}
		response = fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","created":1760000000,
			%s"result":{"images":[{"url":[%q]}]}}}`, openAIImagesAPIMartTestTaskID, usage, openAIImagesAPIMartTestURL)
	default:
		return nil, fmt.Errorf("unexpected APIMart request %s %s", req.Method, req.URL.Path)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(response)),
	}, nil
}

type openAIImagesAPIMartBillingRepo struct {
	service.UsageBillingRepository
	err             error
	usageLogMissing bool
	beforeCommit    func()
	commands        []*service.UsageBillingCommand
}

func (r *openAIImagesAPIMartBillingRepo) Apply(_ context.Context, command *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.commands = append(r.commands, command)
	if r.beforeCommit != nil {
		r.beforeCommit()
	}
	if r.err != nil {
		return nil, r.err
	}
	return &service.UsageBillingApplyResult{Applied: true, UsageLogPersisted: !r.usageLogMissing}, nil
}

type openAIImagesAPIMartUserRepo struct {
	service.UserRepository
	user *service.User
}

func (r *openAIImagesAPIMartUserRepo) GetByID(context.Context, int64) (*service.User, error) {
	return r.user, nil
}

func newOpenAIImagesAPIMartTestHandler(t *testing.T, upstream service.HTTPUpstream, billingRepo service.UsageBillingRepository, mode service.BillingMode, model string, enabled bool) (*OpenAIGatewayHandler, *service.APIKey) {
	t.Helper()
	return newOpenAIImagesAPIMartTestHandlerWithAccounts(t, upstream, billingRepo, mode, model, enabled, nil)
}

func newOpenAIImagesAPIMartTestHandlerWithAccounts(t *testing.T, upstream service.HTTPUpstream, billingRepo service.UsageBillingRepository, mode service.BillingMode, model string, enabled bool, cache service.ConcurrencyCache, otherAccounts ...service.Account) (*OpenAIGatewayHandler, *service.APIKey) {
	t.Helper()
	groupID := int64(3132)
	account := service.Account{
		ID: openAIImagesAPIMartTestAccountID, Name: "APIMart test", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Priority: 100,
		Credentials: map[string]any{"base_url": "https://api.apimart.ai/v1", "api_key": "apimart-test-key"},
		Extra:       map[string]any{service.AccountExtraAPIMartImageTokenUsage: enabled},
	}
	var concurrency *service.ConcurrencyService
	if cache != nil {
		account.Concurrency = 1
		concurrency = service.NewConcurrencyService(cache)
	}
	accountRepo := &openAIWSFailoverHandlerAccountRepoStub{accounts: append(otherAccounts, account)}
	user := &service.User{ID: 100, Balance: 100}
	userRepo := &openAIImagesAPIMartUserRepo{user: user}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.ImageNonstreamKeepaliveInterval = 1
	billingCache := service.NewBillingCacheService(nil, userRepo, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	billing := service.NewBillingService(cfg, nil)
	input, imageInput, output, imageOutput, cacheRead := 5e-6, 8e-6, 0.0, 30e-6, 1.25e-6
	var intervals []service.PricingInterval
	if model == openAIImagesAPIMartTestMAI {
		imageOutput = 34e-6
	}
	if model == openAIImagesAPIMartTestNano {
		input, imageInput, output = 1.5e-6, 1.5e-6, 7.5e-6
	}
	if model == openAIImagesAPIMartTestSeedream {
		low, middle, high, reference := 0.020, 0.035, 0.079, 0.008
		intervals = []service.PricingInterval{
			{TierLabel: "1K", PerRequestPrice: &low},
			{TierLabel: "2K", PerRequestPrice: &middle},
			{TierLabel: "4K", PerRequestPrice: &high},
			{TierLabel: "reference", PerRequestPrice: &reference},
		}
	}
	channel := service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
		channels: []service.Channel{{
			ID: 46, Name: "APIMart test pricing", Status: service.StatusActive, GroupIDs: []int64{groupID},
			ModelPricing: []service.ChannelModelPricing{{
				Platform: service.PlatformOpenAI, Models: []string{model}, BillingMode: mode,
				InputPrice: &input, ImageInputPrice: &imageInput, ImageOutputPrice: &imageOutput, CacheReadPrice: &cacheRead,
				OutputPrice: &output, Intervals: intervals,
			}},
			BillingModelSource: service.BillingModelSourceRequested,
		}},
		groupPlatforms: map[int64]string{groupID: service.PlatformOpenAI},
	}, nil, nil, nil, nil)
	resolver := service.NewModelPricingResolver(channel, billing)
	gateway := service.NewOpenAIGatewayService(
		accountRepo, nil, billingRepo, userRepo, nil, nil, nil, cfg,
		nil, concurrency, billing, nil, billingCache, upstream, &service.DeferredService{},
		nil, nil, resolver, channel, nil, nil, nil,
	)
	handler := NewOpenAIGatewayHandler(
		gateway, service.NewConcurrencyService(cache), billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg),
		nil, nil, nil, nil, nil, nil, cfg,
	)
	apiKey := &service.APIKey{
		ID: 99, UserID: user.ID, GroupID: &groupID, User: user,
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 6.72, AllowImageGeneration: true},
	}
	return handler, apiKey
}

func TestOpenAIGatewayHandlerAPIMartNewModelsSettleBeforeReturningImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const nanoUsage = `{"input_tokens":12,"output_tokens":1500,"total_tokens":1512,"input_tokens_details":{"text_tokens":12,"image_tokens":0},"output_tokens_details":{"text_tokens":500,"image_tokens":1000,"reasoning_tokens":450}}`
	for _, test := range []struct {
		name        string
		model       string
		mode        service.BillingMode
		payload     string
		usage       string
		credits     string
		wantCost    float64
		wantFailure bool
	}{
		{name: "Seedream reference charged as image input", model: openAIImagesAPIMartTestSeedream, mode: service.BillingModeImage,
			payload: `,"size":"1.5K","image_urls":["https://example.com/reference.png"]`, credits: "0.224", wantCost: 0.18816},
		{name: "Seedream mismatch never releases image", model: openAIImagesAPIMartTestSeedream, mode: service.BillingModeImage,
			payload: `,"size":"1K"`, credits: "0.28", wantFailure: true},
		{name: "Nano includes text output", model: openAIImagesAPIMartTestNano, mode: service.BillingModeToken,
			usage: nanoUsage, wantCost: (12*1.5e-6 + 500*7.5e-6 + 1000*30e-6) * 6.72},
		{name: "Nano credits alone never releases image", model: openAIImagesAPIMartTestNano, mode: service.BillingModeToken,
			credits: "0.24", wantFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(
				fmt.Sprintf(`{"model":%q,"prompt":"a mountain landscape"%s}`, test.model, test.payload),
			))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = request
			upstream := &openAIImagesAPIMartUpstream{model: test.model, usage: test.usage, creditsCost: test.credits}
			billing := &openAIImagesAPIMartBillingRepo{beforeCommit: func() {
				require.False(t, c.Writer.Written(), "the image must remain withheld until settlement")
			}}
			handler, key := newOpenAIImagesAPIMartTestHandler(t, upstream, billing, test.mode, test.model, true)
			key.Group.ImageRateIndependent = true
			key.Group.ImageRateMultiplier = 2.5
			c.Set(string(middleware2.ContextKeyAPIKey), key)
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: key.User.ID})

			handler.Images(c)

			require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
			response := gjson.ParseBytes(recorder.Body.Bytes())
			if test.wantFailure {
				require.Equal(t, http.StatusBadGateway, recorder.Code)
				require.Equal(t, "apimart_usage_unavailable", response.Get("error.code").String())
				require.False(t, response.Get("data").Exists())
				require.Empty(t, billing.commands)
				return
			}
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			require.Equal(t, openAIImagesAPIMartTestURL, response.Get("data.0.url").String())
			require.Len(t, billing.commands, 1)
			command := billing.commands[0]
			require.True(t, command.RequireAtomicUsageLog)
			require.Equal(t, string(test.mode), *command.UsageLog.BillingMode)
			require.InDelta(t, 6.72, command.UsageLog.RateMultiplier, 1e-10)
			require.InDelta(t, test.wantCost, command.BalanceCost, 1e-10)
		})
	}
}

func TestOpenAIGatewayHandlerAPIMartMixedSunburstFailoverDoesNotCommitEarly(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, test := range []struct {
		name       string
		usage      string
		wantStatus int
	}{
		{name: "valid usage", usage: openAIImagesAPIMartTestUsage, wantStatus: http.StatusOK},
		{name: "missing usage", wantStatus: http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := &openAIImagesAPIMartMixedUpstream{
				openAIImagesAPIMartUpstream: &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestSunburst, usage: test.usage},
				// Exceed the one-second heartbeat interval before failing over.
				beforeLegacyFailure: func() { time.Sleep(1200 * time.Millisecond) },
			}
			billing := &openAIImagesAPIMartBillingRepo{}
			legacy := openAIImagesAPIMartIneligibleAccount(124, 1)
			handler, apiKey := newOpenAIImagesAPIMartTestHandlerWithAccounts(t, upstream, billing,
				service.BillingModeToken, upstream.model, true, nil, legacy)
			c, response := openAIImagesAPIMartTestRequest(apiKey, upstream.model, 0)

			handler.Images(c)

			require.Equal(t, []int64{legacy.ID}, upstream.otherAccounts)
			require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
			require.Equal(t, test.wantStatus, response.Code, response.Body.String())
			result := gjson.ParseBytes(response.Body.Bytes())
			if test.wantStatus == http.StatusOK {
				require.Equal(t, openAIImagesAPIMartTestURL, result.Get("data.0.url").String())
				require.False(t, result.Get("error").Exists())
				require.Len(t, billing.commands, 1)
				return
			}
			require.Equal(t, "apimart_usage_unavailable", result.Get("error.code").String())
			require.False(t, result.Get("data").Exists())
			require.Empty(t, billing.commands)
		})
	}
}

func TestOpenAIGatewayHandlerAPIMartMAIFiltersIneligibleAccountsBeforeFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)

	accounts := []service.Account{openAIImagesAPIMartIneligibleAccount(124, 0)}
	accounts[0].Credentials["base_url"] = "https://api.apimart.ai/v1"
	accounts[0].Extra = map[string]any{service.AccountExtraAPIMartImageTokenUsage: false}
	for i := range 6 {
		accounts = append(accounts, openAIImagesAPIMartIneligibleAccount(int64(125+i), i+1))
	}
	upstream := &openAIImagesAPIMartMixedUpstream{
		openAIImagesAPIMartUpstream: &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestMAI, usage: openAIImagesAPIMartTestUsage},
	}
	billing := &openAIImagesAPIMartBillingRepo{}
	handler, apiKey := newOpenAIImagesAPIMartTestHandlerWithAccounts(t, upstream, billing,
		service.BillingModeToken, upstream.model, true, nil, accounts...)
	handler.maxAccountSwitches = 2
	c, response := openAIImagesAPIMartTestRequest(apiKey, upstream.model, 0)

	handler.Images(c)

	require.Empty(t, upstream.otherAccounts)
	require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, openAIImagesAPIMartTestURL, gjson.GetBytes(response.Body.Bytes(), "data.0.url").String())
	require.Len(t, billing.commands, 1)
}

func TestOpenAIGatewayHandlerAPIMartDisconnectKeepsSlotsUntilTaskFinishes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &openAIImagesAPIMartPollingUpstream{
		openAIImagesAPIMartUpstream: &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestSunburst, usage: openAIImagesAPIMartTestUsage},
		polling:                     make(chan struct{}),
		complete:                    make(chan struct{}),
	}
	var completeOnce sync.Once
	finishPoll := func() { completeOnce.Do(func() { close(upstream.complete) }) }
	cache := &openAIImagesAPIMartConcurrencyCache{}
	billing := &openAIImagesAPIMartBillingRepo{}
	handler, apiKey := newOpenAIImagesAPIMartTestHandlerWithAccounts(t, upstream, billing,
		service.BillingModeToken, upstream.model, true, cache)
	c, _ := openAIImagesAPIMartTestRequest(apiKey, upstream.model, 1)
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.Images(c)
	}()
	t.Cleanup(func() {
		cancel()
		finishPoll()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("APIMart request did not stop")
		}
	})
	select {
	case <-upstream.polling:
	case <-time.After(3 * time.Second):
		t.Fatal("APIMart task was not submitted and polled")
	}
	cancel()

	require.Never(t, func() bool {
		return cache.accountReleases.Load() != 0 || cache.userReleases.Load() != 0
	}, 100*time.Millisecond, 5*time.Millisecond, "client cancellation must not release a running upstream task's slots")
	finishPoll()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("APIMart request did not finish after receiving its result")
	}
	require.EqualValues(t, 1, cache.accountReleases.Load())
	require.EqualValues(t, 1, cache.userReleases.Load())
	require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
	require.Len(t, billing.commands, 1)
}

func TestOpenAIGatewayHandlerAPIMartMixedLegacyDisconnectReleasesSlots(t *testing.T) {
	gin.SetMode(gin.TestMode)
	legacyStarted, legacyDone := make(chan struct{}), make(chan struct{})
	finishLegacy := sync.OnceFunc(func() { close(legacyDone) })
	upstream := &openAIImagesAPIMartMixedUpstream{
		openAIImagesAPIMartUpstream: &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestSunburst},
		beforeLegacyFailure: func() {
			close(legacyStarted)
			<-legacyDone
		},
	}
	legacy := openAIImagesAPIMartIneligibleAccount(124, 1)
	legacy.Concurrency = 1
	cache := &openAIImagesAPIMartConcurrencyCache{}
	billing := &openAIImagesAPIMartBillingRepo{}
	handler, apiKey := newOpenAIImagesAPIMartTestHandlerWithAccounts(t, upstream, billing,
		service.BillingModeToken, upstream.model, true, cache, legacy)
	c, _ := openAIImagesAPIMartTestRequest(apiKey, upstream.model, 1)
	requestCtx, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestCtx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.Images(c)
	}()
	t.Cleanup(func() {
		cancel()
		finishLegacy()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("legacy request did not stop")
		}
	})
	select {
	case <-legacyStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("legacy account was not selected")
	}
	cancel()
	require.Eventually(t, func() bool {
		return cache.accountReleases.Load() == 1 && cache.userReleases.Load() == 1
	}, time.Second, 5*time.Millisecond)
	finishLegacy()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("legacy request did not finish")
	}
	require.EqualValues(t, 1, cache.accountReleases.Load())
	require.EqualValues(t, 1, cache.userReleases.Load())
	require.Empty(t, upstream.methods, "disconnect before failover must not create an APIMart task")
	require.Empty(t, billing.commands)
}

func openAIImagesAPIMartTestRequest(apiKey *service.APIKey, model string, concurrency int) (*gin.Context, *httptest.ResponseRecorder) {
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(
		fmt.Sprintf(`{"model":%q,"prompt":"a mountain landscape","response_format":"url"}`, model),
	))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: apiKey.User.ID, Concurrency: concurrency})
	return c, response
}

func openAIImagesAPIMartIneligibleAccount(id int64, priority int) service.Account {
	return service.Account{
		ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Priority: priority,
		Credentials: map[string]any{"base_url": "https://upstream.example.com", "api_key": "legacy-test-key"},
	}
}

type openAIImagesAPIMartMixedUpstream struct {
	*openAIImagesAPIMartUpstream
	otherAccounts       []int64
	beforeLegacyFailure func()
}

func (u *openAIImagesAPIMartMixedUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	if accountID == openAIImagesAPIMartTestAccountID {
		return u.openAIImagesAPIMartUpstream.Do(req, proxy, accountID, concurrency)
	}
	u.otherAccounts = append(u.otherAccounts, accountID)
	if u.beforeLegacyFailure != nil {
		u.beforeLegacyFailure()
	}
	return &http.Response{
		StatusCode: http.StatusBadGateway,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"temporary upstream failure"}}`)),
	}, nil
}

type openAIImagesAPIMartConcurrencyCache struct {
	fakeConcurrencyCache
	accountReleases atomic.Int32
	userReleases    atomic.Int32
}

func (c *openAIImagesAPIMartConcurrencyCache) ReleaseAccountSlot(context.Context, int64, string) error {
	c.accountReleases.Add(1)
	return nil
}

func (c *openAIImagesAPIMartConcurrencyCache) ReleaseUserSlot(context.Context, int64, string) error {
	c.userReleases.Add(1)
	return nil
}

type openAIImagesAPIMartPollingUpstream struct {
	*openAIImagesAPIMartUpstream
	polling  chan struct{}
	complete chan struct{}
}

func (u *openAIImagesAPIMartPollingUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	if req.Method == http.MethodGet {
		close(u.polling)
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-u.complete:
		}
	}
	return u.openAIImagesAPIMartUpstream.Do(req, proxy, accountID, concurrency)
}

func TestAsyncImageHandlerAPIMartFlushedErrorIsFailed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)}
	tasks := service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute)
	owner := service.ImageTaskOwner{UserID: 7, APIKeyID: 9}
	task, err := tasks.Create(context.Background(), owner)
	require.NoError(t, err)
	h := &AsyncImageHandler{tasks: tasks, execute: func(_ string, c *gin.Context) {
		_, err := c.Writer.Write([]byte(" \n"))
		require.NoError(t, err)
		c.Writer.Flush()
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": "upstream task failed"}})
	}}
	recorder := httptest.NewRecorder()
	taskCtx, _ := gin.CreateTestContext(recorder)
	requestCtx, cancel := context.WithCancel(context.Background())
	taskCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil).WithContext(requestCtx)

	h.run(task.ID, service.PlatformOpenAI, taskCtx, recorder, cancel)

	require.True(t, recorder.Flushed)
	require.Equal(t, http.StatusOK, recorder.Code)
	stored, err := tasks.Get(context.Background(), owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusFailed, stored.Status)
	require.Equal(t, http.StatusBadGateway, stored.HTTPStatus)
	require.Equal(t, "upstream task failed", gjson.GetBytes(stored.Error, "message").String())
	require.Empty(t, stored.Result)
	require.Empty(t, stored.ImageURL)
}

func TestAsyncImageHandlerAPIMartPersistsResultBeforeBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const savedImageURL = "https://images.example.com/persisted-landscape.png"
	upstream := &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestSunburst, usage: openAIImagesAPIMartTestUsage}
	store := newOpenAIImagesAPIMartAsyncStore()
	store.failFirstCompletion = true
	storage := &openAIImagesAPIMartStorage{url: savedImageURL}
	tasks := service.NewImageTaskServiceWithUploader(store, newOpenAIImagesAPIMartUploader(storage, http.StatusOK), time.Hour, time.Minute)
	billing := &openAIImagesAPIMartBillingRepo{}
	handler, apiKey := newOpenAIImagesAPIMartTestHandler(t, upstream, billing, service.BillingModeToken, upstream.model, true)
	owner := service.ImageTaskOwner{UserID: apiKey.UserID, APIKeyID: apiKey.ID}
	billing.beforeCommit = func() {
		record, err := store.Get(context.Background(), store.stagedTaskID)
		if err != nil || record.StagedAPIMartResult == nil {
			t.Errorf("billing started without a staged image task result: %v", err)
			return
		}
		if saved := gjson.GetBytes(record.StagedAPIMartResult.Result, "data.0.url").String(); saved != savedImageURL {
			t.Errorf("staged URL at billing was %q, want %q", saved, savedImageURL)
		}
		public, err := tasks.Get(context.Background(), owner, record.ID)
		if err != nil || public.Status != service.ImageTaskStatusProcessing || len(public.Result) != 0 || public.ImageURL != "" {
			t.Errorf("staged image must stay private until billing commits: task = %+v, error = %v", public, err)
		}
	}

	router, id, pollURL := submitOpenAIImagesAPIMartAsync(t, tasks, handler, apiKey)
	require.Eventually(t, func() bool {
		task, err := tasks.Get(context.Background(), owner, id)
		return err == nil && task.Status == service.ImageTaskStatusCompleted
	}, 3*time.Second, 10*time.Millisecond)

	for range 2 {
		poll := httptest.NewRecorder()
		router.ServeHTTP(poll, httptest.NewRequest(http.MethodGet, pollURL, nil))
		require.Equal(t, http.StatusOK, poll.Code, poll.Body.String())
		result := gjson.ParseBytes(poll.Body.Bytes())
		require.Equal(t, service.ImageTaskStatusCompleted, result.Get("status").String())
		require.Equal(t, savedImageURL, result.Get("result.data.0.url").String())
		require.False(t, result.Get("result.data.0.task_id").Exists())
	}
	require.Equal(t, 1, storage.saves)
	require.Equal(t, 2, store.completionAttempts, "transient terminal-save failure must retry without re-upload or debit")
	require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
	require.Len(t, billing.commands, 1)
	require.InDelta(t, (12*5e-6+800*30e-6)*6.72, billing.commands[0].BalanceCost, 1e-10)
}

func TestAsyncImageHandlerAPIMartStorageFailureNeverBills(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, test := range []struct {
		name           string
		downloadStatus int
		uploadError    error
		stageError     error
	}{
		{name: "download", downloadStatus: http.StatusNotFound},
		{name: "upload", downloadStatus: http.StatusOK, uploadError: errors.New("object storage unavailable")},
		{name: "staging", downloadStatus: http.StatusOK, stageError: errors.New("task store could not persist staged result")},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := &openAIImagesAPIMartUpstream{model: openAIImagesAPIMartTestSunburst, usage: openAIImagesAPIMartTestUsage}
			store := newOpenAIImagesAPIMartAsyncStore()
			store.stageError = test.stageError
			storage := &openAIImagesAPIMartStorage{url: "https://images.example.com/persisted-landscape.png", err: test.uploadError}
			tasks := service.NewImageTaskServiceWithUploader(store, newOpenAIImagesAPIMartUploader(storage, test.downloadStatus), time.Hour, time.Minute)
			billing := &openAIImagesAPIMartBillingRepo{}
			handler, apiKey := newOpenAIImagesAPIMartTestHandler(t, upstream, billing, service.BillingModeToken, upstream.model, true)
			_, id, _ := submitOpenAIImagesAPIMartAsync(t, tasks, handler, apiKey)
			owner := service.ImageTaskOwner{UserID: apiKey.UserID, APIKeyID: apiKey.ID}
			require.Eventually(t, func() bool {
				task, err := tasks.Get(context.Background(), owner, id)
				return err == nil && task.Status == service.ImageTaskStatusFailed
			}, 3*time.Second, 10*time.Millisecond)

			task, err := tasks.Get(context.Background(), owner, id)
			require.NoError(t, err)
			require.NotEmpty(t, task.Error)
			require.Empty(t, task.Result)
			require.Empty(t, task.ImageURL)
			require.Empty(t, billing.commands)
			require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
		})
	}
}

func submitOpenAIImagesAPIMartAsync(t *testing.T, tasks *service.ImageTaskService, handler *OpenAIGatewayHandler, apiKey *service.APIKey) (*gin.Engine, string, string) {
	t.Helper()
	async := NewAsyncImageHandler(tasks, handler)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: apiKey.User.ID})
		c.Next()
	})
	router.POST("/v1/images/generations/async", async.Submit)
	router.GET("/v1/images/tasks/:task_id", async.Get)
	request := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async",
		strings.NewReader(`{"model":"gpt-image-2.6-sunburst","prompt":"a mountain landscape","response_format":"url"}`))
	request.Header.Set("Content-Type", "application/json")
	accepted := httptest.NewRecorder()
	router.ServeHTTP(accepted, request)
	require.Equal(t, http.StatusAccepted, accepted.Code, accepted.Body.String())
	id := gjson.GetBytes(accepted.Body.Bytes(), "task_id").String()
	require.NotEmpty(t, id)
	pollURL := accepted.Header().Get("Location")
	require.Equal(t, "/v1/images/tasks/"+id, pollURL)
	return router, id, pollURL
}

type openAIImagesAPIMartAsyncStore struct {
	asyncImageMemoryStore
	stageError          error
	failFirstCompletion bool
	completionAttempts  int
	stagedTaskID        string
}

func newOpenAIImagesAPIMartAsyncStore() *openAIImagesAPIMartAsyncStore {
	return &openAIImagesAPIMartAsyncStore{
		asyncImageMemoryStore: asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)},
	}
}

func (s *openAIImagesAPIMartAsyncStore) Save(ctx context.Context, task *service.ImageTaskRecord, ttl time.Duration) error {
	if task.Status == service.ImageTaskStatusProcessing && task.StagedAPIMartResult != nil {
		if s.stageError != nil {
			return s.stageError
		}
		s.stagedTaskID = task.ID
	}
	if task.Status == service.ImageTaskStatusCompleted {
		s.completionAttempts++
		if s.failFirstCompletion && s.completionAttempts == 1 {
			return errors.New("temporary terminal save failure")
		}
	}
	return s.asyncImageMemoryStore.Save(ctx, task, ttl)
}

type openAIImagesAPIMartStorage struct {
	url   string
	err   error
	saves int
}

func (s *openAIImagesAPIMartStorage) Save(context.Context, string, string, []byte) (string, error) {
	s.saves++
	return s.url, s.err
}

type openAIImagesAPIMartRoundTripper func(*http.Request) (*http.Response, error)

func (f openAIImagesAPIMartRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newOpenAIImagesAPIMartUploader(storage service.ImageStorage, statusCode int) *service.ImageResultUploader {
	client := &http.Client{Transport: openAIImagesAPIMartRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			Request: req, StatusCode: statusCode, Header: http.Header{"Content-Type": []string{"image/png"}},
			Body: io.NopCloser(strings.NewReader("\x89PNG\r\n\x1a\n")),
		}, nil
	})}
	return service.NewImageResultUploader(storage, "test", 1024, client)
}
