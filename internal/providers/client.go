package providers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
)

// StreamChat performs one streaming chat completion. Text deltas call
// onAccumulatedText with the full assistant text accumulated so far.
//
// Context cancellation returns Response{StopReason: "aborted", Text: partial}
// with a nil error. Provider failures return Response{StopReason: "error",
// Text: partial} with a *ProviderError.
func (c *Client) StreamChat(ctx context.Context, cfg Config, req ChatRequest, onAccumulatedText func(string)) (Response, error) {
	base, err := NormalizeBaseURL(cfg.Kind, cfg.BaseURL)
	if err != nil {
		return Response{StopReason: "error"}, err
	}
	model := req.Model
	if strings.TrimSpace(model) == "" {
		model = cfg.ModelID
	}
	if strings.TrimSpace(model) == "" {
		return Response{StopReason: "error"}, &ProviderError{Message: "model is required"}
	}
	switch cfg.Kind {
	case KindOpenAICompatible:
		return c.streamOpenAIChat(ctx, base, model, cfg, req, onAccumulatedText)
	case KindAnthropic:
		return c.streamAnthropicChat(ctx, base, model, cfg, req, onAccumulatedText)
	default:
		return Response{StopReason: "error"}, &ProviderError{Message: "unsupported provider kind: " + string(cfg.Kind)}
	}
}

func providerHTTPError(resp *http.Response, apiKey string) *ProviderError {
	body, _ := readBoundedBody(resp.Body, maxErrorBodyBytes)
	text := truncateErrorText(redact(apiKey, strings.TrimSpace(body)))
	message := "provider returned HTTP " + strconv.Itoa(resp.StatusCode)
	if text != "" {
		message += ": " + text
	}
	return &ProviderError{Status: resp.StatusCode, Message: message}
}
