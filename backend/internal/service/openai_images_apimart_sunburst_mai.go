package service

import (
	"slices"
	"strings"
	"unicode/utf8"
)

var apimartSunburstMarkupPolicy = apimartReferenceLimits{maxBytes: apimartMarkupMaxBytes, media: []string{"image/png"}}

func normalizeAPIMartSunburstOrMAI(payload *apimartImagePayload) error {
	payload.Size = strings.ToLower(strings.TrimSpace(payload.Size))
	payload.Resolution = strings.ToLower(strings.TrimSpace(payload.Resolution))
	payload.Quality = strings.ToLower(strings.TrimSpace(payload.Quality))
	payload.OutputFormat = strings.ToLower(strings.TrimSpace(payload.OutputFormat))
	if payload.OutputFormat == "jpg" {
		payload.OutputFormat = "jpeg"
	}
	payload.Background = strings.ToLower(strings.TrimSpace(payload.Background))

	switch payload.Model {
	case apimartSunburstModel:
		return normalizeAPIMartSunburstStill(payload)
	case apimartMAIModel:
		return normalizeAPIMartMAIStill(payload)
	default:
		return invalidAPIMartImageRequest("model", "Unsupported APIMart image model")
	}
}

func normalizeAPIMartSunburstStill(payload *apimartImagePayload) error {
	if payload.N < 1 || payload.N > 4 {
		return invalidAPIMartImageRequest("n", "Sunburst still images support n=1 through n=4")
	}
	if strings.Contains(payload.Size, "x") {
		payload.Resolution = ""
	} else if !slices.Contains([]string{"", "1k", "2k", "4k"}, payload.Resolution) {
		return invalidAPIMartImageRequest("resolution", "Sunburst supports 1k, 2k and 4k resolution")
	}
	if !validAPIMartImageSize(payload.Size, payload.Resolution, false) {
		return invalidAPIMartImageRequest("size", "Use a supported Sunburst aspect ratio or exact image dimensions")
	}
	if !slices.Contains([]string{"", "auto", "low", "medium", "high", "xhigh", "max"}, payload.Quality) {
		return invalidAPIMartImageRequest("quality", "Sunburst quality must be auto, low, medium, high, xhigh or max")
	}
	if !slices.Contains([]string{"", "png", "jpeg", "webp"}, payload.OutputFormat) {
		return invalidAPIMartImageRequest("output_format", "Sunburst still images support png, jpeg or webp")
	}
	switch payload.Background {
	case "", "auto", "opaque":
	case "transparent":
		if payload.OutputFormat == "" {
			payload.OutputFormat = "png"
		}
		if payload.OutputFormat != "png" && payload.OutputFormat != "webp" {
			return invalidAPIMartImageRequest("background", "Transparent Sunburst images require png or webp")
		}
	default:
		return invalidAPIMartImageRequest("background", "Sunburst background must be auto, opaque or transparent")
	}
	if compression := payload.OutputCompression; compression != nil {
		if *compression < 0 || *compression > 100 || (payload.OutputFormat != "jpeg" && payload.OutputFormat != "webp") {
			return invalidAPIMartImageRequest("output_compression", "Sunburst output_compression must be between 0 and 100 with jpeg or webp")
		}
	}
	payload.Moderation = strings.ToLower(strings.TrimSpace(payload.Moderation))
	if !slices.Contains([]string{"", "auto", "low"}, payload.Moderation) {
		return invalidAPIMartImageRequest("moderation", "Sunburst moderation must be auto or low")
	}
	payload.Complexity = strings.ToLower(strings.TrimSpace(payload.Complexity))
	if !slices.Contains([]string{"", "low", "medium", "high"}, payload.Complexity) {
		return invalidAPIMartImageRequest("complexity", "Sunburst complexity must be low, medium or high")
	}
	payload.SafetyIdentifier = strings.TrimSpace(payload.SafetyIdentifier)
	if utf8.RuneCountInString(payload.SafetyIdentifier) > 128 {
		return invalidAPIMartImageRequest("safety_identifier", "Sunburst safety_identifier must not exceed 128 characters")
	}
	payload.MarkupURL = strings.TrimSpace(payload.MarkupURL)
	if payload.MarkupURL != "" {
		if len(payload.ImageURLs) == 0 || payload.MaskURL != "" {
			return invalidAPIMartImageRequest("markup_url", "Sunburst markup requires a reference image and cannot be used with a mask")
		}
		if err := apimartSunburstMarkupPolicy.validate(payload.MarkupURL); err != nil {
			return invalidAPIMartImageRequest("markup_url", "Sunburst markup must be a public HTTPS URL or PNG data URL up to 50MB")
		}
	}
	return nil
}

func normalizeAPIMartMAIStill(payload *apimartImagePayload) error {
	if payload.N != 1 {
		return invalidAPIMartImageRequest("n", "mai-image-2.7 requires n=1")
	}
	if payload.Quality != "" {
		return invalidAPIMartImageRequest("quality", "mai-image-2.7 does not accept a quality parameter")
	}
	if payload.MaskURL != "" {
		return invalidAPIMartImageRequest("mask", "mai-image-2.7 does not accept a mask")
	}
	if payload.OutputFormat != "" && payload.OutputFormat != "png" {
		return invalidAPIMartImageRequest("output_format", "mai-image-2.7 always returns png")
	}
	// The provider ignores output_format and always produces a PNG.
	payload.OutputFormat = ""
	if !slices.Contains([]string{"", "auto", "opaque"}, payload.Background) {
		return invalidAPIMartImageRequest("background", "mai-image-2.7 background must be auto or opaque")
	}
	if len(payload.ImageURLs) > 0 {
		// MAI edit dimensions are chosen by the model using the references.
		payload.Size = ""
		payload.Resolution = ""
		payload.Width = nil
		payload.Height = nil
		return nil
	}
	if payload.Width != nil || payload.Height != nil {
		if payload.Width == nil || payload.Height == nil {
			return invalidAPIMartImageRequest("width", "mai-image-2.7 width and height must be provided together")
		}
		if !validAPIMartMAIDimensions(*payload.Width, *payload.Height) {
			return invalidAPIMartImageRequest("width", "mai-image-2.7 exact dimensions must be at least 768 pixels per side and at most 4194304 total pixels")
		}
		payload.Size = ""
		payload.Resolution = ""
		return nil
	}
	if strings.Contains(payload.Size, "x") {
		width, height, ok := parseAPIMartSizePair(payload.Size, "x")
		if !ok || !validAPIMartMAIDimensions(width, height) {
			return invalidAPIMartImageRequest("size", "Use supported MAI exact image dimensions")
		}
		// Translate the OpenAI-style size alias to MAI's native pixel fields.
		payload.Width = &width
		payload.Height = &height
		payload.Size = ""
		payload.Resolution = ""
		return nil
	}
	if !slices.Contains([]string{"", "1k", "2k"}, payload.Resolution) {
		return invalidAPIMartImageRequest("resolution", "mai-image-2.7 supports 1K and 2K resolution")
	}
	payload.Resolution = strings.ToUpper(payload.Resolution)
	if !validAPIMartImageSize(payload.Size, payload.Resolution, true) {
		return invalidAPIMartImageRequest("size", "Use a supported MAI aspect ratio or exact image dimensions")
	}
	return nil
}

func validAPIMartMAIDimensions(width, height int) bool {
	return width >= 768 && height >= 768 && width <= 4_194_304/height
}
