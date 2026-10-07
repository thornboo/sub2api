//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type seedanceFailingUpstreamStub struct {
	err      error
	requests []*http.Request
}

func (s *seedanceFailingUpstreamStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.requests = append(s.requests, req)
	return nil, s.err
}

func (s *seedanceFailingUpstreamStub) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxyURL, accountID, accountConcurrency)
}

func seedanceTestAccount() *Account {
	return &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_key": "ark-secret", "base_url": "https://ark.cn-beijing.volces.com/api/v3",
		"openai_capabilities": []string{"seedance"},
		"model_mapping":       map[string]any{"video": "ep-seedance"},
	}}
}

func TestSeedanceNativeForwarding(t *testing.T) {
	body := []byte(`{"model":"video","content":[{"type":"text","text":"waves"},{"type":"image_url","image_url":{"url":"https://example.com/first.png"},"role":"first_frame"},{"type":"audio_url","audio_url":{"url":"https://example.com/audio.mp3"}}],"duration":-1,"generate_audio":true,"future_field":{"keep":true}}`)
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"task-1"}`)}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
	result, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointCreate, "", body)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"task-1"}`, w.Body.String())
	require.Equal(t, "seedance:task-1", result.ResponseID)
	require.Zero(t, result.Usage.OutputTokens)
	require.Equal(t, "video", result.BillingModel)
	require.Equal(t, "ep-seedance", result.UpstreamModel)
	require.Equal(t, "https://ark.cn-beijing.volces.com/api/v3/contents/generations/tasks", upstream.request.URL.String())
	require.Equal(t, "Bearer ark-secret", upstream.request.Header.Get("Authorization"))
	forwarded, err := io.ReadAll(upstream.request.Body)
	require.NoError(t, err)
	require.Equal(t, "ep-seedance", gjson.GetBytes(forwarded, "model").String())
	for _, field := range []string{"content", "duration", "generate_audio", "future_field"} {
		require.Equal(t, gjson.GetBytes(body, field).Raw, gjson.GetBytes(forwarded, field).Raw)
	}
}

func TestSeedanceCreateRecordsTaskBeforeResponse(t *testing.T) {
	body := []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`)
	account := seedanceTestAccount()
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"task-1"}`)}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)

	recorderCalled := false
	ctx := WithGrokMediaTaskRecorder(context.Background(), func(_ context.Context, upstreamRequestID string, accountID int64) error {
		recorderCalled = true
		require.Equal(t, "seedance:task-1", upstreamRequestID)
		require.Equal(t, account.ID, accountID)
		require.Empty(t, w.Body.String(), "task routing must persist before the task ID reaches the client")
		return nil
	})

	result, err := svc.ForwardSeedance(ctx, c, account, SeedanceEndpointCreate, "", body)
	require.NoError(t, err)
	require.True(t, recorderCalled)
	require.Equal(t, "seedance:task-1", result.ResponseID)
	require.JSONEq(t, `{"id":"task-1"}`, w.Body.String())
}

func TestSeedanceCreateTaskRecorderFailureStopsReplayAndMarksAmbiguous(t *testing.T) {
	persistErr := errors.New("task route persistence failed")
	body := []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`)
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"task-1"}`)}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
	ctx := WithGrokMediaTaskRecorder(context.Background(), func(context.Context, string, int64) error { return persistErr })

	_, err := svc.ForwardSeedance(ctx, c, seedanceTestAccount(), SeedanceEndpointCreate, "", body)

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr))
	require.Equal(t, GatewayFailureStageLocalPersistence, failoverErr.Stage)
	require.Equal(t, GatewayFailureScopeRequest, failoverErr.Scope)
	require.Equal(t, NextAccountStop, failoverErr.NextAccountAction)
	require.False(t, failoverErr.ShouldRetryNextAccount())
	require.False(t, failoverErr.ShouldReportAccountScheduleFailure())
	require.True(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
	require.Equal(t, "task_persistence_failed", EnterpriseMemberBudgetOutcomeAmbiguousReason(c))
	require.Equal(t, 0, w.Body.Len(), "a task ID without durable routing identity must never reach the client")
	require.Len(t, upstream.requests, 1)
}

func TestSeedanceCreateDispatchedResponseFailureStopsReplayAndMarksAmbiguous(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response *http.Response
	}{
		{
			name: "read error",
			response: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(iotest.ErrReader(errors.New("upstream body read failed"))),
			},
		},
		{
			name:     "missing id",
			response: grokMediaContentStatusResponse(`{"status":"queued"}`),
		},
		{
			name:     "invalid json",
			response: grokMediaContentStatusResponse(`not-json`),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &grokMediaContentUpstreamStub{response: tc.response}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)

			_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointCreate, "", []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`))

			require.Error(t, err)
			var failoverErr *UpstreamFailoverError
			require.True(t, errors.As(err, &failoverErr))
			require.Equal(t, GatewayFailureStageLocalPersistence, failoverErr.Stage)
			require.Equal(t, GatewayFailureScopeRequest, failoverErr.Scope)
			require.Equal(t, NextAccountStop, failoverErr.NextAccountAction)
			require.False(t, failoverErr.ShouldRetryNextAccount())
			require.False(t, failoverErr.ShouldReportAccountScheduleFailure())
			require.True(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
			require.Equal(t, "local_response_staging_failed_after_upstream_execution", EnterpriseMemberBudgetOutcomeAmbiguousReason(c))
			require.Equal(t, 0, w.Body.Len())
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestSeedanceStatusAndDelete(t *testing.T) {
	for _, status := range []string{"queued", "running", "failed", "cancelled", "expired", "succeeded"} {
		t.Run(status, func(t *testing.T) {
			body := `{"id":"task-1","status":"` + status + `","model":"ep-seedance","content":{"video_url":"https://cdn.example/video.mp4"},"usage":{"completion_tokens":12345}}`
			upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(body)}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			c, w := grokMediaContentTestContext(http.MethodGet, "/api/v3/contents/generations/tasks/task-1", nil)
			result, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointStatus, "seedance:task-1", nil)
			require.NoError(t, err)
			require.JSONEq(t, body, w.Body.String())
			require.Equal(t, "/api/v3/contents/generations/tasks/task-1", upstream.request.URL.Path)
			if status == "succeeded" {
				require.Equal(t, 12345, result.Usage.OutputTokens)
			} else {
				require.Zero(t, result.Usage.OutputTokens)
			}
			require.Zero(t, result.VideoCount, "must use token billing, not Grok seconds")
		})
	}
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse("")}
	upstream.response.StatusCode = http.StatusNoContent
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodDelete, "/api/v3/contents/generations/tasks/task-1", nil)
	_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointDelete, "seedance:task-1", nil)
	require.NoError(t, err)
	require.Equal(t, http.MethodDelete, upstream.request.Method)
	require.Equal(t, http.StatusNoContent, w.Code)
}

func TestSeedanceStatusAndDeleteResponseReadFailureDoesNotMarkCreateAmbiguous(t *testing.T) {
	for _, endpoint := range []GrokMediaEndpoint{SeedanceEndpointStatus, SeedanceEndpointDelete} {
		t.Run(string(endpoint), func(t *testing.T) {
			upstream := &grokMediaContentUpstreamStub{response: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(iotest.ErrReader(errors.New("upstream body read failed"))),
			}}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			method := http.MethodGet
			if endpoint == SeedanceEndpointDelete {
				method = http.MethodDelete
			}
			c, w := grokMediaContentTestContext(method, "/api/v3/contents/generations/tasks/task-1", nil)

			_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), endpoint, "seedance:task-1", nil)

			require.Error(t, err)
			require.False(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
			require.Equal(t, 0, w.Body.Len())
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestSeedanceValidationAndCapability(t *testing.T) {
	for _, body := range []string{`{`, `[]`, `{}`, `{"model":12,"content":[{}]}`, `{"model":"x","content":[]}`} {
		_, err := ParseSeedanceRequest([]byte(body))
		require.Error(t, err)
	}
	info, err := ParseSeedanceRequest([]byte(`{"model":"x","content":[{"type":"text","text":"first"},{"type":"text","text":"second"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}`))
	require.NoError(t, err)
	require.Contains(t, string(info.ModerationBody()), "first")
	require.Contains(t, string(info.ModerationBody()), "second")
	require.Contains(t, string(info.ModerationBody()), "https://example.com/a.png")
	for _, id := range []string{"", "..", "a/b", "a?b", "a#b", "%2e%2e"} {
		_, err := buildSeedanceURL("https://example.com", SeedanceEndpointStatus, id)
		require.Error(t, err, id)
	}
	for _, base := range []string{"https://example.com", "https://example.com/api/v3/", "https://example.com/v3"} {
		url, err := buildSeedanceURL(base, SeedanceEndpointCreate, "")
		require.NoError(t, err)
		require.NotContains(t, url, "/v3/api/v3")
	}
	a := seedanceTestAccount()
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
	a.Type = AccountTypeOAuth
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
	a.Type = AccountTypeAPIKey
	delete(a.Credentials, "openai_capabilities")
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
}

func TestSeedancePreservesUpstreamErrorsWithoutRetry(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"error":{"code":"QuotaExceeded","message":"quota exhausted"}}`)}
	upstream.response.StatusCode = 429
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
	_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointCreate, "", []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`))
	require.Error(t, err)
	require.Equal(t, 429, w.Code)
	require.Contains(t, w.Body.String(), "QuotaExceeded")
	require.Len(t, upstream.requests, 1)
}

func TestSeedanceCreateTransportErrorStopsReplayAndMarksAmbiguous(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		reason   string
		failover bool
	}{
		{
			name:     "connection reset",
			err:      errors.New("read tcp 10.0.0.1:12345->203.0.113.9:443: read: connection reset by peer"),
			reason:   "upstream_transport_outcome_unknown",
			failover: true,
		},
		{
			name:     "deadline",
			err:      context.DeadlineExceeded,
			reason:   "upstream_transport_outcome_unknown",
			failover: true,
		},
		{
			name:   "context canceled",
			err:    context.Canceled,
			reason: "client_disconnected_after_upstream_dispatch",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &seedanceFailingUpstreamStub{err: tc.err}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)

			_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointCreate, "", []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`))

			require.Error(t, err)
			require.Len(t, upstream.requests, 1)
			require.True(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
			require.Equal(t, tc.reason, EnterpriseMemberBudgetOutcomeAmbiguousReason(c))
			require.Equal(t, 0, w.Body.Len())

			var failoverErr *UpstreamFailoverError
			if tc.failover {
				require.True(t, errors.As(err, &failoverErr))
				require.Equal(t, NextAccountStop, failoverErr.NextAccountAction)
			} else {
				require.False(t, errors.As(err, &failoverErr))
			}
		})
	}
}

func TestSeedanceCreateTransportErrorPreDispatchCanFailOver(t *testing.T) {
	upstream := &seedanceFailingUpstreamStub{err: syscall.ECONNREFUSED}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	c, w := grokMediaContentTestContext(http.MethodPost, "/api/v3/contents/generations/tasks", nil)

	_, err := svc.ForwardSeedance(context.Background(), c, seedanceTestAccount(), SeedanceEndpointCreate, "", []byte(`{"model":"video","content":[{"type":"text","text":"waves"}]}`))

	require.Error(t, err)
	require.Len(t, upstream.requests, 1)
	require.False(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
	require.Equal(t, 0, w.Body.Len())

	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr))
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.NotEqual(t, NextAccountStop, failoverErr.NextAccountAction)
}
