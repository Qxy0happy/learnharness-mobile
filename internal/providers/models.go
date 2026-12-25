package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// ListModels fetches the provider's advertised model list. OpenAI-compatible
// providers use `GET {base}/models` with a bearer key; Anthropic uses
// `GET {base}/v1/models` (or `{base}/models` when base ends in /v1) with
// `x-api-key` and `anthropic-version`. Redirects, non-2xx responses, and
// malformed payloads return actionable *ProviderError values without leaking
// the API key.
func (c *Client) ListModels(ctx context.Context, cfg Config) ([]ModelInfo, error) {
	base, err := NormalizeBaseURL(cfg.Kind, cfg.BaseURL)
	if err != nil {
		return nil, err
	}

	var endpoint string
	switch cfg.Kind {
	case KindOpenAICompatible:
		endpoint = openAIModelsEndpoint(base)
	case KindAnthropic:
		endpoint = anthropicModelsEndpoint(base)
	default:
		return nil, &ProviderError{Message: "unsupported provider kind: " + string(cfg.Kind)}
	}

	requestCtx, cancel := context.WithTimeout(ctx, c.discoveryTimeoutValue())
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, providerErrorf(cfg.APIKey, 0, "build provider model list request: %v", err)
	}
	c.applyCommonHeaders(req)
	if cfg.APIKey != "" {
		if cfg.Kind == KindAnthropic {
			req.Header.Set("x-api-key", cfg.APIKey)
		} else {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
	}
	if cfg.Kind == KindAnthropic {
		req.Header.Set("anthropic-version", anthropicVersion)
	}

	// Clone so redirect rejection does not mutate a shared caller client.
	httpClient := *c.httpClient
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, modelListRequestError(ctx, requestCtx, cfg.APIKey, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, &ProviderError{Status: resp.StatusCode, Message: "discovery redirects are not allowed"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerHTTPError(resp, cfg.APIKey)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModelListBytes+1))
	if err != nil {
		return nil, modelListRequestError(ctx, requestCtx, cfg.APIKey, err)
	}
	if len(raw) > maxModelListBytes {
		return nil, providerErrorf(cfg.APIKey, 0, "provider model list response exceeded %d MiB", maxModelListBytes>>20)
	}
	models, parseErr := parseModelList(raw)
	if parseErr != nil {
		return nil, providerErrorf(cfg.APIKey, 0, "%v", parseErr)
	}
	return models, nil
}

func modelListRequestError(ctx, requestCtx context.Context, apiKey string, err error) *ProviderError {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return providerErrorf(apiKey, 0, "provider model list request cancelled")
	}
	if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		return providerErrorf(apiKey, 0, "provider model list request timed out")
	}
	return providerErrorf(apiKey, 0, "provider model list request failed: %v", err)
}

func parseModelList(data []byte) ([]ModelInfo, error) {
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("provider model list response was not valid JSON: %w", err)
	}
	rows, ok := modelListRows(root)
	if !ok {
		return nil, fmt.Errorf("provider model list response was not a model list")
	}
	if len(rows) > maxModelEntries {
		return nil, fmt.Errorf("model list exceeds %d entries", maxModelEntries)
	}

	byID := make(map[string]ModelInfo, len(rows))
	for _, row := range rows {
		switch value := row.(type) {
		case string:
			id := strings.TrimSpace(value)
			if id != "" {
				byID[id] = ModelInfo{ID: id, Name: id}
			}
		case map[string]any:
			id, _ := value["id"].(string)
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			name := id
			for _, field := range []string{"display_name", "name"} {
				if candidate, ok := value[field].(string); ok && strings.TrimSpace(candidate) != "" {
					name = strings.TrimSpace(candidate)
					break
				}
			}
			byID[id] = ModelInfo{ID: id, Name: name}
		}
	}
	if len(byID) == 0 {
		return []ModelInfo{}, nil
	}
	return slices.SortedFunc(maps.Values(byID), func(a, b ModelInfo) int {
		return cmp.Compare(a.ID, b.ID)
	}), nil
}

func modelListRows(root any) ([]any, bool) {
	switch value := root.(type) {
	case []any:
		return value, true
	case map[string]any:
		if rows, ok := value["data"].([]any); ok {
			return rows, true
		}
		if rows, ok := value["models"].([]any); ok {
			return rows, true
		}
	}
	return nil, false
}
