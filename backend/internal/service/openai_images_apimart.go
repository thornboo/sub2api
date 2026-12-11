package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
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
	apimartSeedreamModel     = "seedream-5-5"
	apimartNanoBananaModel   = "gemini-nano-banana-3"
	apimartImageTaskTimeout  = 4 * time.Minute
	apimartImageCallTimeout  = 30 * time.Second
	apimartImagePollInterval = 3 * time.Second
	apimartSunburstMaxImages = 16
	apimartMAIMaxImages      = 5
	apimartImageDataMaxBytes = 20 << 20
)

var apimartImageTaskID = regexp.MustCompile("^task[_-][A-Za-z0-9_-]{1,128}$")

type APIMartImageCompletion struct {
	Result        *OpenAIForwardResult
	Body          []byte
	taskID        string
	pricing       *ResolvedPricing
	seedreamQuote *apimartSeedreamQuote
}

func isAPIMartImageModel(model string) bool {
	return model == apimartSunburstModel || RequiresAPIMartImagesAccount(model)
}

// APIMartImagesModel identifies supported image models on the APIMart account.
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
	quotedPayload := gjson.ParseBytes(payload)
	references := len(quotedPayload.Get("image_urls").Array())
	pricing, err := s.preflightAPIMartImagePricing(ctx, apiKey, upstreamModel)
	if err != nil {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_channel_pricing_required", "APIMart images require complete channel pricing", "", false)
	}
	var seedreamQuote *apimartSeedreamQuote
	if upstreamModel == apimartSeedreamModel {
		tier, tierErr := apimartSeedreamBillingTier(apimartImagePayload{
			Size: quotedPayload.Get("size").String(), Resolution: quotedPayload.Get("resolution").String(),
		})
		if tierErr != nil {
			return nil, tierErr
		}
		seedreamQuote, err = s.quoteAPIMartSeedream(pricing, tier, references)
		if err != nil {
			return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_channel_pricing_required", "Seedream requires explicit image tier and reference image pricing", "", false)
		}
	} else if references > 0 && (pricing.channelPricing == nil || !validAPIMartPrice(pricing.channelPricing.ImageInputPrice)) {
		return nil, apimartImageError(c, http.StatusServiceUnavailable, "apimart_channel_pricing_required", "APIMart image edits require an image input Token price", "", false)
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
	var usage OpenAIUsage
	var publicUsage map[string]any
	imageSize := parsed.SizeTier
	if seedreamQuote != nil {
		imageSize = seedreamQuote.tier
		if !seedreamQuote.matchesCredits(task.CreditsCost) {
			return nil, apimartImageError(c, http.StatusBadGateway, "apimart_usage_unavailable", "APIMart did not report a Seedream charge that matches the quoted image and reference prices", task.ID, true)
		}
	} else {
		usage, err = parseAPIMartImageUsageForModel(task.Usage, references > 0, upstreamModel)
		if err != nil {
			return nil, apimartImageError(c, http.StatusBadGateway, "apimart_usage_unavailable", "APIMart did not report verifiable Token usage for the image", task.ID, true)
		}
		publicUsage = apimartPublicImageUsage(usage)
	}
	if task.Created <= 0 {
		task.Created = started.Unix()
	}
	response := struct {
		Created int64 `json:"created"`
		Data    [1]struct {
			URL string `json:"url"`
		} `json:"data"`
		Usage map[string]any `json:"usage,omitempty"`
	}{Created: task.Created, Usage: publicUsage}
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
			ImageSize:        imageSize,
			ImageInputSize:   parsed.Size,
		},
		Body: responseBody, taskID: task.ID, pricing: pricing, seedreamQuote: seedreamQuote,
	}, nil
}

type apimartImagePayload struct {
	Model      string   `json:"model"`
	Prompt     string   `json:"prompt"`
	N          int      `json:"n"`
	Size       string   `json:"size,omitempty"`
	Resolution string   `json:"resolution,omitempty"`
	Quality    string   `json:"quality,omitempty"`
	ImageURLs  []string `json:"image_urls,omitempty"`
	MaskURL    string   `json:"mask_url,omitempty"`
}

type apimartImageJSONRequest struct {
	apimartImagePayload
	Stream         bool              `json:"stream"`
	ResponseFormat string            `json:"response_format"`
	Images         []apimartImageRef `json:"images"`
	Mask           *apimartImageRef  `json:"mask"`
}

type apimartImageRef struct {
	ImageURL string `json:"image_url"`
	FileID   string `json:"file_id"`
}

func buildAPIMartImageRequest(body []byte, parsed *OpenAIImagesRequest, model string) ([]byte, error) {
	if parsed == nil {
		return nil, invalidAPIMartImageRequest("", "APIMart supports JSON text-to-image generation")
	}
	if parsed.IsEdits() || parsed.Multipart && len(parsed.Uploads) > 0 || apimartJSONHasImageInput(body) {
		return buildAPIMartImageEditRequest(body, parsed, model)
	}
	if parsed.Multipart || parsed.Endpoint != openAIImagesGenerationsEndpoint {
		return nil, invalidAPIMartImageRequest("", "APIMart supports JSON text-to-image generation")
	}
	var request apimartImageJSONRequest
	if err := decodeAPIMartImageJSON(body, &request); err != nil {
		return nil, err
	}
	if len(request.Images) > 0 || request.Mask != nil || request.MaskURL != "" || len(request.ImageURLs) > 0 {
		return nil, invalidAPIMartImageRequest("image_urls", "APIMart image edits require a reference image")
	}
	return finalizeAPIMartImagePayload(request, parsed, model, body)
}

func buildAPIMartImageEditRequest(body []byte, parsed *OpenAIImagesRequest, model string) ([]byte, error) {
	if parsed.Endpoint != openAIImagesGenerationsEndpoint && parsed.Endpoint != openAIImagesEditsEndpoint {
		return nil, invalidAPIMartImageRequest("", "APIMart image edits require a reference image")
	}
	var request apimartImageJSONRequest
	if parsed.Multipart {
		request.Prompt = parsed.Prompt
		request.N = parsed.N
		request.Size = parsed.Size
		request.Quality = parsed.Quality
		request.Stream = parsed.Stream
		request.ResponseFormat = parsed.ResponseFormat
		resolution, err := apimartMultipartText(body, parsed.ContentType, "resolution")
		if err != nil {
			return nil, err
		}
		request.Resolution = resolution
	} else if err := decodeAPIMartImageJSON(body, &request); err != nil {
		return nil, err
	}

	images := make([]string, 0, len(parsed.InputImageURLs)+len(parsed.Uploads)+len(request.ImageURLs)+len(request.Images))
	seen := make(map[string]struct{})
	addImage := func(raw string) error {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return invalidAPIMartImageRequest("image_urls", "APIMart image edits require a reference image")
		}
		if err := validateAPIMartImageReference(raw, false); err != nil {
			return invalidAPIMartImageRequest("image_urls", "APIMart reference images must be public HTTPS URLs or image data URLs")
		}
		if _, ok := seen[raw]; ok {
			return nil
		}
		seen[raw] = struct{}{}
		images = append(images, raw)
		return nil
	}
	for _, imageURL := range parsed.InputImageURLs {
		if err := addImage(imageURL); err != nil {
			return nil, err
		}
	}
	for _, upload := range parsed.Uploads {
		dataURL, err := apimartUploadDataURL(upload, false)
		if err != nil {
			return nil, invalidAPIMartImageRequest("image", "APIMart reference images must be PNG, JPEG, WebP, or GIF up to 20MB")
		}
		if err := addImage(dataURL); err != nil {
			return nil, err
		}
	}
	if !parsed.Multipart {
		for _, imageURL := range request.ImageURLs {
			if err := addImage(imageURL); err != nil {
				return nil, err
			}
		}
		for _, image := range request.Images {
			if image.FileID != "" {
				return nil, invalidAPIMartImageRequest("file_id", "APIMart reference images do not accept file_id")
			}
			if err := addImage(image.ImageURL); err != nil {
				return nil, err
			}
		}
	}
	limit := apimartSunburstMaxImages
	switch model {
	case apimartMAIModel:
		limit = apimartMAIMaxImages
	case apimartSeedreamModel:
		limit = 10
	case apimartNanoBananaModel:
		limit = 14
	}
	if len(images) == 0 {
		return nil, invalidAPIMartImageRequest("image_urls", "APIMart image edits require a reference image")
	}
	if len(images) > limit {
		return nil, invalidAPIMartImageRequest("image_urls", fmt.Sprintf("APIMart accepts at most %d reference images for this model", limit))
	}

	mask, err := apimartEditMask(body, parsed, request)
	if err != nil {
		return nil, err
	}
	if mask != "" && model == apimartMAIModel {
		return nil, invalidAPIMartImageRequest("mask", "mai-image-2.7 does not accept a mask")
	}
	request.ImageURLs = images
	request.MaskURL = mask
	request.Images = nil
	request.Mask = nil
	return finalizeAPIMartImagePayload(request, parsed, model, body)
}

func apimartEditMask(body []byte, parsed *OpenAIImagesRequest, request apimartImageJSONRequest) (string, error) {
	mask := strings.TrimSpace(parsed.MaskImageURL)
	if parsed.MaskUpload != nil {
		dataURL, err := apimartUploadDataURL(*parsed.MaskUpload, true)
		if err != nil {
			return "", invalidAPIMartImageRequest("mask", "APIMart masks must be PNG data up to 20MB")
		}
		if mask != "" && mask != dataURL {
			return "", invalidAPIMartImageRequest("mask", "APIMart accepts one mask")
		}
		mask = dataURL
	}
	if parsed.Multipart {
		if mask != "" {
			if err := validateAPIMartImageReference(mask, true); err != nil {
				return "", invalidAPIMartImageRequest("mask", "APIMart masks must be public HTTPS URLs or PNG data URLs")
			}
		}
		return mask, nil
	}
	if request.Mask != nil {
		if request.Mask.FileID != "" {
			return "", invalidAPIMartImageRequest("file_id", "APIMart masks do not accept file_id")
		}
		jsonMask := strings.TrimSpace(request.Mask.ImageURL)
		if jsonMask != "" && mask != "" && jsonMask != mask {
			return "", invalidAPIMartImageRequest("mask", "APIMart accepts one mask")
		}
		if mask == "" {
			mask = jsonMask
		}
	}
	if jsonMask := strings.TrimSpace(request.MaskURL); jsonMask != "" {
		if mask != "" && jsonMask != mask {
			return "", invalidAPIMartImageRequest("mask", "APIMart accepts one mask")
		}
		if mask == "" {
			mask = jsonMask
		}
	}
	if mask == "" && gjson.GetBytes(body, "mask").Exists() && request.Mask == nil {
		return "", invalidAPIMartImageRequest("mask", "APIMart masks must be a PNG URL")
	}
	if mask != "" {
		if err := validateAPIMartImageReference(mask, true); err != nil {
			return "", invalidAPIMartImageRequest("mask", "APIMart masks must be public HTTPS URLs or PNG data URLs")
		}
	}
	return mask, nil
}

func finalizeAPIMartImagePayload(request apimartImageJSONRequest, parsed *OpenAIImagesRequest, model string, body []byte) ([]byte, error) {
	if request.Stream || parsed != nil && parsed.Stream {
		return nil, invalidAPIMartImageRequest("stream", "APIMart images support non-streaming requests")
	}
	nSpecified := parsed != nil && parsed.N > 1 || gjson.ValidBytes(body) && gjson.GetBytes(body, "n").Exists() && request.N != 1
	if nSpecified {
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
	payload.MaskURL = strings.TrimSpace(payload.MaskURL)
	maxPrompt := 32_000
	if model == apimartSeedreamModel || model == apimartNanoBananaModel {
		if strings.TrimSpace(payload.Prompt) == "" || utf8.RuneCountInString(payload.Prompt) > maxPrompt {
			return nil, invalidAPIMartImageRequest("prompt", fmt.Sprintf("APIMart prompt must contain 1–%d characters", maxPrompt))
		}
		if err := normalizeAPIMartNewImagePayload(&payload); err != nil {
			return nil, err
		}
		return json.Marshal(payload)
	}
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

func apimartJSONHasImageInput(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	value := gjson.ParseBytes(body)
	return value.Get("image_urls").Exists() || value.Get("images").Exists() || value.Get("mask").Exists() || value.Get("mask_url").Exists()
}

func decodeAPIMartImageJSON(body []byte, dest any) error {
	if !gjson.ValidBytes(body) || !uniqueAPIMartJSONObject(gjson.ParseBytes(body)) {
		return invalidAPIMartImageRequest("", "APIMart image parameters must be a JSON object with unique fields")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return invalidAPIMartImageRequest(typeErr.Field, "Invalid APIMart image parameter type")
		}
		if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			param, _ := strconv.Unquote(name)
			if len(param) > 64 {
				param = ""
			}
			return invalidAPIMartImageRequest(param, "Unsupported APIMart image parameter")
		}
		return invalidAPIMartImageRequest("", "Invalid APIMart image request")
	}
	return nil
}

func apimartMultipartText(body []byte, contentType, name string) (string, error) {
	if len(body) == 0 {
		return "", nil
	}
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		return "", invalidAPIMartImageRequest("", "APIMart image edits require a reference image")
	}
	boundary := strings.TrimSpace(params["boundary"])
	if boundary == "" {
		return "", invalidAPIMartImageRequest("", "APIMart image edits require a reference image")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	var value string
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", invalidAPIMartImageRequest("", "Invalid APIMart image request")
		}
		formName := strings.TrimSpace(part.FormName())
		data, readErr := io.ReadAll(io.LimitReader(part, 4096))
		_ = part.Close()
		if readErr != nil || formName != name || part.FileName() != "" {
			continue
		}
		if found {
			return "", invalidAPIMartImageRequest(name, "APIMart image parameters must not repeat fields")
		}
		found = true
		value = strings.TrimSpace(string(data))
	}
	return value, nil
}

func apimartUploadDataURL(upload OpenAIImagesUpload, mask bool) (string, error) {
	if len(upload.Data) == 0 || len(upload.Data) > apimartImageDataMaxBytes {
		return "", errors.New("invalid APIMart image upload")
	}
	media := strings.ToLower(strings.TrimSpace(upload.ContentType))
	if parsed, _, err := mime.ParseMediaType(media); err == nil {
		media = parsed
	}
	if media == "" || media == "application/octet-stream" {
		media = http.DetectContentType(upload.Data)
	}
	if !allowedAPIMartImageMedia(media, mask) {
		return "", errors.New("unsupported APIMart image media type")
	}
	return "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(upload.Data), nil
}

func validateAPIMartImageReference(raw string, mask bool) error {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(raw), "data:") {
		return validateAPIMartDataImage(raw, mask)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" {
		return errors.New("invalid APIMart image URL")
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return errors.New("invalid APIMart image URL port")
	}
	if err := rejectPrivateImageHost(raw); err != nil {
		return err
	}
	return nil
}

func validateAPIMartDataImage(raw string, mask bool) error {
	header, payload, ok := strings.Cut(raw[len("data:"):], ",")
	if !ok || payload == "" || strings.Contains(payload, ",") {
		return errors.New("invalid APIMart image data URL")
	}
	media, encoding, ok := strings.Cut(header, ";")
	if !ok || !strings.EqualFold(encoding, "base64") || !allowedAPIMartImageMedia(strings.ToLower(media), mask) {
		return errors.New("unsupported APIMart image data URL")
	}
	if len(payload) > apimartImageDataMaxBytes/3*4+4 {
		return errors.New("APIMart image data URL is too large")
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(decoded) == 0 || len(decoded) > apimartImageDataMaxBytes {
		return errors.New("invalid APIMart image data URL")
	}
	return nil
}

func allowedAPIMartImageMedia(media string, mask bool) bool {
	if mask {
		return media == "image/png"
	}
	switch media {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return true
	default:
		return false
	}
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
	ID          string
	URL         string
	Usage       json.RawMessage
	CreditsCost json.RawMessage
	Created     int64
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
		ID          json.RawMessage `json:"id"`
		Status      string          `json:"status"`
		Created     json.RawMessage `json:"created"`
		Usage       json.RawMessage `json:"usage"`
		CreditsCost json.RawMessage `json:"credits_cost"`
		Result      struct {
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
		return apimartImageTaskResult{ID: id, URL: imageURL, Usage: task.Usage, CreditsCost: task.CreditsCost, Created: created}, false, nil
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
func parseAPIMartImageUsage(raw []byte, hasReferenceImages bool) (OpenAIUsage, error) {
	return parseAPIMartImageUsageForModel(raw, hasReferenceImages, "")
}

func parseAPIMartImageUsageForModel(raw []byte, hasReferenceImages bool, model string) (OpenAIUsage, error) {
	value := gjson.ParseBytes(raw)
	input := value.Get("input_tokens_details")
	output := value.Get("output_tokens_details")
	if !gjson.ValidBytes(raw) || !uniqueAPIMartJSONObject(value) || !uniqueAPIMartJSONObject(input) || !uniqueAPIMartJSONObject(output) {
		return OpenAIUsage{}, errors.New("invalid APIMart image Token usage")
	}

	inputTokens, inputOK := apimartUsageCount(value.Get("input_tokens"))
	textInput, textOK := apimartUsageCount(input.Get("text_tokens"))
	imageInput, imageOK := apimartUsageCount(input.Get("image_tokens"))
	// Reference images must be billed as image input. Text-to-image stays at zero.
	if !inputOK || !textOK || !imageOK || textInput+imageInput != inputTokens ||
		hasReferenceImages && imageInput <= 0 || !hasReferenceImages && imageInput != 0 {
		return OpenAIUsage{}, errors.New("invalid APIMart image input Token split")
	}
	outputTokens, outputOK := apimartUsageCount(value.Get("output_tokens"))
	imageOutput, imageOutputOK := apimartUsageCount(output.Get("image_tokens"))
	if !outputOK || !imageOutputOK || imageOutput == 0 || imageOutput > outputTokens {
		return OpenAIUsage{}, errors.New("invalid APIMart image output Token split")
	}
	text := output.Get("text_tokens")
	if model == apimartNanoBananaModel {
		if count, ok := apimartUsageCount(text); text.Exists() && (!ok || count != outputTokens-imageOutput) {
			return OpenAIUsage{}, errors.New("inconsistent APIMart image output Token split")
		}
		if reasoning := output.Get("reasoning_tokens"); reasoning.Exists() {
			if count, ok := apimartUsageCount(reasoning); !ok || count > outputTokens-imageOutput {
				return OpenAIUsage{}, errors.New("inconsistent APIMart reasoning Token count")
			}
		}
	} else {
		if imageOutput != outputTokens {
			return OpenAIUsage{}, errors.New("invalid APIMart image output Token split")
		}
		if count, ok := apimartUsageCount(text); text.Exists() && (!ok || count != 0) {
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
	return OpenAIUsage{
		InputTokens: inputTokens, OutputTokens: outputTokens, CacheReadInputTokens: cacheRead,
		ImageInputTokens: imageInput, ImageOutputTokens: imageOutput,
	}, nil
}

func apimartPublicImageUsage(usage OpenAIUsage) map[string]any {
	textTokens := usage.InputTokens - usage.ImageInputTokens
	if textTokens < 0 {
		textTokens = 0
	}
	input := map[string]int{"text_tokens": textTokens, "image_tokens": usage.ImageInputTokens}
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
