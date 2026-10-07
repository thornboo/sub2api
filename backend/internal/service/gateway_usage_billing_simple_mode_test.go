package service

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildUsageBillingCommandSimpleModeOnlyChargesAPIKeyWindows(t *testing.T) {
	apiKey := &APIKey{ID: 13, Quota: 100, RateLimit5h: 10}
	user := &User{ID: 7}
	account := &Account{ID: 9, Type: AccountTypeAPIKey}
	p := &postUsageBillingParams{
		Cost:                       &CostBreakdown{ActualCost: 3.25, TotalCost: 2.5},
		User:                       user,
		APIKey:                     apiKey,
		Account:                    account,
		APIKeyService:              &apiKeyQuotaUpdaterStub{},
		SimpleModeKeyRateLimitOnly: true,
	}

	cmd := buildUsageBillingCommand("simple-req", nil, p)
	require.NotNil(t, cmd)
	require.Zero(t, cmd.BalanceCost)
	require.Zero(t, cmd.SubscriptionCost)
	require.Zero(t, cmd.APIKeyQuotaCost)
	require.Zero(t, cmd.AccountQuotaCost)
	require.Equal(t, 3.25, cmd.APIKeyRateLimitCost)
}

type apiKeyQuotaUpdaterStub struct{}

func (apiKeyQuotaUpdaterStub) UpdateQuotaUsed(context.Context, int64, float64) error { return nil }
func (apiKeyQuotaUpdaterStub) UpdateRateLimitUsage(context.Context, int64, float64) error {
	return nil
}

type simpleModeUsageBillingRepoStub struct {
	UsageBillingRepository
	seen map[string]struct{}
	cmds []*UsageBillingCommand
}

func (s *simpleModeUsageBillingRepoStub) Apply(_ context.Context, cmd *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	s.cmds = append(s.cmds, cmd)
	if s.seen == nil {
		s.seen = make(map[string]struct{})
	}
	key := cmd.RequestID + ":" + strconv.FormatInt(cmd.APIKeyID, 10)
	if _, ok := s.seen[key]; ok {
		return &UsageBillingApplyResult{Applied: false}, nil
	}
	s.seen[key] = struct{}{}
	return &UsageBillingApplyResult{Applied: true}, nil
}

func TestBuildUsageBillingCommandSimpleModeMemberKeepsAtomicUsageReceipt(t *testing.T) {
	memberID := int64(44)
	usageLog := &UsageLog{Model: "gpt-6-astra", BillingType: BillingTypeBalance, InputTokens: 100, OutputTokens: 20}
	p := &postUsageBillingParams{
		Cost:                       &CostBreakdown{ActualCost: 1.25, TotalCost: 2.5},
		User:                       &User{ID: 7},
		APIKey:                     &APIKey{ID: 13, RateLimit5h: 10, MemberID: &memberID, Member: &EnterpriseMember{ID: memberID}},
		Account:                    &Account{ID: 9, Type: AccountTypeAPIKey},
		SimpleModeKeyRateLimitOnly: true,
	}

	cmd := buildUsageBillingCommand("simple-member-req", usageLog, p)
	require.NotNil(t, cmd)
	require.NotNil(t, cmd.MemberID)
	require.Equal(t, memberID, *cmd.MemberID)
	require.Equal(t, EnterpriseMemberBudgetRequestID(13, "simple-member-req"), cmd.MemberBudgetRequestID)
	require.Same(t, usageLog, cmd.UsageLog)
	require.Equal(t, 1.25, cmd.MemberBudgetCost)
	require.Equal(t, 1.25, cmd.APIKeyRateLimitCost)
	require.Zero(t, cmd.BalanceCost)
	require.Zero(t, cmd.SubscriptionCost)
	require.Zero(t, cmd.APIKeyQuotaCost)
	require.Zero(t, cmd.AccountQuotaCost)
}

func TestApplyUsageBillingSimpleModeDeduplicatesWithoutBalanceEffects(t *testing.T) {
	repo := &simpleModeUsageBillingRepoStub{}
	p := &postUsageBillingParams{
		Cost:                       &CostBreakdown{ActualCost: 3.25, TotalCost: 3.25},
		User:                       &User{ID: 7, Balance: 0},
		APIKey:                     &APIKey{ID: 13, Quota: 100, RateLimit5h: 10},
		Account:                    &Account{ID: 9, Type: AccountTypeAPIKey},
		APIKeyService:              &apiKeyQuotaUpdaterStub{},
		SimpleModeKeyRateLimitOnly: true,
	}

	first, err := applyUsageBilling(context.Background(), "simple-req", nil, p, &billingDeps{deferredService: &DeferredService{}}, repo)
	require.NoError(t, err)
	require.False(t, first, "ordinary simple-mode usage log remains best-effort outside the atomic window increment")
	second, err := applyUsageBilling(context.Background(), "simple-req", nil, p, &billingDeps{deferredService: &DeferredService{}}, repo)
	require.NoError(t, err)
	require.False(t, second)
	require.Len(t, repo.cmds, 2)
	for _, cmd := range repo.cmds {
		require.Zero(t, cmd.BalanceCost)
		require.Zero(t, cmd.SubscriptionCost)
		require.Zero(t, cmd.APIKeyQuotaCost)
		require.Zero(t, cmd.AccountQuotaCost)
		require.Equal(t, 3.25, cmd.APIKeyRateLimitCost)
	}
}

func TestApplyUsageBillingSimpleModeRejectsLegacyFallback(t *testing.T) {
	for _, missing := range []string{"repository", "request_id", "api_key"} {
		t.Run(missing, func(t *testing.T) {
			p := &postUsageBillingParams{
				Cost: &CostBreakdown{ActualCost: 1}, User: &User{ID: 7},
				APIKey: &APIKey{ID: 13, RateLimit5h: 10}, Account: &Account{ID: 9},
				SimpleModeKeyRateLimitOnly: true,
			}
			var repo UsageBillingRepository = &simpleModeUsageBillingRepoStub{}
			requestID := "simple-req"
			switch missing {
			case "repository":
				repo = nil
			case "request_id":
				requestID = ""
			case "api_key":
				p.APIKey = nil
			}
			_, err := applyUsageBilling(context.Background(), requestID, nil, p, &billingDeps{deferredService: &DeferredService{}}, repo)
			require.ErrorIs(t, err, ErrSimpleModeKeyRateLimitBillingUnavailable)
		})
	}
}

// A failed cache eviction must not fall through into standard-mode charges.
type simpleModeInvalidationCache struct {
	BillingCache
	invalidated []int64
}

func (c *simpleModeInvalidationCache) InvalidateAPIKeyRateLimit(_ context.Context, keyID int64) error {
	c.invalidated = append(c.invalidated, keyID)
	return errors.New("redis unavailable")
}
func TestApplyUsageBillingSimpleModeMemberFailsClosedWithoutAtomicRepo(t *testing.T) {
	memberID := int64(44)
	p := &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: 1}, User: &User{ID: 7},
		APIKey:  &APIKey{ID: 13, RateLimit5h: 10, MemberID: &memberID, Member: &EnterpriseMember{ID: memberID}},
		Account: &Account{ID: 9}, SimpleModeKeyRateLimitOnly: true,
	}
	for _, tc := range []struct {
		name      string
		requestID string
		repo      UsageBillingRepository
	}{
		{name: "missing repo", requestID: "simple-member-req"},
		{name: "missing request id", repo: &simpleModeUsageBillingRepoStub{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.RequestPayloadHash = tc.name
			_, err := applyUsageBilling(context.Background(), tc.requestID, &UsageLog{Model: "gpt-6-astra"}, p, &billingDeps{deferredService: &DeferredService{}}, tc.repo)
			require.ErrorIs(t, err, ErrEnterpriseMemberUsagePersistenceUnavailable)
		})
	}
}

func TestFinalizeSimpleModePreservesLastUsedWithoutFinancialCacheWrites(t *testing.T) {
	for _, subscription := range []bool{false, true} {
		t.Run(strconv.FormatBool(subscription), func(t *testing.T) {
			cache := &simpleModeInvalidationCache{}
			writes := make(chan cacheWriteTask, 4)
			deferred := &DeferredService{}
			groupID := int64(5)
			p := &postUsageBillingParams{
				Cost: &CostBreakdown{ActualCost: 3}, User: &User{ID: 7},
				APIKey:  &APIKey{ID: 13, GroupID: &groupID, RateLimit5h: 10},
				Account: &Account{ID: 9}, IsSubscriptionBill: subscription,
				SimpleModeKeyRateLimitOnly: true,
			}
			finalizePostUsageBilling(context.Background(), p, &billingDeps{
				billingCacheService: &BillingCacheService{cache: cache, cacheWriteChan: writes},
				deferredService:     deferred,
			}, &UsageBillingApplyResult{Applied: true})
			require.Equal(t, []int64{13}, cache.invalidated)
			require.Empty(t, writes, "simple mode must not enqueue balance, subscription or window increments")
			_, scheduled := deferred.lastUsedUpdates.Load(int64(9))
			require.True(t, scheduled, "early return must preserve the account activity update")
		})
	}
}
