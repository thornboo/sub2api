package service

import (
	"fmt"
	"slices"
	"strings"
)

func normalizeAPIMartNewImagePayload(payload *apimartImagePayload) error {
	if payload.Quality != "" {
		return invalidAPIMartImageRequest("quality", "This APIMart image model does not accept quality")
	}
	if payload.MaskURL != "" {
		return invalidAPIMartImageRequest("mask", "This APIMart image route supports reference images without a mask")
	}

	switch payload.Model {
	case apimartSeedreamModel:
		_, err := normalizeAPIMartSeedreamSize(payload)
		return err
	case apimartNanoBananaModel:
		payload.Size = strings.ToLower(strings.TrimSpace(payload.Size))
		if !slices.Contains([]string{"", "auto", "1:1", "1:4", "1:8", "2:3", "3:2", "3:4", "4:1", "4:3", "4:5", "5:4", "8:1", "9:16", "16:9", "21:9"}, payload.Size) {
			return invalidAPIMartImageRequest("size", "Nano Banana 3 requires auto or a supported aspect ratio")
		}
		payload.Resolution = strings.ToUpper(strings.TrimSpace(payload.Resolution))
		if payload.Resolution == "" {
			payload.Resolution = "1K"
		}
		if !slices.Contains([]string{"1K", "2K", "4K", "8K"}, payload.Resolution) {
			return invalidAPIMartImageRequest("resolution", "Nano Banana 3 supports 1K, 2K, 4K, or 8K resolution")
		}
		return nil
	default:
		return invalidAPIMartImageRequest("model", "Unsupported APIMart image model")
	}
}

func apimartSeedreamBillingTier(payload apimartImagePayload) (string, error) {
	return normalizeAPIMartSeedreamSize(&payload)
}

func normalizeAPIMartSeedreamSize(payload *apimartImagePayload) (string, error) {
	size := strings.ToUpper(strings.TrimSpace(payload.Size))
	resolution := strings.ToUpper(strings.TrimSpace(payload.Resolution))
	if !slices.Contains([]string{"", "1K", "1.5K", "2K"}, resolution) {
		return "", invalidAPIMartImageRequest("resolution", "Seedream 5.5 supports 1K, 1.5K, or 2K resolution; request 4K with exact dimensions")
	}
	if strings.Contains(size, "X") {
		width, height, ok := parseAPIMartSizePair(size, "X")
		if resolution != "" || !ok || width > 8_294_400 || height > 8_294_400 || !validAPIMartSeedreamAspectRatio(width, height) {
			return "", invalidAPIMartImageRequest("size", "Use exact Seedream 5.5 dimensions without a resolution and within the supported aspect ratios")
		}
		pixels := int64(width) * int64(height)
		// APIMart documents the exact-dimension boundary for 4K. Prefer named
		// tiers for smaller outputs so the price can be quoted before submission.
		if pixels <= 4_624_220 || pixels > 8_294_400 {
			return "", invalidAPIMartImageRequest("size", "Use exact dimensions for the Seedream 5.5 4K tier or a named resolution for smaller outputs")
		}
		payload.Size = fmt.Sprintf("%dx%d", width, height)
		payload.Resolution = ""
		return "4K", nil
	}
	if size == "AUTO" && len(payload.ImageURLs) != 0 {
		return "", invalidAPIMartImageRequest("size", "Seedream 5.5 reference image edits require a named resolution to determine the output price")
	}
	if size == "" || size == "AUTO" {
		size = resolution
		if size == "" {
			size = "2K"
		}
	}
	if slices.Contains([]string{"1K", "1.5K", "2K"}, size) {
		if resolution != "" && resolution != size {
			return "", invalidAPIMartImageRequest("resolution", "Seedream 5.5 size and resolution specify different tiers")
		}
		payload.Size = size
		payload.Resolution = ""
		resolution = size
	} else {
		width, height, ok := parseAPIMartSizePair(size, ":")
		if !ok || !validAPIMartSeedreamAspectRatio(width, height) {
			return "", invalidAPIMartImageRequest("size", "Seedream 5.5 requires a size tier or an aspect ratio from 1:16 to 16:1")
		}
		if resolution == "" {
			resolution = "2K"
		}
		payload.Size = fmt.Sprintf("%d:%d", width, height)
		payload.Resolution = resolution
	}
	if resolution == "1.5K" {
		return "1K", nil
	}
	return resolution, nil
}

func validAPIMartSeedreamAspectRatio(width, height int) bool {
	ratio := float64(width) / float64(height)
	return ratio >= 1.0/16 && ratio <= 16
}
