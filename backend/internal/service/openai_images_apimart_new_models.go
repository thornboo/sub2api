package service

import (
	"encoding/base64"
	"fmt"
	"image/png"
	"io"
	"slices"
	"strings"
)

func normalizeAPIMartNewImagePayload(payload *apimartImagePayload) error {
	if payload.Quality != "" {
		return invalidAPIMartImageRequest("quality", "This APIMart image model does not accept quality")
	}
	switch payload.Model {
	case apimartSeedreamModel:
		if payload.MaskURL != "" {
			return invalidAPIMartImageRequest("mask", "Seedream 5.5 does not support mask editing")
		}
		if payload.N > 1 {
			return invalidAPIMartImageRequest("n", "Seedream 5.5 still images require n=1")
		}
		if opt := payload.OptimizePromptOptions; opt != nil {
			opt.Mode = strings.ToLower(strings.TrimSpace(opt.Mode))
			if opt.Mode != "standard" {
				return invalidAPIMartImageRequest("optimize_prompt_options", "Seedream 5.5 supports only standard prompt optimization")
			}
		}
		if err := normalizeAPIMartPNGJPEGOptions(payload); err != nil {
			return err
		}
		_, err := normalizeAPIMartSeedreamSize(payload)
		return err
	case apimartNanoBananaModel:
		return normalizeAPIMartNanoBananaStill(payload)
	default:
		return invalidAPIMartImageRequest("model", "Unsupported APIMart image model")
	}
}

func normalizeAPIMartPNGJPEGOptions(payload *apimartImagePayload) error {
	payload.OutputFormat = strings.ToLower(strings.TrimSpace(payload.OutputFormat))
	if payload.OutputFormat == "jpg" {
		payload.OutputFormat = "jpeg"
	}
	if !slices.Contains([]string{"", "png", "jpeg"}, payload.OutputFormat) {
		return invalidAPIMartImageRequest("output_format", "This APIMart still image model supports PNG or JPEG output")
	}
	payload.Background = strings.ToLower(strings.TrimSpace(payload.Background))
	if !slices.Contains([]string{"", "auto", "transparent", "opaque"}, payload.Background) {
		return invalidAPIMartImageRequest("background", "Background must be auto, transparent, or opaque")
	}
	if payload.Background == "transparent" {
		if payload.OutputFormat == "jpeg" {
			return invalidAPIMartImageRequest("output_format", "A transparent background requires PNG output")
		}
		payload.OutputFormat = "png"
	}
	return nil
}

func normalizeAPIMartNanoBananaStill(payload *apimartImagePayload) error {
	payload.OutputFormat = strings.ToLower(strings.TrimSpace(payload.OutputFormat))
	if payload.OutputFormat == "jpg" {
		payload.OutputFormat = "jpeg"
	}
	if mimeType := strings.ToLower(strings.TrimSpace(payload.MIMEType)); mimeType != "" {
		if mimeType != "image/png" && mimeType != "image/jpeg" {
			return invalidAPIMartImageRequest("mime_type", "Nano Banana 3 supports image/png or image/jpeg")
		}
		format := strings.TrimPrefix(mimeType, "image/")
		if payload.OutputFormat != "" && payload.OutputFormat != format {
			return invalidAPIMartImageRequest("mime_type", "mime_type and output_format specify different formats")
		}
		payload.OutputFormat = format
	}
	payload.MIMEType = ""
	if err := normalizeAPIMartPNGJPEGOptions(payload); err != nil {
		return err
	}

	payload.ThinkingLevel = strings.ToLower(strings.TrimSpace(payload.ThinkingLevel))
	if !slices.Contains([]string{"", "minimal", "medium", "high"}, payload.ThinkingLevel) {
		return invalidAPIMartImageRequest("thinking_level", "Nano Banana 3 thinking level must be minimal, medium, or high")
	}
	payload.MediaResolution = strings.ToLower(strings.TrimSpace(payload.MediaResolution))
	if !slices.Contains([]string{"", "low", "medium", "high", "ultra_high"}, payload.MediaResolution) {
		return invalidAPIMartImageRequest("media_resolution", "Nano Banana 3 media resolution must be low, medium, high, or ultra_high")
	}
	if payload.N > 4 {
		return invalidAPIMartImageRequest("n", "Nano Banana 3 supports at most four still images")
	}
	payload.Size = strings.ToLower(strings.TrimSpace(payload.Size))
	payload.Resolution = strings.ToUpper(strings.TrimSpace(payload.Resolution))
	if payload.MaskURL != "" {
		return validateAPIMartNanoMaskEdit(payload)
	}
	if !slices.Contains([]string{"", "auto", "1:1", "1:4", "1:8", "2:3", "3:2", "3:4", "4:1", "4:3", "4:5", "5:4", "8:1", "9:16", "16:9", "21:9"}, payload.Size) {
		return invalidAPIMartImageRequest("size", "Nano Banana 3 requires auto or a supported aspect ratio")
	}
	if payload.Resolution == "" {
		payload.Resolution = "1K"
	}
	if !slices.Contains([]string{"1K", "2K", "4K", "8K"}, payload.Resolution) {
		return invalidAPIMartImageRequest("resolution", "Nano Banana 3 supports 1K, 2K, 4K, or 8K resolution")
	}
	if payload.Resolution == "8K" && payload.N > 1 {
		return invalidAPIMartImageRequest("n", "Nano Banana 3 8K output requires n=1")
	}
	return nil
}

func validateAPIMartNanoMaskEdit(payload *apimartImagePayload) error {
	if len(payload.ImageURLs) == 0 {
		return invalidAPIMartImageRequest("image_urls", "Nano Banana 3 mask edits require a reference image")
	}
	if payload.Size != "" {
		return invalidAPIMartImageRequest("size", "Nano Banana 3 mask edits use the reference image dimensions")
	}
	if payload.Resolution != "" {
		return invalidAPIMartImageRequest("resolution", "Nano Banana 3 mask edits use the reference image dimensions")
	}
	if payload.Background != "" {
		return invalidAPIMartImageRequest("background", "Nano Banana 3 mask edits do not accept background")
	}

	// Check inline image headers before submission. APIMart validates the
	// source pixels and fetches and validates public URLs.
	var referenceWidth, referenceHeight int
	if reference := payload.ImageURLs[0]; isAPIMartInlineImage(reference) {
		var ok bool
		referenceWidth, referenceHeight, ok = parseAPIMartSizePair(detectOpenAIImageResultSize(reference), "x")
		if !ok || !validAPIMartNanoMaskSize(referenceWidth, referenceHeight) {
			return invalidAPIMartImageRequest("image_urls", "The first Nano Banana 3 reference must be 250,000 to 4,194,304 pixels and within a 1:8 to 8:1 aspect ratio")
		}
	}
	if isAPIMartInlineImage(payload.MaskURL) {
		_, encoded, found := strings.Cut(payload.MaskURL, ",")
		if !found {
			return invalidAPIMartImageRequest("mask", "Nano Banana 3 requires a PNG mask")
		}
		reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
		dimensions, err := png.DecodeConfig(io.LimitReader(reader, maxOpenAIImageDimensionProbeBytes))
		if err != nil {
			return invalidAPIMartImageRequest("mask", "Nano Banana 3 requires a PNG mask")
		}
		if !validAPIMartNanoMaskSize(dimensions.Width, dimensions.Height) {
			return invalidAPIMartImageRequest("mask", "Nano Banana 3 mask dimensions must be 250,000 to 4,194,304 pixels and within a 1:8 to 8:1 aspect ratio")
		}
		if referenceWidth > 0 && (dimensions.Width != referenceWidth || dimensions.Height != referenceHeight) {
			return invalidAPIMartImageRequest("mask", "Nano Banana 3 mask dimensions must match the first reference image")
		}
	}
	return nil
}

func isAPIMartInlineImage(address string) bool {
	const prefix = "data:"
	return len(address) >= len(prefix) && strings.EqualFold(address[:len(prefix)], prefix)
}

func validAPIMartNanoMaskSize(width, height int) bool {
	if width <= 0 || height <= 0 || width > 4_194_304 || height > 4_194_304 {
		return false
	}
	pixels := int64(width) * int64(height)
	return pixels >= 250_000 && pixels <= 4_194_304 && width <= 8*height && height <= 8*width
}

// Named sizes unambiguously select a tariff. The receipt determines which of
// the plausible tiers was charged for smaller exact sizes or adaptive edits.
func apimartSeedreamBillingTiers(payload apimartImagePayload) ([]string, error) {
	return normalizeAPIMartSeedreamSize(&payload)
}

func normalizeAPIMartSeedreamSize(payload *apimartImagePayload) ([]string, error) {
	size := strings.ToUpper(strings.TrimSpace(payload.Size))
	resolution := strings.ToUpper(strings.TrimSpace(payload.Resolution))
	if !slices.Contains([]string{"", "1K", "1.5K", "2K"}, resolution) {
		return nil, invalidAPIMartImageRequest("resolution", "Seedream 5.5 supports 1K, 1.5K, or 2K resolution; request 4K with exact dimensions")
	}
	if strings.Contains(size, "X") {
		width, height, ok := parseAPIMartSizePair(size, "X")
		if resolution != "" || !ok || width > 8_294_400 || height > 8_294_400 || !validAPIMartSeedreamAspectRatio(width, height) {
			return nil, invalidAPIMartImageRequest("size", "Use exact Seedream 5.5 dimensions without a resolution and within the supported aspect ratios")
		}
		pixels := int64(width) * int64(height)
		if pixels < 921_600 || pixels > 8_294_400 {
			return nil, invalidAPIMartImageRequest("size", "Seedream 5.5 exact dimensions require 921,600 to 8,294,400 total pixels")
		}
		payload.Size = fmt.Sprintf("%dx%d", width, height)
		payload.Resolution = ""
		if pixels > 4_624_220 {
			return []string{"4K"}, nil
		}
		return []string{"1K", "2K"}, nil
	}
	if size == "AUTO" && len(payload.ImageURLs) != 0 {
		if resolution != "" {
			return nil, invalidAPIMartImageRequest("resolution", "Use automatic sizing without resolution for Seedream 5.5 reference image edits")
		}
		payload.Size = "auto"
		payload.Resolution = ""
		return []string{"1K", "2K"}, nil
	}
	if size == "" || size == "AUTO" {
		size = resolution
		if size == "" {
			size = "2K"
		}
	}
	if slices.Contains([]string{"1K", "1.5K", "2K"}, size) {
		if resolution != "" && resolution != size {
			return nil, invalidAPIMartImageRequest("resolution", "Seedream 5.5 size and resolution specify different tiers")
		}
		payload.Size = size
		payload.Resolution = ""
		resolution = size
	} else {
		width, height, ok := parseAPIMartSizePair(size, ":")
		if !ok || !validAPIMartSeedreamAspectRatio(width, height) {
			return nil, invalidAPIMartImageRequest("size", "Seedream 5.5 requires a size tier or an aspect ratio from 1:16 to 16:1")
		}
		if resolution == "" {
			resolution = "2K"
		}
		payload.Size = fmt.Sprintf("%d:%d", width, height)
		payload.Resolution = resolution
	}
	if resolution == "1.5K" {
		return []string{"1K"}, nil
	}
	return []string{resolution}, nil
}

func validAPIMartSeedreamAspectRatio(width, height int) bool {
	ratio := float64(width) / float64(height)
	return ratio >= 1.0/16 && ratio <= 16
}
