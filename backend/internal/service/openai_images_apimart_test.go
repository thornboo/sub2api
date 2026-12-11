package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const apimartProviderTestTask = "task-test_01"
const apimartProviderTestSubmit = `{"code":200,"data":[{"status":"submitted","task_id":"task-test_01"}]}`
const apimartProviderTestUsage = `{"input_tokens":25,"output_tokens":640,"total_tokens":665,"input_tokens_details":{"text_tokens":25,"image_tokens":0},"output_tokens_details":{"image_tokens":640}}`
const apimartProviderTestImage = `{"code":200,"data":{"id":"task-test_01","status":"completed","created":1760000000,"result":{"images":[{"url":["https://cdn.example.com/image.png?sig=test"]}]},"usage":` + apimartProviderTestUsage + `}}`

type apimartProviderStep struct {
	method string
	status int
	body   string
	err    error
	before func()
}

type apimartProviderResponseBody struct {
	io.Reader
	closed bool
}

func (b *apimartProviderResponseBody) Close() error {
	b.closed = true
	return nil
}

type apimartProviderUpstream struct {
	t      *testing.T
	steps  []apimartProviderStep
	bodies []*apimartProviderResponseBody
	calls  int
}

func (u *apimartProviderUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	u.t.Helper()
	require.Less(u.t, u.calls, len(u.steps), "unexpected upstream request")
	step := u.steps[u.calls]
	u.calls++
	require.Equal(u.t, step.method, req.Method)
	require.Equal(u.t, "http://proxy.example.com:8080", proxyURL)
	require.EqualValues(u.t, 123, accountID)
	require.Equal(u.t, 2, concurrency)
	require.Equal(u.t, "https", req.URL.Scheme)
	require.Equal(u.t, "api.apimart.ai", req.URL.Host)
	require.Equal(u.t, "Bearer provider-test-value", req.Header.Get("Authorization"))
	require.True(u.t, HTTPUpstreamRedirectsDisabled(req.Context()))
	require.True(u.t, HTTPUpstreamPublicHostsOnly(req.Context()))
	require.Equal(u.t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(req.Context()))
	_, hasDeadline := req.Context().Deadline()
	require.True(u.t, hasDeadline)
	for _, body := range u.bodies {
		require.True(u.t, body.closed, "previous response body was not closed")
	}
	if req.Method == http.MethodPost {
		require.Equal(u.t, "/v1/images/generations", req.URL.Path)
		require.Nil(u.t, req.GetBody, "paid submit must not be replayable")
		require.Empty(u.t, req.Header.Get("Idempotency-Key"))
		payload, err := io.ReadAll(req.Body)
		require.NoError(u.t, err)
		require.JSONEq(u.t, `{"model":"gpt-image-2.6-sunburst","prompt":"A mountain lake","n":1}`, string(payload))
	} else {
		require.Equal(u.t, "/v1/tasks/"+apimartProviderTestTask, req.URL.Path)
		require.Nil(u.t, req.Body)
	}
	if step.before != nil {
		step.before()
	}
	if step.err != nil {
		return nil, step.err
	}
	body := &apimartProviderResponseBody{Reader: strings.NewReader(step.body)}
	u.bodies = append(u.bodies, body)
	headers := make(http.Header)
	if step.status >= 300 && step.status <= 399 {
		headers.Set("Location", "https://other.example.com/duplicate")
	}
	return &http.Response{StatusCode: step.status, Header: headers, Body: body}, nil
}

func (u *apimartProviderUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func runAPIMartProviderTest(t *testing.T, ctx context.Context, steps []apimartProviderStep, cfg *config.Config) (apimartImageTaskResult, *gin.Context, error) {
	t.Helper()
	upstream := &apimartProviderUpstream{t: t, steps: steps}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{ID: 123, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Concurrency: 2}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	body := []byte(`{"model":"gpt-image-2.6-sunburst","prompt":"A mountain lake","n":1}`)
	result, err := svc.runAPIMartImageTask(ctx, c, account, "provider-test-value", "http://proxy.example.com:8080", body, time.Microsecond)
	require.Equal(t, len(steps), upstream.calls)
	for _, responseBody := range upstream.bodies {
		require.True(t, responseBody.closed)
	}
	return result, c, err
}

func TestAPIMartProviderSubmitsOnceAndPollsTerminalResult(t *testing.T) {
	result, c, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{
		{method: http.MethodPost, status: http.StatusOK, body: apimartProviderTestSubmit},
		{method: http.MethodGet, err: errors.New("temporary transport error")},
		{method: http.MethodGet, status: http.StatusTooManyRequests},
		{method: http.MethodGet, status: http.StatusServiceUnavailable},
		{method: http.MethodGet, status: http.StatusOK, body: `{"code":200,"data":{"status":"processing"}}`},
		{method: http.MethodGet, status: http.StatusOK, body: apimartProviderTestImage},
	}, nil)
	require.NoError(t, err)
	require.True(t, HasEnterpriseMemberExternalTaskCommitted(c))
	require.False(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
	require.Equal(t, apimartProviderTestTask, result.ID)
	require.Equal(t, []string{"https://cdn.example.com/image.png?sig=test"}, result.URLs)
	require.EqualValues(t, 1760000000, result.Created)
	require.JSONEq(t, apimartProviderTestUsage, string(result.Usage))
}

func TestAPIMartProviderAcceptsSingleTaskObjectAndStatusAlias(t *testing.T) {
	result, _, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{
		{method: http.MethodPost, status: http.StatusOK, body: `{"code":200,"data":{"task_id":"task-test_01"}}`},
		{method: http.MethodGet, status: http.StatusOK, body: `{"code":200,"data":{"status":"RUNNING"}}`},
		{method: http.MethodGet, status: http.StatusOK, body: strings.Replace(apimartProviderTestImage, `"completed"`, `"SUCCESS"`, 1)},
	}, nil)
	require.NoError(t, err)
	require.Len(t, result.URLs, 1)
}

func TestAPIMartProviderWaitsForInitiallyMissingTask(t *testing.T) {
	result, _, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{
		{method: http.MethodPost, status: http.StatusOK, body: apimartProviderTestSubmit},
		{method: http.MethodGet, status: http.StatusNotFound},
		{method: http.MethodGet, status: http.StatusOK, body: apimartProviderTestImage},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, apimartProviderTestTask, result.ID)
}

func TestAPIMartProviderSubmissionDoesNotRedirectOrRetry(t *testing.T) {
	for _, test := range []struct {
		name      string
		step      apimartProviderStep
		ambiguous bool
	}{
		{name: "provider rejection", step: apimartProviderStep{status: http.StatusBadRequest}},
		{name: "lost response", step: apimartProviderStep{err: errors.New("lost response")}, ambiguous: true},
		{name: "redirect", step: apimartProviderStep{status: http.StatusTemporaryRedirect}, ambiguous: true},
		{name: "server error", step: apimartProviderStep{status: http.StatusServiceUnavailable}, ambiguous: true},
		{name: "path-like ID", step: apimartProviderStep{status: http.StatusOK, body: `{"code":200,"data":[{"task_id":"task_../messages"}]}`}, ambiguous: true},
		{name: "multiple tasks", step: apimartProviderStep{status: http.StatusOK, body: `{"code":200,"data":[{"task_id":"task_one"},{"task_id":"task_two"}]}`}, ambiguous: true},
		{name: "duplicate ID", step: apimartProviderStep{status: http.StatusOK, body: `{"code":200,"data":[{"task_id":"task_first","task_id":"task_ambiguous"}]}`}, ambiguous: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.step.method = http.MethodPost
			result, c, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{test.step}, nil)
			require.Empty(t, result)
			var taskError *OpenAIImagesUpstreamError
			require.ErrorAs(t, err, &taskError)
			require.True(t, HasEnterpriseMemberExternalTaskCommitted(c))
			require.Equal(t, test.ambiguous, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
			require.Equal(t, !test.ambiguous, IsEnterpriseMemberBudgetDefinitiveFailure(c))
		})
	}
}

func TestAPIMartProviderRejectsUnknownOrUnsafeTaskResults(t *testing.T) {
	for _, test := range []struct {
		name      string
		body      string
		ambiguous bool
	}{
		{name: "known generation failure", body: `{"code":200,"data":{"status":"failed","error":{"message":"internal provider text"}}}`},
		{name: "cancellation without confirmed settlement", body: `{"code":200,"data":{"status":"cancelled"}}`, ambiguous: true},
		{name: "mismatched ID", body: strings.Replace(apimartProviderTestImage, apimartProviderTestTask, "task_another", 1), ambiguous: true},
		{name: "non-HTTPS image", body: strings.Replace(apimartProviderTestImage, "https://", "http://", 1), ambiguous: true},
		{name: "private image host", body: strings.Replace(apimartProviderTestImage, "cdn.example.com", "127.0.0.1", 1), ambiguous: true},
		{name: "unknown status", body: `{"code":200,"data":{"status":"unexpected"}}`, ambiguous: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, c, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{
				{method: http.MethodPost, status: http.StatusOK, body: apimartProviderTestSubmit},
				{method: http.MethodGet, status: http.StatusOK, body: test.body},
			}, nil)
			var taskError *OpenAIImagesUpstreamError
			require.ErrorAs(t, err, &taskError)
			require.Equal(t, apimartProviderTestTask, taskError.UpstreamRequestID)
			require.Equal(t, test.ambiguous, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
			require.Equal(t, !test.ambiguous, IsEnterpriseMemberBudgetDefinitiveFailure(c))
			require.NotContains(t, taskError.Error(), "internal provider text")
		})
	}
}

func TestAPIMartProviderCancellationAndResponseCap(t *testing.T) {
	t.Run("cancelled before submission", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, c, err := runAPIMartProviderTest(t, ctx, nil, nil)
		var taskError *OpenAIImagesUpstreamError
		require.ErrorAs(t, err, &taskError)
		require.Equal(t, "apimart_request_cancelled", taskError.Code)
		require.False(t, HasEnterpriseMemberExternalTaskCommitted(c))
	})
	t.Run("cancelled during poll", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, c, err := runAPIMartProviderTest(t, ctx, []apimartProviderStep{
			{method: http.MethodPost, status: http.StatusOK, body: apimartProviderTestSubmit},
			{method: http.MethodGet, err: context.Canceled, before: cancel},
		}, nil)
		var taskError *OpenAIImagesUpstreamError
		require.ErrorAs(t, err, &taskError)
		require.Equal(t, http.StatusGatewayTimeout, taskError.StatusCode)
		require.True(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
		require.Equal(t, apimartProviderTestTask, taskError.UpstreamRequestID)
	})
	t.Run("completed response exceeds the configured cap", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Gateway.UpstreamResponseReadMaxBytes = int64(len(apimartProviderTestSubmit))
		_, c, err := runAPIMartProviderTest(t, t.Context(), []apimartProviderStep{
			{method: http.MethodPost, status: http.StatusOK, body: apimartProviderTestSubmit},
			{method: http.MethodGet, status: http.StatusOK, body: apimartProviderTestImage},
		}, cfg)
		var taskError *OpenAIImagesUpstreamError
		require.ErrorAs(t, err, &taskError)
		require.Equal(t, "apimart_task_result_invalid", taskError.Code)
		require.True(t, IsEnterpriseMemberBudgetOutcomeAmbiguous(c))
	})
}

func TestAPIMartProviderUsesOnlyExactOfficialAPIBase(t *testing.T) {
	for _, test := range []struct {
		base  string
		model string
		valid bool
	}{
		{base: "https://api.apimart.ai", model: apimartMAIModel, valid: true},
		{base: "https://api.apimart.ai/v1/", model: apimartMAIModel, valid: true},
		{base: "http://api.apimart.ai", model: apimartMAIModel},
		{base: "https://api.apimart.ai.evil.example"},
		{base: "https://api.apimart.ai:444", model: apimartMAIModel},
		{base: "https://api.apimart.ai/v1?extra=1", model: apimartMAIModel},
		{base: "https://fake:fake@api.apimart.ai/v1", model: apimartMAIModel},
		{base: "https://api.apimart.ai/v1/images", model: apimartMAIModel},
	} {
		t.Run(test.base, func(t *testing.T) {
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
				"base_url": test.base, "model_mapping": map[string]any{"relay-name": "MAI-IMAGE-2.7"},
			}}
			require.Equal(t, test.model, APIMartImagesModel(account, "client-name", "relay-name"))
			require.Equal(t, test.valid, validAPIMartImageBase(account))
		})
	}
}

func TestAPIMartProviderBuildsModelSpecificRequests(t *testing.T) {
	parsed := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, N: 1}
	payload, err := buildAPIMartImageRequest([]byte(`{"model":"alias","prompt":"A lake","resolution":"4K","quality":"high","size":"16:9","response_format":"url"}`), parsed, apimartSunburstModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-image-2.6-sunburst","prompt":"A lake","n":1,"resolution":"4k","quality":"high","size":"16:9"}`, string(payload))
	payload, err = buildAPIMartImageRequest([]byte(`{"model":"alias","prompt":"A lake","resolution":"2k","size":"16:9","stream":false}`), parsed, apimartMAIModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"mai-image-2.7","prompt":"A lake","n":1,"resolution":"2K","size":"16:9"}`, string(payload))
	for _, test := range []struct{ model, body, param string }{
		{apimartMAIModel, `{"prompt":"A lake","resolution":"4k"}`, "resolution"},
		{apimartMAIModel, `{"prompt":"A lake","quality":"high"}`, "quality"},
		{apimartSunburstModel, `{"prompt":"A lake","stream":true}`, "stream"},
		{apimartSunburstModel, `{"prompt":"A lake","n":5}`, "n"},
		{apimartSunburstModel, `{"prompt":"A lake","image_urls":["http://example.com/ref.png"]}`, "image_urls"},
		{apimartSunburstModel, `{"prompt":"A lake","response_format":"b64_json"}`, "response_format"},
		{apimartSunburstModel, `{"prompt":"A lake","prompt":"conflict"}`, ""},
		{apimartSunburstModel, `{"Prompt":"A lake"}`, ""},
	} {
		_, err := buildAPIMartImageRequest([]byte(test.body), parsed, test.model)
		var requestError *OpenAIImagesUpstreamError
		require.ErrorAs(t, err, &requestError, test.body)
		require.Equal(t, http.StatusBadRequest, requestError.StatusCode)
		require.Equal(t, test.param, requestError.Param)
	}
	_, err = buildAPIMartImageRequest([]byte(`{"prompt":"A lake"}`), &OpenAIImagesRequest{Endpoint: openAIImagesEditsEndpoint, N: 1}, apimartSunburstModel)
	require.Error(t, err)

	editBody := []byte(`{"model":"alias","prompt":"Make the bicycle blue","images":[{"image_url":"https://cdn.example.com/bicycle.png"}],"resolution":"2k","quality":"high"}`)
	edit := &OpenAIImagesRequest{
		Endpoint: openAIImagesEditsEndpoint, Prompt: "Make the bicycle blue", N: 1,
		InputImageURLs: []string{"https://cdn.example.com/bicycle.png"},
	}
	payload, err = buildAPIMartImageRequest(editBody, edit, apimartSunburstModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-image-2.6-sunburst","prompt":"Make the bicycle blue","n":1,"resolution":"2k","quality":"high","image_urls":["https://cdn.example.com/bicycle.png"]}`, string(payload))

	maiEdit := []byte(`{"prompt":"Make the bicycle blue","image_urls":["https://cdn.example.com/bicycle.png","https://cdn.example.com/dog.png"]}`)
	payload, err = buildAPIMartImageRequest(maiEdit, &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Prompt: "Make the bicycle blue", N: 1}, apimartMAIModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"mai-image-2.7","prompt":"Make the bicycle blue","n":1,"image_urls":["https://cdn.example.com/bicycle.png","https://cdn.example.com/dog.png"]}`, string(payload))

	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	require.NoError(t, writer.WriteField("prompt", "Make the bicycle blue"))
	file, err := writer.CreateFormFile("image", "bicycle.png")
	require.NoError(t, err)
	_, err = file.Write([]byte("\x89PNG\r\n\x1a\n"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	multipartEdit := &OpenAIImagesRequest{
		Endpoint: openAIImagesEditsEndpoint, Multipart: true, ContentType: writer.FormDataContentType(), N: 1,
	}
	require.NoError(t, parseOpenAIImagesMultipartRequest(form.Bytes(), multipartEdit.ContentType, multipartEdit))
	payload, err = buildAPIMartImageRequest(form.Bytes(), multipartEdit, apimartSunburstModel)
	require.NoError(t, err)
	require.Contains(t, string(payload), `"image_urls":["data:image/png;base64,`)

	maskBody := []byte(`{"prompt":"Replace the label","image_urls":["https://cdn.example.com/product.png"],"mask_url":"https://cdn.example.com/mask.png","quality":"high"}`)
	payload, err = buildAPIMartImageRequest(maskBody, &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Prompt: "Replace the label", N: 1}, apimartSunburstModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-image-2.6-sunburst","prompt":"Replace the label","n":1,"quality":"high","image_urls":["https://cdn.example.com/product.png"],"mask_url":"https://cdn.example.com/mask.png"}`, string(payload))

	_, err = buildAPIMartImageRequest(maiEdit, &OpenAIImagesRequest{
		Endpoint: openAIImagesGenerationsEndpoint, Prompt: "Make the bicycle blue", N: 1,
		MaskImageURL: "https://cdn.example.com/mask.png",
	}, apimartMAIModel)
	var requestError *OpenAIImagesUpstreamError
	require.ErrorAs(t, err, &requestError)
	require.Equal(t, "mask", requestError.Param)
}

func TestAPIMartProviderRequiresActualUsageWithTokenSplit(t *testing.T) {
	usage, err := parseAPIMartImageUsage([]byte(apimartProviderTestUsage), false)
	require.NoError(t, err)
	require.Equal(t, OpenAIUsage{InputTokens: 25, OutputTokens: 640, ImageOutputTokens: 640}, usage)

	withImageInput := strings.Replace(apimartProviderTestUsage, `"input_tokens":25`, `"input_tokens":40`, 1)
	withImageInput = strings.Replace(withImageInput, `"total_tokens":665`, `"total_tokens":680`, 1)
	withImageInput = strings.Replace(withImageInput, `"text_tokens":25,"image_tokens":0`, `"text_tokens":25,"image_tokens":15`, 1)
	usage, err = parseAPIMartImageUsage([]byte(withImageInput), true)
	require.NoError(t, err)
	require.Equal(t, OpenAIUsage{InputTokens: 40, OutputTokens: 640, ImageInputTokens: 15, ImageOutputTokens: 640}, usage)
	require.Equal(t, 25, apimartPublicImageUsage(usage)["input_tokens_details"].(map[string]int)["text_tokens"])
	_, err = parseAPIMartImageUsage([]byte(withImageInput), false)
	require.Error(t, err)
	_, err = parseAPIMartImageUsage([]byte(apimartProviderTestUsage), true)
	require.Error(t, err)

	withTextCache := strings.Replace(apimartProviderTestUsage, `{"text_tokens":25,"image_tokens":0}`, `{"text_tokens":25,"image_tokens":0,"cached_tokens":5,"cached_tokens_details":{"text_tokens":5,"image_tokens":0}}`, 1)
	usage, err = parseAPIMartImageUsage([]byte(withTextCache), false)
	require.NoError(t, err)
	require.EqualValues(t, 5, usage.CacheReadInputTokens)

	for _, bad := range []string{
		"",
		`{"credits_cost":1.25,"cost":0.125}`,
		`{"input_tokens":25,"output_tokens":640}`,
		strings.Replace(withTextCache, `"text_tokens":5,"image_tokens":0`, `"text_tokens":0,"image_tokens":5`, 1),
		strings.Replace(withTextCache, `"cached_tokens_details":{"text_tokens":5,"image_tokens":0}`, `"ignored":0`, 1),
		strings.Replace(apimartProviderTestUsage, `"total_tokens":665`, `"total_tokens":666`, 1),
		strings.Replace(apimartProviderTestUsage, `"input_tokens":25`, `"input_tokens":25,"prompt_tokens":30`, 1),
		strings.Replace(apimartProviderTestUsage, `"input_tokens":25`, `"input_tokens":25,"input_tokens":26`, 1),
		strings.Replace(apimartProviderTestUsage, `"image_tokens":640`, `"image_tokens":639`, 1),
		strings.Replace(apimartProviderTestUsage, `"image_tokens":640`, `"image_tokens":"640"`, 1),
	} {
		_, err := parseAPIMartImageUsage([]byte(bad), false)
		require.Error(t, err, bad)
	}
}
