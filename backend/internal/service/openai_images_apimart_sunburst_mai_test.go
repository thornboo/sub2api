package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIMartSunburstStillNormalizesDocumentedOptions(t *testing.T) {
	compression := 0
	payload := apimartImagePayload{
		Model: apimartSunburstModel, Prompt: "Change the product background", N: 4,
		Size: "1600X1200", Resolution: "4K", Quality: " HIGH ",
		ImageURLs: []string{"https://cdn.example.com/reference.png"},
		apimartStillOptions: apimartStillOptions{
			OutputFormat: " WEBP ", OutputCompression: &compression, Background: "Transparent",
			Moderation: " AUTO ", Complexity: "Medium", SafetyIdentifier: "test-subject",
			MarkupURL: " https://cdn.example.com/overlay.png ",
		},
	}
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Equal(t, "1600x1200", payload.Size)
	require.Empty(t, payload.Resolution, "a ratio resolution is ignored with exact dimensions")
	require.Equal(t, "high", payload.Quality)
	require.Equal(t, 4, payload.N)
	require.Equal(t, "webp", payload.OutputFormat)
	require.Equal(t, "transparent", payload.Background)
	require.Equal(t, 0, *payload.OutputCompression)
	require.Equal(t, "auto", payload.Moderation)
	require.Equal(t, "medium", payload.Complexity)
	require.Equal(t, "test-subject", payload.SafetyIdentifier)
	require.Equal(t, "https://cdn.example.com/overlay.png", payload.MarkupURL)

	payload.OutputFormat = ""
	payload.OutputCompression = nil
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Equal(t, "png", payload.OutputFormat)
}

func TestAPIMartSunburstStillRejectsInvalidOptionCombinations(t *testing.T) {
	for _, test := range []struct {
		name, param string
		set         func(*apimartImagePayload)
	}{
		{"fifth image", "n", func(p *apimartImagePayload) { p.N = 5 }},
		{"GIF output", "output_format", func(p *apimartImagePayload) { p.OutputFormat = "gif" }},
		{"SVG output", "output_format", func(p *apimartImagePayload) { p.OutputFormat = "svg" }},
		{"transparent JPEG", "background", func(p *apimartImagePayload) {
			p.Background, p.OutputFormat = "transparent", "jpeg"
		}},
		{"PNG compression", "output_compression", func(p *apimartImagePayload) {
			value := 80
			p.OutputCompression = &value
		}},
		{"compression above 100", "output_compression", func(p *apimartImagePayload) {
			value := 101
			p.OutputFormat, p.OutputCompression = "webp", &value
		}},
		{"unknown moderation", "moderation", func(p *apimartImagePayload) { p.Moderation = "off" }},
		{"unknown complexity", "complexity", func(p *apimartImagePayload) { p.Complexity = "auto" }},
		{"overlong safety identifier", "safety_identifier", func(p *apimartImagePayload) {
			p.SafetyIdentifier = strings.Repeat("测", 129)
		}},
		{"markup without ref", "markup_url", func(p *apimartImagePayload) {
			p.MarkupURL = "https://cdn.example.com/overlay.png"
		}},
		{"markup with mask", "markup_url", func(p *apimartImagePayload) {
			p.ImageURLs = []string{"https://cdn.example.com/reference.png"}
			p.MarkupURL, p.MaskURL = "https://cdn.example.com/overlay.png", "https://cdn.example.com/mask.png"
		}},
		{"untrusted markup", "markup_url", func(p *apimartImagePayload) {
			p.ImageURLs = []string{"https://cdn.example.com/reference.png"}
			p.MarkupURL = "https://127.0.0.1/overlay.png"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload := apimartImagePayload{Model: apimartSunburstModel, N: 1}
			test.set(&payload)
			var requestError *OpenAIImagesUpstreamError
			require.ErrorAs(t, normalizeAPIMartSunburstOrMAI(&payload), &requestError)
			require.Equal(t, http.StatusBadRequest, requestError.StatusCode)
			require.Equal(t, test.param, requestError.Param)
		})
	}
}

func TestAPIMartMAIStillUsesDocumentedDimensionsAndFixedPNG(t *testing.T) {
	width, height := 2047, 1135
	nsfw := true
	payload := apimartImagePayload{
		Model: apimartMAIModel, N: 1, Size: "auto", Resolution: "4K",
		apimartStillOptions: apimartStillOptions{
			OutputFormat: "PNG", Width: &width, Height: &height, Background: " Opaque ", NSFWCheck: &nsfw,
		},
	}
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Empty(t, payload.Size)
	require.Empty(t, payload.Resolution)
	require.Equal(t, width, *payload.Width)
	require.Equal(t, height, *payload.Height)
	require.Empty(t, payload.OutputFormat)
	require.Equal(t, "opaque", payload.Background)
	require.True(t, *payload.NSFWCheck)

	payload.ImageURLs = []string{"https://cdn.example.com/reference.png"}
	payload.Size, payload.Resolution = "16:9", "2K"
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Empty(t, payload.Size)
	require.Empty(t, payload.Resolution)
	require.Nil(t, payload.Width)
	require.Nil(t, payload.Height)

	payload.ImageURLs = nil
	payload.Size, payload.Resolution = "16:9", "2k"
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Equal(t, "16:9", payload.Size)
	require.Equal(t, "2K", payload.Resolution)
	payload.Size = "2048x1152"
	require.NoError(t, normalizeAPIMartSunburstOrMAI(&payload))
	require.Empty(t, payload.Size)
	require.Empty(t, payload.Resolution)
	require.Equal(t, 2048, *payload.Width)
	require.Equal(t, 1152, *payload.Height)
}

func TestAPIMartMAIStillRejectsUnsupportedChoices(t *testing.T) {
	for _, test := range []struct {
		name, param string
		set         func(*apimartImagePayload)
	}{
		{"JPEG output", "output_format", func(p *apimartImagePayload) { p.OutputFormat = "jpeg" }},
		{"transparent background", "background", func(p *apimartImagePayload) { p.Background = "transparent" }},
		{"quality override", "quality", func(p *apimartImagePayload) { p.Quality = "high" }},
		{"multiple images", "n", func(p *apimartImagePayload) { p.N = 2 }},
		{"4K resolution", "resolution", func(p *apimartImagePayload) { p.Resolution = "4K" }},
		{"auto generation size", "size", func(p *apimartImagePayload) { p.Size = "auto" }},
		{"mask", "mask", func(p *apimartImagePayload) { p.MaskURL = "https://cdn.example.com/mask.png" }},
		{"partial pixel pair", "width", func(p *apimartImagePayload) {
			width := 1024
			p.Width = &width
		}},
		{"too many pixels", "width", func(p *apimartImagePayload) {
			width, height := 3000, 2000
			p.Width, p.Height = &width, &height
		}},
		{"too few pixels", "width", func(p *apimartImagePayload) {
			width, height := 767, 1024
			p.Width, p.Height = &width, &height
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload := apimartImagePayload{Model: apimartMAIModel, N: 1}
			test.set(&payload)
			var requestError *OpenAIImagesUpstreamError
			require.ErrorAs(t, normalizeAPIMartSunburstOrMAI(&payload), &requestError)
			require.Equal(t, http.StatusBadRequest, requestError.StatusCode)
			require.Equal(t, test.param, requestError.Param)
		})
	}
}
