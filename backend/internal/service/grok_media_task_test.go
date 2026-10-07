package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSelectGrokMediaTaskAccountUsesPersistedAccountOnly(t *testing.T) {
	repo := stubOpenAIAccountRepo{accounts: []Account{
		{ID: 63, Platform: PlatformGrok, Status: StatusActive, Concurrency: 1, GroupIDs: []int64{12}},
		{ID: 64, Platform: PlatformGrok, Status: StatusActive, Concurrency: 1, GroupIDs: []int64{12}},
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}

	selection, err := svc.SelectGrokMediaTaskAccount(context.Background(), 63, 12)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.Equal(t, int64(63), selection.Account.ID)
	require.True(t, selection.Acquired)

	_, err = svc.SelectGrokMediaTaskAccount(context.Background(), 63, 99)
	require.ErrorIs(t, err, ErrGrokMediaTaskNotFound)
}

func TestSelectMediaTaskAccountIsProviderAware(t *testing.T) {
	repo := stubOpenAIAccountRepo{accounts: []Account{
		{ID: 63, Platform: PlatformGrok, Status: StatusActive, Concurrency: 1, GroupIDs: []int64{12}},
		{ID: 64, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1, GroupIDs: []int64{12}, Credentials: map[string]any{"base_url": "https://ark.cn-beijing.volces.com/api/v3", "openai_capabilities": []string{"seedance"}}},
		{ID: 65, Platform: PlatformOpenAI, Status: StatusActive, Concurrency: 1, GroupIDs: []int64{12}},
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}

	selection, err := svc.SelectMediaTaskAccount(context.Background(), 64, 12, PlatformOpenAI, OpenAIEndpointCapabilitySeedance)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.Equal(t, int64(64), selection.Account.ID)
	require.True(t, selection.Acquired)

	_, err = svc.SelectGrokMediaTaskAccount(context.Background(), 64, 12)
	require.ErrorIs(t, err, ErrGrokMediaTaskNotFound)

	_, err = svc.SelectMediaTaskAccount(context.Background(), 63, 12, PlatformOpenAI)
	require.ErrorIs(t, err, ErrGrokMediaTaskNotFound)

	_, err = svc.SelectMediaTaskAccount(context.Background(), 65, 12, PlatformOpenAI, OpenAIEndpointCapabilitySeedance)
	require.ErrorIs(t, err, ErrGrokMediaTaskNotFound)
}

func TestIsGrokVideoMutationEndpointIncludesSeedanceCreate(t *testing.T) {
	require.True(t, IsGrokVideoMutationEndpoint(SeedanceEndpointCreate))
	require.False(t, IsGrokVideoMutationEndpoint(SeedanceEndpointStatus))
	require.False(t, IsGrokVideoMutationEndpoint(SeedanceEndpointDelete))
}
