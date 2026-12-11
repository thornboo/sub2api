package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIMartNewImageModelsBuildUpstreamRequests(t *testing.T) {
	parsed := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, N: 1}
	seedream, err := buildAPIMartImageRequest([]byte(`{"prompt":"A mountain lake","size":"1.5K"}`), parsed, apimartSeedreamModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"seedream-5-5","prompt":"A mountain lake","n":1,"size":"1.5K"}`, string(seedream))

	nano, err := buildAPIMartImageRequest([]byte(`{"prompt":"A mountain lake","size":"21:9","image_urls":["https://example.com/reference.png"]}`), parsed, apimartNanoBananaModel)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gemini-nano-banana-3","prompt":"A mountain lake","n":1,"size":"21:9","resolution":"1K","image_urls":["https://example.com/reference.png"]}`, string(nano))

	for _, tc := range []struct {
		model string
		limit int
	}{
		{model: apimartSeedreamModel, limit: 10},
		{model: apimartNanoBananaModel, limit: 14},
	} {
		t.Run(tc.model, func(t *testing.T) {
			request := apimartImagePayload{Prompt: "A mountain lake", N: 1}
			for i := range tc.limit {
				request.ImageURLs = append(request.ImageURLs, fmt.Sprintf("https://example.com/%d.png", i))
			}
			body, err := json.Marshal(request)
			require.NoError(t, err)
			_, err = buildAPIMartImageRequest(body, parsed, tc.model)
			require.NoError(t, err)

			request.ImageURLs = append(request.ImageURLs, "https://example.com/extra.png")
			body, err = json.Marshal(request)
			require.NoError(t, err)
			_, err = buildAPIMartImageRequest(body, parsed, tc.model)
			requireAPIMartNewModelParameterError(t, err, "image_urls")
		})
	}
}

func TestAPIMartSeedreamNormalizeSizeAndBillingTier(t *testing.T) {
	for _, tc := range []struct {
		name           string
		size           string
		resolution     string
		withReference  bool
		wantSize       string
		wantResolution string
		wantTiers      []string
	}{
		{name: "default", wantSize: "2K", wantTiers: []string{"2K"}},
		{name: "default with reference", withReference: true, wantSize: "2K", wantTiers: []string{"2K"}},
		{name: "auto without a reference", size: "auto", wantSize: "2K", wantTiers: []string{"2K"}},
		{name: "adaptive reference size", size: "auto", withReference: true, wantSize: "auto", wantTiers: []string{"1K", "2K"}},
		{name: "resolution only", resolution: "1k", wantSize: "1K", wantTiers: []string{"1K"}},
		{name: "named lower tier", size: "1.5K", wantSize: "1.5K", wantTiers: []string{"1K"}},
		{name: "ratio defaults to 2K", size: "21:9", wantSize: "21:9", wantResolution: "2K", wantTiers: []string{"2K"}},
		{name: "ratio with lower tier", size: "16:9", resolution: "1.5k", wantSize: "16:9", wantResolution: "1.5K", wantTiers: []string{"1K"}},
		{name: "exact smallest permitted", size: "1280x720", wantSize: "1280x720", wantTiers: []string{"1K", "2K"}},
		{name: "exact smaller size", size: "2048x2048", wantSize: "2048x2048", wantTiers: []string{"1K", "2K"}},
		{name: "exact below 4K tariff threshold", size: "2560x1806", wantSize: "2560x1806", wantTiers: []string{"1K", "2K"}},
		{name: "exact above 4K tariff threshold", size: "2560x1807", wantSize: "2560x1807", wantTiers: []string{"4K"}},
		{name: "exact 4K", size: " 3840X2160 ", wantSize: "3840x2160", wantTiers: []string{"4K"}},
		{name: "exact square 4K", size: "2880x2880", wantSize: "2880x2880", wantTiers: []string{"4K"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := apimartImagePayload{Model: apimartSeedreamModel, Size: tc.size, Resolution: tc.resolution}
			if tc.withReference {
				payload.ImageURLs = []string{"https://example.com/reference.png"}
			}
			require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
			require.Equal(t, tc.wantSize, payload.Size)
			require.Equal(t, tc.wantResolution, payload.Resolution)
			tiers, err := apimartSeedreamBillingTiers(payload)
			require.NoError(t, err)
			require.Equal(t, tc.wantTiers, tiers)
		})
	}
}

func TestAPIMartSeedreamRejectsInvalidSizeOptions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		size          string
		resolution    string
		withReference bool
		param         string
	}{
		{name: "resolution with adaptive reference size", size: "auto", resolution: "1K", withReference: true, param: "resolution"},
		{name: "pixel count below minimum", size: "1280x719", param: "size"},
		{name: "pixel count above 4K", size: "3840x2161", param: "size"},
		{name: "aspect ratio outside supported range", size: "1:17", resolution: "1K", param: "size"},
		{name: "resolution with exact dimensions", size: "3840x2160", resolution: "2K", param: "size"},
		{name: "conflicting named tiers", size: "1K", resolution: "2K", param: "resolution"},
		{name: "named 4K", resolution: "4K", param: "resolution"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := apimartImagePayload{Model: apimartSeedreamModel, Size: tc.size, Resolution: tc.resolution}
			if tc.withReference {
				payload.ImageURLs = []string{"https://example.com/reference.png"}
			}
			requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), tc.param)
		})
	}
}

func TestAPIMartNanoBanana3NormalizesSupportedSizes(t *testing.T) {
	payload := apimartImagePayload{Model: apimartNanoBananaModel, Size: " AUTO "}
	require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
	require.Equal(t, "auto", payload.Size)
	require.Equal(t, "1K", payload.Resolution)

	payload = apimartImagePayload{Model: apimartNanoBananaModel, Size: "1:8", Resolution: "8k"}
	require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
	require.Equal(t, "1:8", payload.Size)
	require.Equal(t, "8K", payload.Resolution)

	payload.N = 2
	requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), "n")
}

func TestAPIMartNewImageModelsStillFormats(t *testing.T) {
	t.Run("Seedream transparent defaults to PNG", func(t *testing.T) {
		payload := apimartImagePayload{
			Model: apimartSeedreamModel, Size: "1K",
			apimartStillOptions: apimartStillOptions{
				Background:            " Transparent ",
				OptimizePromptOptions: &apimartOptimizePromptOptions{Mode: " STANDARD "},
			},
		}
		require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
		require.Equal(t, "png", payload.OutputFormat)
		require.Equal(t, "transparent", payload.Background)
		require.Equal(t, "standard", payload.OptimizePromptOptions.Mode)
	})
	t.Run("Nano Banana format alias and still settings", func(t *testing.T) {
		payload := apimartImagePayload{
			Model: apimartNanoBananaModel, N: 4,
			apimartStillOptions: apimartStillOptions{
				OutputFormat: "jpg", MIMEType: " Image/JPEG ", Background: "OPAQUE",
				ThinkingLevel: " HIGH ", MediaResolution: "Ultra_High",
			},
		}
		require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
		require.Equal(t, "jpeg", payload.OutputFormat)
		require.Empty(t, payload.MIMEType)
		require.Equal(t, "opaque", payload.Background)
		require.Equal(t, "high", payload.ThinkingLevel)
		require.Equal(t, "ultra_high", payload.MediaResolution)
		require.Equal(t, 4, payload.N)
	})
	t.Run("Nano Banana MIME can select transparent PNG", func(t *testing.T) {
		payload := apimartImagePayload{
			Model:               apimartNanoBananaModel,
			apimartStillOptions: apimartStillOptions{MIMEType: "image/png", Background: "transparent"},
		}
		require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
		require.Equal(t, "png", payload.OutputFormat)
		require.Empty(t, payload.MIMEType)
	})
}

func TestAPIMartNanoBanana3MaskEditUsesInputDimensions(t *testing.T) {
	pngURL := func(width, height int) string {
		t.Helper()
		var buffer bytes.Buffer
		require.NoError(t, png.Encode(&buffer, image.NewGray(image.Rect(0, 0, width, height))))
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes())
	}
	reference, differentMask := pngURL(512, 512), pngURL(520, 512)
	payload := apimartImagePayload{
		Model: apimartNanoBananaModel, N: 1, ImageURLs: []string{reference}, MaskURL: reference,
	}
	require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
	require.Empty(t, payload.Size)
	require.Empty(t, payload.Resolution)
	require.Empty(t, payload.Background)

	payload.MaskURL = differentMask
	requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), "mask")
	payload.MaskURL = "data:image/png;base64,cG5n"
	requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), "mask")
	payload.MaskURL = reference
	payload.ImageURLs = []string{pngURL(100, 100)}
	requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), "image_urls")
	payload.ImageURLs = []string{reference}
	payload.Resolution = "1K"
	requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&payload), "resolution")
}

func TestAPIMartNewImageModelsRejectUnsupportedParameters(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload apimartImagePayload
		param   string
	}{
		{name: "Nano Banana exact size", payload: apimartImagePayload{Model: apimartNanoBananaModel, Size: "2048x2048"}, param: "size"},
		{name: "Nano Banana disallowed ratio", payload: apimartImagePayload{Model: apimartNanoBananaModel, Size: "1:2"}, param: "size"},
		{name: "Nano Banana disallowed resolution", payload: apimartImagePayload{Model: apimartNanoBananaModel, Resolution: "1.5K"}, param: "resolution"},
		{name: "Nano Banana unsupported quality", payload: apimartImagePayload{Model: apimartNanoBananaModel, Quality: "high"}, param: "quality"},
		{name: "Nano Banana more than four images", payload: apimartImagePayload{Model: apimartNanoBananaModel, N: 5}, param: "n"},
		{name: "Nano Banana conflicting output alias", payload: apimartImagePayload{Model: apimartNanoBananaModel, apimartStillOptions: apimartStillOptions{MIMEType: "image/png", OutputFormat: "jpeg"}}, param: "mime_type"},
		{name: "Nano Banana invalid thinking level", payload: apimartImagePayload{Model: apimartNanoBananaModel, apimartStillOptions: apimartStillOptions{ThinkingLevel: "extra_high"}}, param: "thinking_level"},
		{name: "Nano Banana invalid media resolution", payload: apimartImagePayload{Model: apimartNanoBananaModel, apimartStillOptions: apimartStillOptions{MediaResolution: "auto"}}, param: "media_resolution"},
		{name: "Seedream mask", payload: apimartImagePayload{Model: apimartSeedreamModel, MaskURL: "https://example.com/mask.png"}, param: "mask"},
		{name: "Seedream multiple stills", payload: apimartImagePayload{Model: apimartSeedreamModel, N: 2}, param: "n"},
		{name: "Seedream transparent JPEG", payload: apimartImagePayload{Model: apimartSeedreamModel, apimartStillOptions: apimartStillOptions{OutputFormat: "jpeg", Background: "transparent"}}, param: "output_format"},
		{name: "Seedream optimization cannot be disabled", payload: apimartImagePayload{Model: apimartSeedreamModel, apimartStillOptions: apimartStillOptions{OptimizePromptOptions: &apimartOptimizePromptOptions{Mode: "disabled"}}}, param: "optimize_prompt_options"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAPIMartNewModelParameterError(t, normalizeAPIMartNewImagePayload(&tc.payload), tc.param)
		})
	}
}

func requireAPIMartNewModelParameterError(t *testing.T, err error, param string) {
	t.Helper()
	var apiError *OpenAIImagesUpstreamError
	require.ErrorAs(t, err, &apiError)
	require.Equal(t, "apimart_invalid_request", apiError.Code)
	require.Equal(t, param, apiError.Param)
}
