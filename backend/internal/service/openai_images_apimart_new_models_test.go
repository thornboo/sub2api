package service

import (
	"encoding/json"
	"fmt"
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
		wantTier       string
	}{
		{name: "default", wantSize: "2K", wantTier: "2K"},
		{name: "default with reference", withReference: true, wantSize: "2K", wantTier: "2K"},
		{name: "auto without a reference", size: "auto", wantSize: "2K", wantTier: "2K"},
		{name: "resolution only", resolution: "1k", wantSize: "1K", wantTier: "1K"},
		{name: "named lower tier", size: "1.5K", wantSize: "1.5K", wantTier: "1K"},
		{name: "ratio defaults to 2K", size: "21:9", wantSize: "21:9", wantResolution: "2K", wantTier: "2K"},
		{name: "ratio with lower tier", size: "16:9", resolution: "1.5k", wantSize: "16:9", wantResolution: "1.5K", wantTier: "1K"},
		{name: "exact 4K", size: " 3840X2160 ", wantSize: "3840x2160", wantTier: "4K"},
		{name: "exact square 4K", size: "2880x2880", wantSize: "2880x2880", wantTier: "4K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := apimartImagePayload{Model: apimartSeedreamModel, Size: tc.size, Resolution: tc.resolution}
			if tc.withReference {
				payload.ImageURLs = []string{"https://example.com/reference.png"}
			}
			require.NoError(t, normalizeAPIMartNewImagePayload(&payload))
			require.Equal(t, tc.wantSize, payload.Size)
			require.Equal(t, tc.wantResolution, payload.Resolution)
			tier, err := apimartSeedreamBillingTier(payload)
			require.NoError(t, err)
			require.Equal(t, tc.wantTier, tier)
		})
	}
}

func TestAPIMartSeedreamRejectsAmbiguousBillingSize(t *testing.T) {
	for _, tc := range []struct {
		name          string
		size          string
		resolution    string
		withReference bool
		param         string
	}{
		{name: "adaptive reference size", size: "auto", withReference: true, param: "size"},
		{name: "inferred tier for exact smaller output", size: "2048x2048", param: "size"},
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
		{name: "Seedream mask", payload: apimartImagePayload{Model: apimartSeedreamModel, MaskURL: "https://example.com/mask.png"}, param: "mask"},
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
