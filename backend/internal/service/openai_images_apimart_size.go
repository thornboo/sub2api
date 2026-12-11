package service

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

// APIMart resolution metadata is independent of the verified Token usage and
// Seedream quote used to settle the request.
func resolveAPIMartImageSize(payload gjson.Result, requestedSize string, outputSizes []string, imageOutputTokens int, seedreamTier string) ImageBillingSizeResolution {
	model := payload.Get("model").String()
	size := payload.Get("size").String()
	resolution := strings.ToUpper(payload.Get("resolution").String())
	maiEdit := model == apimartMAIModel && payload.Get("image_urls.0").Exists()
	var width, height int64
	if model == apimartMAIModel && !maiEdit {
		width, height = payload.Get("width").Int(), payload.Get("height").Int()
	}
	inputSize := requestedSize
	if width > 0 && height > 0 {
		inputSize = fmt.Sprintf("%dx%d", width, height)
	} else if resolution == "8K" {
		// The ledger uses 4K as its highest bucket. Keep the requested 8K
		// separately so it is visible even without output dimensions.
		inputSize = resolution
	} else if inputSize == "" {
		inputSize = size
		if inputSize == "" {
			inputSize = resolution
		}
	}
	resolved := ResolveImageBillingSize(inputSize, outputSizes)
	if seedreamTier != "" {
		if resolved.BillingSize != seedreamTier {
			resolved.Breakdown = nil
		}
		resolved.BillingSize = seedreamTier
		resolved.Source = ImageSizeSourceOutput
		return resolved
	}

	hasMask := model == apimartNanoBananaModel && payload.Get("mask_url").String() != ""
	if resolved.Source == ImageSizeSourceOutput {
		if model != apimartMAIModel && !hasMask {
			return resolved
		}
		var exact ImageBillingSizeResolution
		exact.Breakdown = make(map[string]int)
		for _, dimensions := range outputSizes {
			if tier := apimartImageAreaTier(dimensions); tier != "" {
				if exact.OutputSize == "" {
					exact.OutputSize = dimensions
				}
				if imageTierRank(tier) > imageTierRank(exact.BillingSize) {
					exact.BillingSize = tier
				}
				exact.Breakdown[tier]++
			}
		}
		if exact.BillingSize != "" {
			exact.InputSize = inputSize
			exact.Source = ImageSizeSourceOutput
			return exact
		}
		resolved.OutputSize = ""
		resolved.Breakdown = nil
	}

	// Only the normalized provider controls determine the fallback. A raw
	// request's aspect ratio or a size ignored by the provider is not a tier.
	resolved.BillingSize = ImageBillingSize2K
	resolved.Source = ImageSizeSourceDefault
	switch {
	case maiEdit:
		// MAI edits select dimensions from the references. The provider bills
		// one output Token per 1024 pixels, which proves area, not width/height.
		if imageOutputTokens > 0 && imageOutputTokens <= 4096 {
			resolved.BillingSize = apimartPixelAreaTier(int64(imageOutputTokens) * 1024)
			resolved.Source = ImageSizeSourceOutput
		}
	case hasMask:
		inline := payload.Get("image_urls.0").String()
		if !isAPIMartInlineImage(inline) {
			inline = payload.Get("mask_url").String()
		}
		if isAPIMartInlineImage(inline) {
			dimensions := detectOpenAIImageResultSize(inline)
			if tier := apimartImageAreaTier(dimensions); tier != "" {
				resolved.BillingSize = tier
				resolved.InputSize = dimensions
				resolved.Source = ImageSizeSourceInput
			}
		}
	case width > 0 && height > 0:
		// MAI rounds exact input dimensions down to multiples of 32.
		if tier := apimartPixelAreaTier((width / 32 * 32) * (height / 32 * 32)); tier != "" {
			resolved.BillingSize = tier
			resolved.Source = ImageSizeSourceInput
		}
	case resolution == "8K":
		resolved.BillingSize = ImageBillingSize4K
		resolved.Source = ImageSizeSourceInput
	default:
		if tier, ok := ClassifyImageBillingTier(size); ok {
			resolved.BillingSize = tier
			resolved.Source = ImageSizeSourceInput
		} else if tier, ok := ClassifyImageBillingTier(resolution); ok {
			resolved.BillingSize = tier
			resolved.Source = ImageSizeSourceInput
		} else {
			resolved.BillingSize = ImageBillingSize1K
		}
	}
	return resolved
}

func apimartImageAreaTier(size string) string {
	width, height, ok := parseImageBillingDimensions(size)
	if !ok {
		return ""
	}
	return apimartPixelAreaTier(int64(width) * int64(height))
}

func apimartPixelAreaTier(pixels int64) string {
	switch {
	case pixels > 0 && pixels <= 1_048_576:
		return ImageBillingSize1K
	case pixels > 0 && pixels <= 4_194_304:
		return ImageBillingSize2K
	default:
		return ""
	}
}

// Capture exact dimensions if the receipt includes them with the image URL.
// Unknown or malformed optional metadata must never reject a paid result.
func apimartReportedImageSize(image gjson.Result) string {
	width, widthOK := boundedJSONNonNegativeInt(image.Get("width"))
	height, heightOK := boundedJSONNonNegativeInt(image.Get("height"))
	if !widthOK || !heightOK || width < 1 || height < 1 || width > 32768 || height > 32768 {
		return ""
	}
	return fmt.Sprintf("%dx%d", width, height)
}
