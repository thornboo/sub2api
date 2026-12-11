//go:build unit

package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"sort"
	"testing"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	_ "golang.org/x/image/webp"
)

type apimartStillWireMode uint8

const (
	apimartStillJSONGeneration apimartStillWireMode = iota
	apimartStillJSONEdit
	apimartStillMultipartEdit
)

const (
	apimartStillReferenceURL = "https://cdn.example.com/reference.png"
	apimartStillMaskURL      = "https://cdn.example.com/mask.png"
	apimartStillMarkupURL    = "https://cdn.example.com/markup.png"
	apimartStillTestTaskID   = "task-contract-still"
	// A lossless 2×2 WebP with both transparent and opaque pixels. The test
	// decodes it with the same image.Decode API used for the generated fixtures.
	apimartStillTransparentWebP = "UklGRjwAAABXRUJQVlA4TC8AAAAvAUAAEB8gEEjS2B9zETVtGzDhj7DrKhKxYDKX/Al7BCSE57JcAK1Jf/EDhIj+RwA="
)

type apimartStillContractCase struct {
	name           string
	model          string
	wireMode       apimartStillWireMode
	nativeImages   bool
	client         map[string]any
	provider       map[string]any
	absent         []string
	format         string
	transparent    bool
	requestCount   int
	returnedCount  int
	imageInput     int
	imageOutput    int
	maskPNGSize    int
	uploadMarkup   bool
	seedCredits    string
	seedTier       string
	seedPrice      float64
	fixtureSize    int
	wantSize       string
	wantInputSize  string
	wantOutputSize string
	wantSizeSource string
	receiptWidth   int
	receiptHeight  int
	wantStatus     int
	wantParam      string
	wantError      string
}

func TestAPIMartStillImageHTTPContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []apimartStillContractCase{
		{
			name: "sunburst JSON generation sends JPEG compression and moderation", model: openAIImagesAPIMartTestSunburst, format: "jpeg", wantSize: "2K",
			wantSizeSource: service.ImageSizeSourceInput,
			client: map[string]any{"output_format": "jpeg", "output_compression": 82, "size": "16:9", "resolution": "2k",
				"quality": "high", "moderation": "auto", "complexity": "medium"},
			provider: map[string]any{"output_format": "jpeg", "output_compression": 82, "size": "16:9", "resolution": "2k",
				"quality": "high", "moderation": "auto", "complexity": "medium"},
		},
		{
			name: "sunburst JSON edit sends transparent WebP and mask", model: openAIImagesAPIMartTestSunburst,
			wireMode: apimartStillJSONEdit, format: "webp", transparent: true, wantSize: "1K", wantSizeSource: service.ImageSizeSourceDefault,
			client:   map[string]any{"output_format": "webp", "background": "transparent", "mask": map[string]any{"image_url": apimartStillMaskURL}},
			provider: map[string]any{"output_format": "webp", "background": "transparent", "mask_url": apimartStillMaskURL},
		},
		{
			name: "sunburst multipart edit forwards compression and markup URL", model: openAIImagesAPIMartTestSunburst,
			wireMode: apimartStillMultipartEdit, format: "jpeg", wantSize: "2K", wantInputSize: "1600x1200", wantSizeSource: service.ImageSizeSourceInput,
			client:   map[string]any{"output_format": "jpg", "output_compression": 75, "markup": apimartStillMarkupURL, "size": "1600x1200", "resolution": "1k"},
			provider: map[string]any{"output_format": "jpeg", "output_compression": 75, "markup_url": apimartStillMarkupURL, "size": "1600x1200"},
			absent:   []string{"resolution"},
		},
		{
			name: "sunburst multipart edit keeps the uploaded PNG markup separate from its reference", model: openAIImagesAPIMartTestSunburst,
			wireMode: apimartStillMultipartEdit, format: "png", uploadMarkup: true, wantSize: "1K",
			client: map[string]any{"output_format": "png"}, provider: map[string]any{"output_format": "png"},
		},
		{
			name: "sunburst records a smaller size confirmed by the task receipt", model: openAIImagesAPIMartTestSunburst,
			format: "png", fixtureSize: 1024, receiptWidth: 1024, receiptHeight: 1024,
			wantSize: "1K", wantOutputSize: "1024x1024", wantSizeSource: service.ImageSizeSourceOutput,
			client: map[string]any{"resolution": "2k"}, provider: map[string]any{"resolution": "2k"},
		},
		{
			name: "mai JSON generation sends paired dimensions and returns fixed PNG", model: openAIImagesAPIMartTestMAI, format: "png", wantSize: "2K", wantInputSize: "1600x1233", wantSizeSource: service.ImageSizeSourceInput,
			client:   map[string]any{"output_format": "png", "width": 1600, "height": 1233, "size": "1:1", "resolution": "1K", "nsfw_check": true},
			provider: map[string]any{"width": 1600, "height": 1233, "nsfw_check": true},
			absent:   []string{"output_format", "size", "resolution"},
		},
		{
			name: "mai JSON edit leaves sizing to the reference", model: openAIImagesAPIMartTestMAI,
			wireMode: apimartStillJSONEdit, format: "png", wantSize: "1K", fixtureSize: 1024, imageOutput: 1024, wantSizeSource: service.ImageSizeSourceOutput,
			client:   map[string]any{"resolution": "2K", "size": "16:9", "nsfw_check": true},
			provider: map[string]any{"nsfw_check": true},
			absent:   []string{"size", "resolution"},
		},
		{
			name: "mai multipart edit accepts an explicit PNG and forwards NSFW check", model: openAIImagesAPIMartTestMAI,
			wireMode: apimartStillMultipartEdit, format: "png", wantSize: "1K", fixtureSize: 1024, imageOutput: 1024, wantSizeSource: service.ImageSizeSourceOutput,
			client:   map[string]any{"output_format": "png", "nsfw_check": false},
			provider: map[string]any{"nsfw_check": false},
			absent:   []string{"output_format"},
		},
		{
			name: "mai edit derives the 2K tier from output tokens when dimensions are absent", model: openAIImagesAPIMartTestMAI,
			wireMode: apimartStillJSONEdit, format: "png", fixtureSize: 2048, imageOutput: 4096,
			wantSize: "2K", wantSizeSource: service.ImageSizeSourceOutput,
			client: map[string]any{"resolution": "1K"}, absent: []string{"resolution"},
		},
		{
			name: "seedream JSON generation sends JPEG watermark and standard optimizer", model: openAIImagesAPIMartTestSeedream,
			format: "jpeg", seedCredits: "0.16", seedTier: "1K", seedPrice: .020,
			client:   map[string]any{"size": "1.5K", "output_format": "jpeg", "watermark": true, "nsfw_check": false, "optimize_prompt_options": map[string]string{"mode": "standard"}},
			provider: map[string]any{"size": "1.5K", "output_format": "jpeg", "watermark": true, "nsfw_check": false, "optimize_prompt_options": map[string]string{"mode": "standard"}},
		},
		{
			name: "seedream native JSON edit quotes auto size and settles the receipt tier", model: openAIImagesAPIMartTestSeedream,
			wireMode: apimartStillJSONEdit, nativeImages: true, format: "png", transparent: true, seedCredits: "0.344", seedTier: "2K", seedPrice: .035,
			client:   map[string]any{"size": "auto", "background": "transparent", "output_format": "png"},
			provider: map[string]any{"size": "auto", "background": "transparent", "output_format": "png"},
			absent:   []string{"resolution"},
		},
		{
			name: "seedream multipart edit forwards lower exact dimensions and typed JPEG fields", model: openAIImagesAPIMartTestSeedream,
			wireMode: apimartStillMultipartEdit, format: "jpeg", seedCredits: "0.224", seedTier: "1K", seedPrice: .020,
			client:   map[string]any{"size": "2048x1152", "output_format": "jpeg", "watermark": false, "optimize_prompt_options": map[string]string{"mode": "standard"}},
			provider: map[string]any{"size": "2048x1152", "output_format": "jpeg", "watermark": false, "optimize_prompt_options": map[string]string{"mode": "standard"}},
			absent:   []string{"resolution"},
		},
		{
			name: "seedream records actual dimensions independently of the charged tier", model: openAIImagesAPIMartTestSeedream,
			format: "png", fixtureSize: 2048, receiptWidth: 2048, receiptHeight: 2048,
			seedCredits: "0.16", seedTier: "1K", seedPrice: .020,
			wantOutputSize: "2048x2048", wantSizeSource: service.ImageSizeSourceOutput,
			client: map[string]any{"size": "2048x2048"}, provider: map[string]any{"size": "2048x2048"},
		},
		{
			name: "nano JSON generation normalizes PNG MIME and preserves thinking level", model: openAIImagesAPIMartTestNano,
			format: "png", transparent: true, wantSize: "2K",
			client:   map[string]any{"mime_type": "image/png", "background": "transparent", "thinking_level": "high", "resolution": "2K"},
			provider: map[string]any{"output_format": "png", "background": "transparent", "thinking_level": "high", "resolution": "2K"},
			absent:   []string{"mime_type"},
		},
		{
			name: "nano remote masked edit preserves the unknown-size fallback", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillJSONEdit, format: "png", wantSize: "2K", wantSizeSource: service.ImageSizeSourceDefault,
			client:   map[string]any{"prompt": "", "output_format": "png", "mask": map[string]any{"image_url": apimartStillMaskURL}},
			provider: map[string]any{"output_format": "png", "mask_url": apimartStillMaskURL},
			absent:   []string{"size", "resolution", "background"},
		},
		{
			name: "nano ordinary JSON edit explicitly requests PNG", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillJSONEdit, format: "png", wantSize: "1K",
			client:   map[string]any{"output_format": "png", "size": "1:1", "resolution": "1K"},
			provider: map[string]any{"output_format": "png", "size": "1:1", "resolution": "1K"},
		},
		{
			name: "nano multipart edit keeps JPEG, reference precision and thinking options", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillMultipartEdit, format: "jpeg", imageInput: 70, wantSize: "1K",
			client:   map[string]any{"output_format": "jpeg", "background": "opaque", "media_resolution": "low", "thinking_level": "minimal", "nsfw_check": true},
			provider: map[string]any{"output_format": "jpeg", "background": "opaque", "media_resolution": "low", "thinking_level": "minimal", "nsfw_check": true},
		},
		{
			name: "nano accepts a matching multipart PNG mask", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillMultipartEdit, format: "png", maskPNGSize: 512, wantSize: "1K", fixtureSize: 512, wantSizeSource: service.ImageSizeSourceInput,
			client:   map[string]any{"prompt": "", "output_format": "png"},
			provider: map[string]any{"output_format": "png"},
			absent:   []string{"size", "resolution", "background"},
		},
		{
			name: "sunburst settles both images from one static task", model: openAIImagesAPIMartTestSunburst, wantSize: "1K",
			format: "png", requestCount: 2,
			client: map[string]any{"output_format": "png"}, provider: map[string]any{"output_format": "png"},
		},
		{
			name: "nano settles both images and text tokens from one static task", model: openAIImagesAPIMartTestNano, wantSize: "4K",
			format: "png", requestCount: 2,
			client: map[string]any{"output_format": "png", "resolution": "4K"}, provider: map[string]any{"output_format": "png", "resolution": "4K"},
		},
		{
			name: "nano preserves the requested 8K resolution with its canonical size bucket", model: openAIImagesAPIMartTestNano,
			format: "png", wantSize: "4K", wantInputSize: "8K", wantSizeSource: service.ImageSizeSourceInput,
			client: map[string]any{"output_format": "png", "resolution": "8K"}, provider: map[string]any{"output_format": "png", "resolution": "8K"},
		},
		{
			name: "mai rejects JPEG before a provider call", model: openAIImagesAPIMartTestMAI,
			client: map[string]any{"output_format": "jpeg"}, wantStatus: http.StatusBadRequest, wantParam: "output_format",
		},
		{
			name: "multipart GIF request is rejected rather than silently dropped", model: openAIImagesAPIMartTestSunburst,
			wireMode: apimartStillMultipartEdit,
			client:   map[string]any{"output_format": "gif"}, wantStatus: http.StatusBadRequest, wantParam: "output_format",
		},
		{
			name: "nano conflicting MIME and format reject before a provider call", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillJSONEdit,
			client:   map[string]any{"mime_type": "image/png", "output_format": "jpeg"}, wantStatus: http.StatusBadRequest,
		},
		{
			name: "nano 8K does not allow two images", model: openAIImagesAPIMartTestNano,
			client: map[string]any{"resolution": "8K"}, requestCount: 2, wantStatus: http.StatusBadRequest, wantParam: "n",
		},
		{
			name: "nano rejects mismatched multipart mask dimensions before submission", model: openAIImagesAPIMartTestNano,
			wireMode: apimartStillMultipartEdit, maskPNGSize: 520, wantStatus: http.StatusBadRequest, wantParam: "mask",
		},
		{
			name: "seedream mismatched final receipt neither bills nor exposes the image", model: openAIImagesAPIMartTestSeedream,
			format: "png", seedCredits: "0.632",
			client:   map[string]any{"size": "1K", "output_format": "png"},
			provider: map[string]any{"size": "1K", "output_format": "png"}, wantStatus: http.StatusBadGateway, wantError: "apimart_usage_unavailable",
		},
		{
			name: "sunburst does not settle more images than requested", model: openAIImagesAPIMartTestSunburst,
			format: "png", returnedCount: 2,
			client: map[string]any{"output_format": "png"}, provider: map[string]any{"output_format": "png"},
			wantStatus: http.StatusBadGateway, wantError: "apimart_task_result_invalid",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runAPIMartStillContractCase(t, tc)
		})
	}
}

func TestAPIMartStillImageOneKUsageAcrossWireFormats(t *testing.T) {
	gin.SetMode(gin.TestMode)
	models := []string{openAIImagesAPIMartTestSunburst, openAIImagesAPIMartTestMAI, openAIImagesAPIMartTestSeedream, openAIImagesAPIMartTestNano}
	modes := []struct {
		name string
		wire apimartStillWireMode
	}{
		{"generation", apimartStillJSONGeneration},
		{"JSON edit", apimartStillJSONEdit},
		{"multipart edit", apimartStillMultipartEdit},
	}
	for _, model := range models {
		for _, mode := range modes {
			t.Run(model+"/"+mode.name, func(t *testing.T) {
				tc := apimartStillContractCase{
					model: model, wireMode: mode.wire, format: "png", fixtureSize: 1024, wantSize: "1K",
					wantSizeSource: service.ImageSizeSourceInput,
					client:         map[string]any{"size": "1:1", "resolution": "1K"},
					provider:       map[string]any{"size": "1:1", "resolution": "1K"},
				}
				switch model {
				case openAIImagesAPIMartTestSunburst:
					tc.provider["resolution"] = "1k"
				case openAIImagesAPIMartTestMAI:
					tc.imageOutput = 1024
					if mode.wire != apimartStillJSONGeneration {
						tc.provider = nil
						tc.absent = []string{"size", "resolution"}
						tc.wantSizeSource = service.ImageSizeSourceOutput
					}
				case openAIImagesAPIMartTestSeedream:
					tc.client = map[string]any{"size": "1K"}
					tc.provider = map[string]any{"size": "1K"}
					tc.seedCredits, tc.seedTier, tc.seedPrice = "0.16", "1K", .020
					tc.wantSizeSource = service.ImageSizeSourceOutput
					if mode.wire != apimartStillJSONGeneration {
						tc.seedCredits = "0.224"
					}
				case openAIImagesAPIMartTestNano:
					tc.client["output_format"] = "png"
					tc.provider["output_format"] = "png"
				}
				runAPIMartStillContractCase(t, tc)
			})
		}
	}
}

func runAPIMartStillContractCase(t *testing.T, tc apimartStillContractCase) {
	t.Helper()
	if tc.requestCount == 0 {
		tc.requestCount = 1
	}
	if tc.returnedCount == 0 {
		tc.returnedCount = tc.requestCount
	}
	if tc.wantStatus == 0 {
		tc.wantStatus = http.StatusOK
	}
	if tc.fixtureSize == 0 {
		tc.fixtureSize = 2
	}
	const textInput = 24
	imageInput := tc.imageInput
	if imageInput == 0 && tc.wireMode != apimartStillJSONGeneration {
		imageInput = 300
	}
	imageOutput := tc.imageOutput
	if imageOutput == 0 {
		imageOutput = tc.returnedCount * 700
	}
	textOutput := 0
	mode := service.BillingModeToken
	if tc.model == openAIImagesAPIMartTestNano {
		textOutput = 39
	}
	if tc.model == openAIImagesAPIMartTestSeedream {
		mode = service.BillingModeImage
	}
	ref := apimartStillFixtureImage(t, "png", false, 512)
	var mask, markup []byte
	if tc.maskPNGSize > 0 {
		mask = apimartStillFixtureImage(t, "png", true, tc.maskPNGSize)
	}
	if tc.uploadMarkup {
		markup = apimartStillFixtureImage(t, "png", true, 512)
	}
	req := apimartStillRequest(t, tc, ref, mask, markup)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = req

	upstream := &apimartStillContractUpstream{
		test: t, fixture: tc, context: c, imageInput: imageInput, imageOutput: imageOutput,
		textInput: textInput, textOutput: textOutput, reference: ref, mask: mask, markup: markup,
	}
	billing := &openAIImagesAPIMartBillingRepo{
		beforeCommit: func() {
			require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
			require.False(t, c.Writer.Written(), "an image URL must not be returned before settlement")
		},
	}
	h, key := newOpenAIImagesAPIMartTestHandler(t, upstream, billing, mode, tc.model, true)
	c.Set(string(middleware2.ContextKeyAPIKey), key)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: key.User.ID})

	h.Images(c)

	require.Equal(t, tc.wantStatus, recorder.Code, recorder.Body.String())
	result := gjson.ParseBytes(recorder.Body.Bytes())
	if tc.wantStatus == http.StatusBadRequest {
		require.Empty(t, upstream.methods, "an invalid image option must fail before the paid submission")
		require.Empty(t, billing.commands)
		require.False(t, result.Get("data").Exists())
		if tc.wantParam != "" {
			require.Equal(t, tc.wantParam, result.Get("error.param").String())
		}
		return
	}
	require.Equal(t, []string{http.MethodPost, http.MethodGet}, upstream.methods)
	if tc.wantStatus != http.StatusOK {
		require.Empty(t, billing.commands)
		require.False(t, result.Get("data").Exists())
		require.Equal(t, tc.wantError, result.Get("error.code").String())
		return
	}

	require.Len(t, billing.commands, 1)
	command := billing.commands[0]
	require.True(t, command.RequireAtomicUsageLog)
	require.Equal(t, key.ID, command.APIKeyID)
	require.Equal(t, key.UserID, command.UserID)
	require.EqualValues(t, openAIImagesAPIMartTestAccountID, command.AccountID)
	require.Equal(t, tc.model, command.Model)
	require.Equal(t, tc.returnedCount, command.ImageCount)
	require.NotNil(t, command.UsageLog)
	require.NotNil(t, command.UsageLog.BillingMode)
	require.Equal(t, string(mode), *command.UsageLog.BillingMode)
	require.InDelta(t, 6.72, command.UsageLog.RateMultiplier, 1e-12)
	wantTier := tc.wantSize
	if mode == service.BillingModeImage {
		wantTier = tc.seedTier
	}
	if wantTier == "" {
		require.Nil(t, command.UsageLog.ImageSize)
	} else {
		require.NotNil(t, command.UsageLog.ImageSize)
		require.Equal(t, wantTier, *command.UsageLog.ImageSize)
	}
	if tc.wantInputSize != "" {
		require.NotNil(t, command.UsageLog.ImageInputSize)
		require.Equal(t, tc.wantInputSize, *command.UsageLog.ImageInputSize)
	}
	if tc.wantOutputSize == "" {
		require.Nil(t, command.UsageLog.ImageOutputSize)
	} else {
		require.NotNil(t, command.UsageLog.ImageOutputSize)
		require.Equal(t, tc.wantOutputSize, *command.UsageLog.ImageOutputSize)
	}
	if tc.wantSizeSource != "" {
		require.NotNil(t, command.UsageLog.ImageSizeSource)
		require.Equal(t, tc.wantSizeSource, *command.UsageLog.ImageSizeSource)
	}
	var expectedDebit float64
	if mode == service.BillingModeImage {
		require.False(t, result.Get("usage").Exists())
		expected := tc.seedPrice
		if tc.wireMode != apimartStillJSONGeneration {
			expected += .008
		}
		expectedDebit = expected * 6.72
	} else {
		textInputPrice, imageInputPrice, textOutputPrice, imageOutputPrice := 5e-6, 8e-6, 0.0, 30e-6
		switch tc.model {
		case openAIImagesAPIMartTestMAI:
			imageOutputPrice = 34e-6
		case openAIImagesAPIMartTestNano:
			textInputPrice, imageInputPrice, textOutputPrice = 1.5e-6, 1.5e-6, 7.5e-6
		}
		expectedDebit = (float64(textInput)*textInputPrice + float64(imageInput)*imageInputPrice +
			float64(textOutput)*textOutputPrice + float64(imageOutput)*imageOutputPrice) * 6.72
		require.EqualValues(t, textInput+imageInput, result.Get("usage.input_tokens").Int())
		require.EqualValues(t, imageOutput, result.Get("usage.output_tokens_details.image_tokens").Int())
		require.EqualValues(t, textOutput, result.Get("usage.output_tokens_details.text_tokens").Int())
	}
	require.InDelta(t, expectedDebit, command.BalanceCost, 1e-10)
	require.InDelta(t, expectedDebit, command.UsageLog.ActualCost, 1e-10)
	files := result.Get("data").Array()
	require.Len(t, files, tc.returnedCount)
	cdn := upstream.cdn()
	for i, out := range files {
		require.Equal(t, apimartStillFixtureURL(i), out.Get("url").String())
		apimartStillVerifyReturnedFile(t, cdn, out.Get("url").String(), tc.format, tc.transparent, tc.fixtureSize)
	}
}

func apimartStillRequest(t *testing.T, tc apimartStillContractCase, ref, mask, markup []byte) *http.Request {
	t.Helper()
	input := map[string]any{"model": tc.model, "prompt": "a landscape", "n": tc.requestCount, "response_format": "url"}
	for key, val := range tc.client {
		input[key] = val
	}
	endpoint := "/v1/images/generations"
	if tc.wireMode != apimartStillJSONGeneration {
		endpoint = "/v1/images/edits"
	}
	if tc.wireMode != apimartStillMultipartEdit {
		if tc.wireMode == apimartStillJSONEdit {
			if tc.nativeImages {
				input["image_urls"] = []string{apimartStillReferenceURL}
			} else {
				input["images"] = []map[string]string{{"image_url": apimartStillReferenceURL}}
			}
		}
		raw, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		return req
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value, isString := input[key].(string)
		if !isString {
			raw, err := json.Marshal(input[key])
			require.NoError(t, err)
			value = string(raw)
		}
		require.NoError(t, form.WriteField(key, value))
	}
	apimartStillWritePNGPart(t, form, "image", ref)
	if len(mask) > 0 {
		apimartStillWritePNGPart(t, form, "mask", mask)
	}
	if len(markup) > 0 {
		apimartStillWritePNGPart(t, form, "markup", markup)
	}
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, endpoint, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func apimartStillWritePNGPart(t *testing.T, form *multipart.Writer, name string, data []byte) {
	t.Helper()
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name=%q; filename=%q`, name, name+".png")},
		"Content-Type":        {"image/png"},
	})
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
}

type apimartStillContractUpstream struct {
	service.HTTPUpstream
	test        *testing.T
	fixture     apimartStillContractCase
	context     *gin.Context
	methods     []string
	imageInput  int
	imageOutput int
	textInput   int
	textOutput  int
	reference   []byte
	mask        []byte
	markup      []byte
	fileFormat  string
	imageData   []byte
}

func (u *apimartStillContractUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	t := u.test
	t.Helper()
	u.methods = append(u.methods, req.Method)
	require.False(t, u.context.Writer.Written())
	require.EqualValues(t, openAIImagesAPIMartTestAccountID, accountID)
	require.Equal(t, "https", req.URL.Scheme)
	require.Equal(t, "api.apimart.ai", req.URL.Host)
	require.Equal(t, "Bearer apimart-test-key", req.Header.Get("Authorization"))
	var data any
	switch req.Method {
	case http.MethodPost:
		require.Equal(t, "/v1/images/generations", req.URL.Path)
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		payload := gjson.ParseBytes(raw)
		require.Equal(t, u.fixture.model, payload.Get("model").String())
		require.EqualValues(t, u.fixture.requestCount, payload.Get("n").Int())
		prompt := "a landscape"
		if value, exists := u.fixture.client["prompt"]; exists {
			prompt = value.(string)
		}
		require.Equal(t, prompt, payload.Get("prompt").String())
		for field, value := range u.fixture.provider {
			want, err := json.Marshal(value)
			require.NoError(t, err)
			require.JSONEq(t, string(want), payload.Get(field).Raw, "provider field %s", field)
		}
		for _, field := range append([]string{"images", "mask", "markup", "response_format"}, u.fixture.absent...) {
			require.False(t, payload.Get(field).Exists(), "gateway-only or ignored field leaked: %s", field)
		}
		switch u.fixture.wireMode {
		case apimartStillJSONGeneration:
			require.False(t, payload.Get("image_urls").Exists())
		case apimartStillJSONEdit:
			require.Equal(t, apimartStillReferenceURL, payload.Get("image_urls.0").String())
		case apimartStillMultipartEdit:
			require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(u.reference), payload.Get("image_urls.0").String())
			if len(u.mask) > 0 {
				require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(u.mask), payload.Get("mask_url").String())
			}
			if len(u.markup) > 0 {
				require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(u.markup), payload.Get("markup_url").String())
			}
		}
		// The fake provider chooses what it serves from the actual submitted
		// options, allowing the public response to carry a real format fixture.
		u.fileFormat = payload.Get("output_format").String()
		transparent := payload.Get("background").String() == "transparent"
		if u.fileFormat == "" {
			u.fileFormat = "png"
			if u.fixture.model == openAIImagesAPIMartTestNano && !transparent {
				u.fileFormat = "jpeg"
			}
		}
		u.imageData = apimartStillFixtureImage(t, u.fileFormat, transparent, u.fixture.fixtureSize)
		data = []map[string]string{{"task_id": apimartStillTestTaskID, "status": "submitted"}}
	case http.MethodGet:
		require.Equal(t, "/v1/tasks/"+apimartStillTestTaskID, req.URL.Path)
		images := make([]map[string]any, 0, u.fixture.returnedCount)
		for i := 0; i < u.fixture.returnedCount; i++ {
			item := map[string]any{"url": []string{apimartStillFixtureURL(i)}}
			if u.fixture.receiptWidth != 0 || u.fixture.receiptHeight != 0 {
				item["width"] = u.fixture.receiptWidth
				item["height"] = u.fixture.receiptHeight
			}
			images = append(images, item)
		}
		task := map[string]any{
			"id": apimartStillTestTaskID, "status": "completed", "created": 1760000000,
			"result": map[string]any{"images": images},
		}
		if u.fixture.seedCredits != "" {
			task["credits_cost"] = json.Number(u.fixture.seedCredits)
		} else {
			out := map[string]int{"image_tokens": u.imageOutput, "text_tokens": u.textOutput}
			if u.fixture.model == openAIImagesAPIMartTestNano {
				out["reasoning_tokens"] = 9
			}
			task["usage"] = map[string]any{
				"input_tokens":  u.textInput + u.imageInput,
				"output_tokens": u.textOutput + u.imageOutput,
				"total_tokens":  u.textInput + u.imageInput + u.textOutput + u.imageOutput,
				"input_tokens_details": map[string]int{
					"text_tokens": u.textInput, "image_tokens": u.imageInput,
				},
				"output_tokens_details": out,
			}
		}
		data = task
	default:
		t.Fatalf("unexpected provider call: %s %s", req.Method, req.URL.Path)
	}
	response, err := json.Marshal(map[string]any{"code": 200, "data": data})
	require.NoError(t, err)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(response)),
	}, nil
}

func apimartStillFixtureURL(index int) string {
	// A URL without a file extension ensures the test verifies file encoding
	// from actual bytes, the same way a client must examine a signed CDN URL.
	return fmt.Sprintf("https://cdn.example.com/stills/%d?signature=offline", index)
}

func (u *apimartStillContractUpstream) cdn() *http.Client {
	return &http.Client{Transport: openAIImagesAPIMartRoundTripper(func(req *http.Request) (*http.Response, error) {
		require.Equal(u.test, http.MethodGet, req.Method)
		require.Empty(u.test, req.Header.Get("Authorization"))
		matches := false
		for i := 0; i < u.fixture.returnedCount; i++ {
			matches = matches || req.URL.String() == apimartStillFixtureURL(i)
		}
		require.True(u.test, matches, "gateway returned a URL that the simulated CDN did not issue")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"image/" + u.fileFormat}},
			Body:       io.NopCloser(bytes.NewReader(u.imageData)),
		}, nil
	})}
}

func apimartStillVerifyReturnedFile(t *testing.T, client *http.Client, url, format string, transparent bool, size int) {
	t.Helper()
	res, err := client.Get(url)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, "image/"+format, res.Header.Get("Content-Type"))
	img, encoding, err := image.Decode(res.Body)
	require.NoError(t, err)
	require.Equal(t, format, encoding)
	require.Equal(t, image.Rect(0, 0, size, size), img.Bounds())
	_, _, _, alpha := img.At(0, 0).RGBA()
	if transparent {
		require.Zero(t, alpha, "fixture for a transparent request must preserve alpha")
	} else {
		require.EqualValues(t, 65535, alpha)
	}
}

func apimartStillFixtureImage(t *testing.T, format string, transparent bool, size int) []byte {
	t.Helper()
	if format == "webp" {
		require.True(t, transparent)
		require.Equal(t, 2, size)
		raw, err := base64.StdEncoding.DecodeString(apimartStillTransparentWebP)
		require.NoError(t, err)
		return raw
	}
	picture := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			picture.SetNRGBA(x, y, color.NRGBA{R: 160, G: 40, B: 30, A: 255})
		}
	}
	if transparent {
		picture.SetNRGBA(0, 0, color.NRGBA{})
	}
	var raw bytes.Buffer
	switch format {
	case "jpeg":
		require.NoError(t, jpeg.Encode(&raw, picture, &jpeg.Options{Quality: 85}))
	case "png":
		require.NoError(t, png.Encode(&raw, picture))
	default:
		t.Fatalf("unexpected fixture format %q", format)
	}
	return raw.Bytes()
}
