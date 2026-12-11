package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strconv"
	"strings"
)

type apimartStillOptions struct {
	OutputFormat          string                        `json:"output_format,omitempty"`
	MIMEType              string                        `json:"mime_type,omitempty"`
	Background            string                        `json:"background,omitempty"`
	OutputCompression     *int                          `json:"output_compression,omitempty"`
	Moderation            string                        `json:"moderation,omitempty"`
	Complexity            string                        `json:"complexity,omitempty"`
	SafetyIdentifier      string                        `json:"safety_identifier,omitempty"`
	MarkupURL             string                        `json:"markup_url,omitempty"`
	Width                 *int                          `json:"width,omitempty"`
	Height                *int                          `json:"height,omitempty"`
	NSFWCheck             *bool                         `json:"nsfw_check,omitempty"`
	Watermark             *bool                         `json:"watermark,omitempty"`
	OptimizePromptOptions *apimartOptimizePromptOptions `json:"optimize_prompt_options,omitempty"`
	ThinkingLevel         string                        `json:"thinking_level,omitempty"`
	MediaResolution       string                        `json:"media_resolution,omitempty"`
}

type apimartOptimizePromptOptions struct {
	Mode string `json:"mode"`
}

// The common request shape is a union, but optional fields are authorized per
// model. An explicit false or zero is still a supplied setting.
func validateAPIMartStillOptions(payload apimartImagePayload) error {
	sunburst := payload.Model == apimartSunburstModel
	mai := payload.Model == apimartMAIModel
	seedream := payload.Model == apimartSeedreamModel
	nano := payload.Model == apimartNanoBananaModel
	fields := []struct {
		name      string
		present   bool
		supported bool
	}{
		{"mime_type", payload.MIMEType != "", nano},
		{"output_compression", payload.OutputCompression != nil, sunburst},
		{"moderation", payload.Moderation != "", sunburst},
		{"complexity", payload.Complexity != "", sunburst},
		{"safety_identifier", payload.SafetyIdentifier != "", sunburst},
		{"markup_url", payload.MarkupURL != "", sunburst},
		{"width", payload.Width != nil, mai},
		{"height", payload.Height != nil, mai},
		{"nsfw_check", payload.NSFWCheck != nil, mai || seedream || nano},
		{"watermark", payload.Watermark != nil, seedream},
		{"optimize_prompt_options", payload.OptimizePromptOptions != nil, seedream},
		{"thinking_level", payload.ThinkingLevel != "", nano},
		{"media_resolution", payload.MediaResolution != "", nano},
	}
	for _, field := range fields {
		if field.present && !field.supported {
			return invalidAPIMartImageRequest(field.name, "This APIMart model does not support the parameter for still images")
		}
	}
	return nil
}

// Decode scalar multipart fields through the same request type as JSON.
// The normal Images parser has already collected the uploaded image and mask.
func decodeAPIMartStillMultipart(body []byte, contentType string) (apimartImageJSONRequest, error) {
	var request apimartImageJSONRequest
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") || params["boundary"] == "" {
		return request, invalidAPIMartImageRequest("", "Invalid APIMart multipart image request")
	}
	fields := make(map[string]any)
	files := make(map[string]bool)
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return request, invalidAPIMartImageRequest("", "Invalid APIMart multipart image request")
		}
		name := part.FormName()
		if part.FileName() != "" {
			_ = part.Close()
			switch {
			case name == "image" || strings.HasPrefix(name, "image["):
				continue
			case name == "mask", name == "markup", name == "markup_url":
				kind := strings.TrimSuffix(name, "_url")
				if files[kind] {
					return request, invalidAPIMartImageRequest(name, "APIMart accepts one file for this field")
				}
				files[kind] = true
			default:
				return request, invalidAPIMartImageRequest(name, "Unsupported APIMart multipart file field")
			}
			continue
		}
		if _, exists := fields[name]; exists {
			return request, invalidAPIMartImageRequest(name, "APIMart image parameters must not repeat fields")
		}
		// Large textual references use the gateway request body limit plus
		// the corresponding per-model binary size limit at validation.
		var limit int64 = 256 << 10
		switch name {
		case "mask", "mask_url":
			limit = int64(apimartImageDataMaxBytes)*4/3 + 256
		case "markup", "markup_url":
			limit = int64(apimartMarkupMaxBytes)*4/3 + 256
		}
		raw, err := io.ReadAll(io.LimitReader(part, limit+1))
		_ = part.Close()
		if err != nil || int64(len(raw)) > limit {
			return request, invalidAPIMartImageRequest(name, "Invalid or oversized APIMart multipart field")
		}
		value := strings.TrimSpace(string(raw))
		switch name {
		case "n", "width", "height", "output_compression":
			number, err := strconv.Atoi(value)
			if err != nil {
				return request, invalidAPIMartImageRequest(name, "APIMart multipart field must be an integer")
			}
			fields[name] = number
		case "stream", "nsfw_check", "watermark":
			flag, err := strconv.ParseBool(value)
			if err != nil {
				return request, invalidAPIMartImageRequest(name, "APIMart multipart field must be a boolean")
			}
			fields[name] = flag
		case "optimize_prompt_options":
			fields[name] = json.RawMessage(value)
		case "markup", "mask":
			if strings.HasPrefix(value, "{") || strings.HasPrefix(value, "\"") {
				fields[name] = json.RawMessage(value)
			} else {
				fields[name] = value
			}
		default:
			fields[name] = value
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return request, invalidAPIMartImageRequest("", "Invalid APIMart multipart image parameters")
	}
	if err := decodeAPIMartImageJSON(encoded, &request); err != nil {
		return request, err
	}
	return request, nil
}

func apimartReferenceAlias(field string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	var address string
	if raw[0] == '"' && json.Unmarshal(raw, &address) == nil && strings.TrimSpace(address) != "" {
		return strings.TrimSpace(address), nil
	}
	var reference apimartImageRef
	if err := decodeAPIMartImageJSON(raw, &reference); err != nil {
		return "", invalidAPIMartImageRequest(field, "APIMart reference must be a URL or an image_url object")
	}
	if reference.FileID != "" || strings.TrimSpace(reference.ImageURL) == "" {
		return "", invalidAPIMartImageRequest(field, "APIMart reference requires image_url and does not support file_id")
	}
	return strings.TrimSpace(reference.ImageURL), nil
}
