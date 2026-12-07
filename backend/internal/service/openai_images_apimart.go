package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const (
	AccountExtraAPIMartImageTokenUsage = "apimart_image_token_usage_enabled"

	apimartImageHost         = "api.apimart.ai"
	apimartSunburstModel     = "gpt-image-2.6-sunburst"
	apimartMAIModel          = "mai-image-2.7"
	apimartImageTaskTimeout  = 4 * time.Minute
	apimartImageCallTimeout  = 30 * time.Second
	apimartImagePollInterval = 3 * time.Second
)

var apimartImageTaskID = regexp.MustCompile("^task[_-][A-Za-z0-9_-]{1,128}$")

type APIMartImageCompletion struct {
	Result  *OpenAIForwardResult
	Body    []byte
	taskID  string
	pricing *ResolvedPricing
}

func isAPIMartImageModel(model string) bool {
	return model == apimartSunburstModel || model == apimartMAIModel
}

// APIMartImagesModel identifies the two image models on the APIMart account.
// A malformed base on the official hostname is still routed to the adapter so
// ForwardAPIMartImages can reject it before attaching credentials.
func APIMartImagesModel(account *Account, requestedModel, channelMappedModel string) string {
	if account == nil || !account.IsOpenAI() || account.Type != AccountTypeAPIKey {
		return ""
	}
	base, err := url.Parse(account.GetOpenAIBaseURL())
	if err != nil || !strings.EqualFold(strings.TrimSuffix(base.Hostname(), "."), apimartImageHost) {
		return ""
	}
	if mapped := strings.TrimSpace(channelMappedModel); mapped != "" {
		requestedModel = mapped
	}
	model := strings.ToLower(strings.TrimSpace(account.GetMappedModel(requestedModel)))
	if isAPIMartImageModel(model) {
		return model
	}
	return ""
}

// APIMartImagesRoutingPlan uses full account records because compact
// scheduler snapshots omit the upstream URL and the Token usage opt-in.
type APIMartImagesRoutingPlan struct {
	MayRoute    bool
	ExcludedIDs map[int64]struct{}
	Blocked     *OpenAIImagesUpstreamError
}

func (s *OpenAIGatewayService) PlanAPIMartImagesRouting(ctx context.Context, groupID *int64, requestedModel, routingModel, mappedModel string, requiresAPIMart bool) APIMartImagesRoutingPlan {
	plan := APIMartImagesRoutingPlan{ExcludedIDs: make(map[int64]struct{})}
	if s.accountRepo == nil {
		plan.MayRoute = true
		return plan
	}
	accounts, err := s.listSchedulableOpenAIAccountRecords(ctx, groupID, PlatformOpenAI)
	if err != nil {
		// An unavailable inventory must not let a heartbeat precommit a
		// request the scheduler can still route through its snapshot.
		plan.MayRoute = true
		return plan
	}
	for i := range accounts {
		account := &accounts[i]
		model := APIMartImagesModel(account, requestedModel, mappedModel)
		if requiresAPIMart && !RequiresAPIMartImagesAccount(model) {
			plan.ExcludedIDs[account.ID] = struct{}{}
			continue
		}
		if model == "" || !account.IsModelSupported(routingModel) {
			continue
		}
		if blocked := APIMartImagesAccountError(account); blocked != nil {
			plan.ExcludedIDs[account.ID] = struct{}{}
			if plan.Blocked == nil {
				plan.Blocked = blocked
			}
			continue
		}
		plan.MayRoute = true
	}
	return plan
}

// APIMartImagesAccountError identifies account-specific failures before paid
// dispatch. Failures during or after submission must remain terminal.
func APIMartImagesAccountError(account *Account) *OpenAIImagesUpstreamError {
	var code, message string
	switch {
	case !validAPIMartImageBase(account):
		code, message = "apimart_invalid_account", "APIMart images require the official HTTPS API base URL"
	case !account.getExtraBool(AccountExtraAPIMartImageTokenUsage):
		code, message = "apimart_usage_unverified", "APIMart image Token usage is disabled for this account"
	case !account.IsShadow() && strings.TrimSpace(account.GetOpenAIProtocolAPIKey()) == "":
		code, message = "apimart_credentials_unavailable", "APIMart credentials are unavailable"
	default:
		return nil
	}
	return &OpenAIImagesUpstreamError{StatusCode: http.StatusServiceUnavailable, Code: code, Message: message}
}

func validAPIMartImageBase(account *Account) bool {
	if account == nil || !account.IsOpenAI() || account.Type != AccountTypeAPIKey {
		return false
	}
	u, err := url.Parse(account.GetOpenAIBaseURL())
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), apimartImageHost) &&
		(u.Port() == "" || u.Port() == "443") && u.User == nil && u.Opaque == "" && u.RawQuery == "" &&
		!u.ForceQuery && u.Fragment == "" && u.RawPath == "" &&
		slices.Contains([]string{"", "/", "/v1", "/v1/"}, u.Path)
}

// ForwardAPIMartImages holds the result until the caller has recorded usage.
func (s *OpenAIGatewayService) ForwardAPIMartImages(
	ctx context.Context, c *gin.Context, account *Account, body []byte, parsed *OpenAIImagesRequest,
	upstreamModel string, apiKey *APIKey,
) (*APIMartImageCompletion, error) {
	started := time.Now()
	if !isAPIMartImageModel(upstreamModel) {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_invalid_account", "APIMart images require a supported upstream model", "", false)
	}
	if blocked := APIMartImagesAccountError(account); blocked != nil {
		return nil, apimartImageError(c, blocked.StatusCode, blocked.Code, blocked.Message, "", false)
	}
	if _, err := s.validateUpstreamBaseURL(account.GetOpenAIBaseURL()); err != nil {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_invalid_account", "The APIMart API base URL is not allowed", "", false)
	}
	payload, err := buildAPIMartImageRequest(body, parsed, upstreamModel)
	if err != nil {
		MarkEnterpriseMemberBudgetDefinitiveFailureWithReason(c, "apimart_invalid_request")
		return nil, err
	}
	pricing, err := s.preflightAPIMartImagePricing(ctx, apiKey, upstreamModel)
	if err != nil {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_channel_pricing_required", "APIMart images require complete channel Token pricing", "", false)
	}
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_credentials_unavailable", "APIMart credentials are unavailable", "", false)
	}
	if ctx.Err() != nil {
		return nil, apimartImageError(c, http.StatusGatewayTimeout, "apimart_request_cancelled", "The request ended before APIMart image submission", "", false)
	}

	deadline := started.Add(apimartImageTaskTimeout)
	if previous, ok := ctx.Deadline(); ok && previous.Before(deadline) {
		deadline = previous
	}
	// Continue polling after a client disconnect so a paid task can be settled.
	// Keep any earlier deadline from the gateway's local async worker.
	taskCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	SetOpsUpstreamModel(c, upstreamModel)
	upstreamStarted := time.Now()
	defer func() { SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(upstreamStarted).Milliseconds()) }()
	task, err := s.runAPIMartImageTask(taskCtx, c, account, token, proxyURL, payload, apimartImagePollInterval)
	if err != nil {
		return nil, err
	}
	usage, err := parseAPIMartImageUsage(task.Usage)
	if err != nil {
		return nil, apimartImageError(c, http.StatusBadGateway, "apimart_usage_unavailable", "APIMart did not report verifiable Token usage for the image", task.ID, true)
	}
	if task.Created <= 0 {
		task.Created = started.Unix()
	}
	response := struct {
		Created int64 `json:"created"`
		Data    [1]struct {
			URL string `json:"url"`
		} `json:"data"`
		Usage map[string]any `json:"usage"`
	}{Created: task.Created, Usage: apimartPublicImageUsage(usage)}
	response.Data[0].URL = task.URL
	responseBody, err := json.Marshal(response)
	if err != nil {
		return nil, apimartImageError(c, http.StatusBadGateway, "apimart_response_invalid", "Could not format the APIMart image result", task.ID, true)
	}
	headers := http.Header{}
	headers.Set("X-Request-Id", task.ID)
	return &APIMartImageCompletion{
		Result: &OpenAIForwardResult{
			RequestID:        task.ID,
			UpstreamHeaders:  headers,
			ResponseHeaders:  headers.Clone(),
			Model:            parsed.Model,
			UpstreamModel:    upstreamModel,
			BillingModel:     upstreamModel,
			UpstreamEndpoint: openAIImagesGenerationsEndpoint,
			Usage:            usage,
			Duration:         time.Since(started),
			ImageCount:       1,
			ImageSize:        parsed.SizeTier,
			ImageInputSize:   parsed.Size,
		},
		Body: responseBody, taskID: task.ID, pricing: pricing,
	}, nil
}

type apimartImagePayload struct {
	Model      string `json:"model"`
	Prompt     string `json:"prompt"`
	N          int    `json:"n"`
	Size       string `json:"size,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Quality    string `json:"quality,omitempty"`
}

func buildAPIMartImageRequest(body []byte, parsed *OpenAIImagesRequest, model string) ([]byte, error) {
	if parsed == nil || parsed.Multipart || parsed.Endpoint != openAIImagesGenerationsEndpoint {
		return nil, invalidAPIMartImageRequest("", "APIMart supports JSON text-to-image generation")
	}
	if !gjson.ValidBytes(body) || !uniqueAPIMartJSONObject(gjson.ParseBytes(body)) {
		return nil, invalidAPIMartImageRequest("", "APIMart image parameters must be a JSON object with unique fields")
	}
	var request struct {
		apimartImagePayload
		Stream         bool   `json:"stream"`
		ResponseFormat string `json:"response_format"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return nil, invalidAPIMartImageRequest(typeErr.Field, "Invalid APIMart image parameter type")
		}
		if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			param, _ := strconv.Unquote(name)
			if len(param) > 64 {
				param = ""
			}
			return nil, invalidAPIMartImageRequest(param, "Unsupported APIMart image parameter")
		}
		return nil, invalidAPIMartImageRequest("", "Invalid APIMart image request")
	}
	if request.Stream || parsed.Stream {
		return nil, invalidAPIMartImageRequest("stream", "APIMart images support non-streaming requests")
	}
	if (gjson.GetBytes(body, "n").Exists() && request.N != 1) || parsed.N > 1 {
		return nil, invalidAPIMartImageRequest("n", "APIMart images require n=1")
	}
	if format := strings.ToLower(strings.TrimSpace(request.ResponseFormat)); format != "" && format != "url" {
		return nil, invalidAPIMartImageRequest("response_format", "APIMart images support response_format=url")
	}

	payload := request.apimartImagePayload
	payload.Model = model
	payload.N = 1
	payload.Size = strings.ToLower(strings.TrimSpace(payload.Size))
	payload.Resolution = strings.ToLower(strings.TrimSpace(payload.Resolution))
	payload.Quality = strings.ToLower(strings.TrimSpace(payload.Quality))
	maxPrompt := 32_000
	if model == apimartMAIModel {
		maxPrompt = 20_000
		if payload.Resolution != "" && payload.Resolution != "1k" && payload.Resolution != "2k" {
			return nil, invalidAPIMartImageRequest("resolution", "mai-image-2.7 supports 1K and 2K resolution")
		}
		if payload.Quality != "" {
			return nil, invalidAPIMartImageRequest("quality", "mai-image-2.7 does not accept a quality parameter")
		}
		payload.Resolution = strings.ToUpper(payload.Resolution)
	} else {
		if !slices.Contains([]string{"", "1k", "2k", "4k"}, payload.Resolution) {
			return nil, invalidAPIMartImageRequest("resolution", "Sunburst supports 1k, 2k and 4k resolution")
		}
		if !slices.Contains([]string{"", "auto", "low", "medium", "high", "xhigh", "max"}, payload.Quality) {
			return nil, invalidAPIMartImageRequest("quality", "Sunburst quality must be auto, low, medium, high, xhigh or max")
		}
	}
	if strings.TrimSpace(payload.Prompt) == "" || utf8.RuneCountInString(payload.Prompt) > maxPrompt {
		return nil, invalidAPIMartImageRequest("prompt", fmt.Sprintf("APIMart prompt must contain 1–%d characters", maxPrompt))
	}
	if !validAPIMartImageSize(payload.Size, payload.Resolution, model == apimartMAIModel) {
		return nil, invalidAPIMartImageRequest("size", "Use a supported aspect ratio or exact image dimensions without resolution")
	}
	return json.Marshal(payload)
}

func validAPIMartImageSize(size, resolution string, mai bool) bool {
	if size == "" {
		return true
	}
	if strings.Contains(size, "x") {
		width, height, ok := parseAPIMartSizePair(size, "x")
		if !ok || resolution != "" || width > 6000 || height > 6000 {
			return false
		}
		if mai {
			return width >= 768 && height >= 768 && width*height <= 4_194_304
		}
		return width <= 3840 && height <= 3840 && width%16 == 0 && height%16 == 0 &&
			width <= height*3 && height <= width*3 && width*height >= 655_360 && width*height <= 8_294_400
	}
	if mai {
		width, height, ok := parseAPIMartSizePair(size, ":")
		return ok && float64(width)/float64(height) <= 4 && float64(height)/float64(width) <= 4
	}
	return slices.Contains([]string{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5",
		"16:9", "9:16", "2:1", "1:2", "21:9", "9:21", "3:1", "1:3"}, size)
}

func parseAPIMartSizePair(size, separator string) (int, int, bool) {
	left, right, ok := strings.Cut(size, separator)
	width, widthErr := strconv.Atoi(left)
	height, heightErr := strconv.Atoi(right)
	return width, height, ok && widthErr == nil && heightErr == nil && width > 0 && height > 0
}

type apimartImageTaskResult struct {
	ID      string
	URL     string
	Usage   json.RawMessage
	Created int64
}

type apimartImageTaskEnvelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
}

func (s *OpenAIGatewayService) runAPIMartImageTask(
	ctx context.Context, c *gin.Context, account *Account, token, proxyURL string, payload []byte, pollInterval time.Duration,
) (apimartImageTaskResult, error) {
	var empty apimartImageTaskResult
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)))
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+apimartImageHost+openAIImagesGenerationsEndpoint, bytes.NewReader(payload))
	if err != nil || ctx.Err() != nil {
		return empty, apimartImageError(c, http.StatusGatewayTimeout, "apimart_request_cancelled", "The request ended before APIMart image submission", "", false)
	}
	post.Header.Set("Authorization", "Bearer "+token)
	post.Header.Set("Content-Type", "application/json")
	post.Header.Set("Accept", "application/json")
	if userAgent := account.GetOpenAIUserAgent(); userAgent != "" {
		post.Header.Set("User-Agent", userAgent)
	}
	// A paid POST must be non-replayable, including after a network write error.
	post.GetBody = nil
	MarkEnterpriseMemberExternalTaskCommitted(c)
	status, _, body, err := s.requestAPIMartImageTask(post, account, proxyURL)
	if err != nil {
		return empty, apimartImageSubmitError(c, 0)
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return empty, apimartImageSubmitError(c, status)
	}
	var envelope apimartImageTaskEnvelope
	if !decodeAPIMartImageEnvelope(body, &envelope) {
		return empty, apimartImageSubmitError(c, 0)
	}
	if envelope.Code != http.StatusOK {
		return empty, apimartImageSubmitError(c, envelope.Code)
	}
	var tasks []struct {
		ID string `json:"task_id"`
	}
	if err := json.Unmarshal(envelope.Data, &tasks); err != nil || len(tasks) != 1 ||
		!uniqueAPIMartJSONObject(gjson.ParseBytes(envelope.Data).Get("0")) || !apimartImageTaskID.MatchString(tasks[0].ID) {
		return empty, apimartImageSubmitError(c, 0)
	}
	id := tasks[0].ID
	logger.L().Info("apimart.image_task_submitted", zap.Int64("account_id", account.ID), zap.String("task_id", id))
	poll, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+apimartImageHost+"/v1/tasks/"+id, nil)
	if err != nil {
		return empty, invalidAPIMartImageTask(c, id)
	}
	for _, header := range []string{"Authorization", "Accept", "User-Agent"} {
		if value := post.Header.Get(header); value != "" {
			poll.Header.Set(header, value)
		}
	}

	backoff := pollInterval
	initialNotFoundRetries := 2
	for ctx.Err() == nil {
		status, retryAfter, body, err := s.requestAPIMartImageTask(poll, account, proxyURL)
		if ctx.Err() != nil {
			break
		}
		if errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			return empty, invalidAPIMartImageTask(c, id)
		}
		if err == nil && status == http.StatusOK {
			if !decodeAPIMartImageEnvelope(body, &envelope) {
				return empty, invalidAPIMartImageTask(c, id)
			}
			status = envelope.Code
		}
		delay := pollInterval
		switch {
		case err != nil || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 && status <= 599:
			delay = backoff
			if requested := apimartImageRetryAfter(retryAfter); requested > delay {
				delay = requested
			}
			backoff = min(2*backoff, 15*time.Second)
		case status == http.StatusNotFound && initialNotFoundRetries > 0:
			initialNotFoundRetries--
		case status != http.StatusOK:
			return empty, invalidAPIMartImageTask(c, id)
		default:
			initialNotFoundRetries = 0
			result, pending, err := parseAPIMartImageTask(c, id, envelope.Data)
			if !pending {
				return result, err
			}
			backoff = pollInterval
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return empty, apimartImageError(c, http.StatusGatewayTimeout, "apimart_task_timeout", "Timed out waiting for the APIMart image task", id, true)
}

func (s *OpenAIGatewayService) requestAPIMartImageTask(req *http.Request, account *Account, proxyURL string) (int, string, []byte, error) {
	ctx, cancel := context.WithTimeout(req.Context(), apimartImageCallTimeout)
	defer cancel()
	resp, err := s.doOpenAIUpstream(req.WithContext(ctx), proxyURL, account)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return 0, "", nil, err
	}
	if resp == nil || resp.Body == nil {
		return 0, "", nil, errors.New("missing APIMart response body")
	}
	retryAfter := resp.Header.Get("Retry-After")
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return resp.StatusCode, retryAfter, nil, nil
	}
	body, err := readUpstreamResponseBodyLimited(resp.Body, resolveUpstreamResponseReadLimit(s.cfg))
	return resp.StatusCode, retryAfter, body, err
}

func decodeAPIMartImageEnvelope(body []byte, envelope *apimartImageTaskEnvelope) bool {
	*envelope = apimartImageTaskEnvelope{}
	return gjson.ValidBytes(body) && uniqueAPIMartJSONObject(gjson.ParseBytes(body)) && json.Unmarshal(body, envelope) == nil
}

func parseAPIMartImageTask(c *gin.Context, id string, raw json.RawMessage) (apimartImageTaskResult, bool, error) {
	var empty apimartImageTaskResult
	if !uniqueAPIMartJSONObject(gjson.ParseBytes(raw)) {
		return empty, false, invalidAPIMartImageTask(c, id)
	}
	var task struct {
		ID      json.RawMessage `json:"id"`
		Status  string          `json:"status"`
		Created json.RawMessage `json:"created"`
		Usage   json.RawMessage `json:"usage"`
		Result  struct {
			Images []struct {
				URLs []string `json:"url"`
			} `json:"images"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &task) != nil {
		return empty, false, invalidAPIMartImageTask(c, id)
	}
	if len(task.ID) > 0 {
		var returnedID string
		if json.Unmarshal(task.ID, &returnedID) != nil || returnedID != id {
			return empty, false, invalidAPIMartImageTask(c, id)
		}
	}
	switch task.Status {
	case "submitted", "pending", "processing":
		return empty, true, nil
	case "failed":
		return empty, false, apimartImageError(c, http.StatusBadGateway, "apimart_task_failed", "The APIMart image task failed", id, false)
	case "cancelled", "canceled":
		return empty, false, apimartImageError(c, http.StatusBadGateway, "apimart_task_cancelled", "The APIMart image task was cancelled", id, true)
	case "completed":
		result := gjson.GetBytes(raw, "result")
		if !uniqueAPIMartJSONObject(result) || !uniqueAPIMartJSONObject(result.Get("images.0")) ||
			len(task.Result.Images) != 1 || len(task.Result.Images[0].URLs) != 1 {
			return empty, false, invalidAPIMartImageTask(c, id)
		}
		imageURL := task.Result.Images[0].URLs[0]
		u, err := url.Parse(imageURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
			(u.Port() != "" && u.Port() != "443") || rejectPrivateImageHost(imageURL) != nil {
			return empty, false, invalidAPIMartImageTask(c, id)
		}
		var created int64
		_ = json.Unmarshal(task.Created, &created)
		return apimartImageTaskResult{ID: id, URL: imageURL, Usage: task.Usage, Created: created}, false, nil
	default:
		return empty, false, invalidAPIMartImageTask(c, id)
	}
}

func apimartImageSubmitError(c *gin.Context, status int) *OpenAIImagesUpstreamError {
	if status >= 400 && status < 500 && status != http.StatusRequestTimeout {
		clientStatus := http.StatusBadGateway
		switch status {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			clientStatus = http.StatusBadRequest
		case http.StatusTooManyRequests:
			clientStatus = http.StatusTooManyRequests
		}
		return apimartImageError(c, clientStatus, "apimart_submission_rejected", "APIMart rejected the image submission", "", false)
	}
	return apimartImageError(c, http.StatusBadGateway, "apimart_submission_unknown", "Could not confirm the APIMart image submission", "", true)
}

func invalidAPIMartImageTask(c *gin.Context, id string) *OpenAIImagesUpstreamError {
	return apimartImageError(c, http.StatusBadGateway, "apimart_task_result_invalid", "Could not verify the APIMart image task result", id, true)
}

func invalidAPIMartImageRequest(param, message string) *OpenAIImagesUpstreamError {
	return &OpenAIImagesUpstreamError{StatusCode: http.StatusBadRequest, ErrorType: "invalid_request_error", Code: "apimart_invalid_request", Param: param, Message: message}
}

func apimartImageError(c *gin.Context, status int, code, message, taskID string, ambiguous bool) *OpenAIImagesUpstreamError {
	if ambiguous {
		MarkEnterpriseMemberBudgetOutcomeAmbiguousWithReason(c, code)
	} else {
		MarkEnterpriseMemberBudgetDefinitiveFailureWithReason(c, code)
	}
	return &OpenAIImagesUpstreamError{StatusCode: status, Code: code, Message: message, UpstreamRequestID: taskID}
}

func apimartImageRetryAfter(header string) time.Duration {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds > 0 {
		return time.Duration(min(seconds, int64(apimartImageTaskTimeout/time.Second))) * time.Second
	}
	if due, err := http.ParseTime(header); err == nil {
		return min(time.Until(due), apimartImageTaskTimeout)
	}
	return 0
}

// The customer is charged from the observed split. Costs and Credits do not
// identify the token categories, even if paired with a finished image.
func parseAPIMartImageUsage(raw []byte) (OpenAIUsage, error) {
	value := gjson.ParseBytes(raw)
	input := value.Get("input_tokens_details")
	output := value.Get("output_tokens_details")
	if !gjson.ValidBytes(raw) || !uniqueAPIMartJSONObject(value) || !uniqueAPIMartJSONObject(input) || !uniqueAPIMartJSONObject(output) {
		return OpenAIUsage{}, errors.New("invalid APIMart image Token usage")
	}

	inputTokens, inputOK := apimartUsageCount(value.Get("input_tokens"))
	textInput, textOK := apimartUsageCount(input.Get("text_tokens"))
	imageInput, imageOK := apimartUsageCount(input.Get("image_tokens"))
	// This adapter submits text-to-image requests without reference images.
	if !inputOK || !textOK || !imageOK || imageInput != 0 || textInput != inputTokens {
		return OpenAIUsage{}, errors.New("invalid APIMart image input Token split")
	}
	outputTokens, outputOK := apimartUsageCount(value.Get("output_tokens"))
	imageOutput, imageOutputOK := apimartUsageCount(output.Get("image_tokens"))
	if !outputOK || !imageOutputOK || imageOutput == 0 || imageOutput != outputTokens {
		return OpenAIUsage{}, errors.New("invalid APIMart image output Token split")
	}
	if text := output.Get("text_tokens"); text.Exists() {
		if count, ok := apimartUsageCount(text); !ok || count != 0 {
			return OpenAIUsage{}, errors.New("inconsistent APIMart image output Token split")
		}
	}
	if total := value.Get("total_tokens"); total.Exists() {
		if count, ok := boundedJSONNonNegativeInt(total); !ok || int64(count) != int64(inputTokens)+int64(outputTokens) {
			return OpenAIUsage{}, errors.New("inconsistent APIMart total Token count")
		}
	}
	for _, path := range []string{
		"prompt_tokens", "completion_tokens", "prompt_tokens_details", "completion_tokens_details",
		"image_input_tokens", "image_output_tokens", "cache_read_input_tokens", "cache_read_tokens", "cached_tokens",
		"cache_write_tokens", "cache_creation_input_tokens", "cache_write_input_tokens", "cache_creation_tokens",
		"input_tokens_details.cache_write_tokens", "input_tokens_details.cache_creation_tokens", "svg_usage",
	} {
		if value.Get(path).Exists() {
			return OpenAIUsage{}, errors.New("unsupported APIMart image Token counters")
		}
	}
	cacheRead, err := parseAPIMartTextCache(input, textInput)
	if err != nil {
		return OpenAIUsage{}, err
	}
	return OpenAIUsage{InputTokens: inputTokens, OutputTokens: outputTokens, CacheReadInputTokens: cacheRead, ImageOutputTokens: imageOutput}, nil
}

func apimartPublicImageUsage(usage OpenAIUsage) map[string]any {
	input := map[string]int{"text_tokens": usage.InputTokens, "image_tokens": usage.ImageInputTokens}
	if usage.CacheReadInputTokens > 0 {
		input["cached_tokens"] = usage.CacheReadInputTokens
	}
	return map[string]any{
		"input_tokens":         usage.InputTokens,
		"input_tokens_details": input,
		"output_tokens":        usage.OutputTokens,
		"output_tokens_details": map[string]int{
			"text_tokens":  usage.OutputTokens - usage.ImageOutputTokens,
			"image_tokens": usage.ImageOutputTokens,
		},
		"total_tokens": int64(usage.InputTokens) + int64(usage.OutputTokens),
	}
}

func parseAPIMartTextCache(input gjson.Result, textInput int) (int, error) {
	total := input.Get("cached_tokens")
	details := input.Get("cached_tokens_details")
	if !total.Exists() && !details.Exists() {
		return 0, nil
	}
	cacheRead, ok := apimartUsageCount(total)
	if ok && cacheRead == 0 && !details.Exists() {
		return 0, nil
	}
	textCache, textOK := apimartUsageCount(details.Get("text_tokens"))
	imageCache, imageOK := apimartUsageCount(details.Get("image_tokens"))
	if !ok || !uniqueAPIMartJSONObject(details) || !textOK || !imageOK || imageCache != 0 ||
		textCache != cacheRead || textCache > textInput {
		return 0, errors.New("invalid APIMart image cached Token split")
	}
	return cacheRead, nil
}

func apimartUsageCount(value gjson.Result) (int, bool) {
	count, ok := boundedJSONNonNegativeInt(value)
	return count, ok && count <= math.MaxInt32
}

func uniqueAPIMartJSONObject(value gjson.Result) bool {
	if !value.IsObject() {
		return false
	}
	fields := make(map[string]struct{})
	unique := true
	value.ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		_, exists := fields[name]
		// encoding/json folds case, whereas the gateway's moderation and
		// billing readers use exact keys. Require one canonical spelling.
		if exists || name != strings.ToLower(name) {
			unique = false
			return false
		}
		fields[name] = struct{}{}
		return true
	})
	return unique
}
