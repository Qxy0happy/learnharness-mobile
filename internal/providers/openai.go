package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIFunctionSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAIToolSpec struct {
	Type     string             `json:"type"`
	Function openAIFunctionSpec `json:"function"`
}

type openAIRequestBody struct {
	Model               string              `json:"model"`
	Messages            []openAIMessage     `json:"messages"`
	Stream              bool                `json:"stream"`
	StreamOptions       openAIStreamOptions `json:"stream_options"`
	Store               bool                `json:"store"`
	Tools               []openAIToolSpec    `json:"tools,omitempty"`
	MaxCompletionTokens int                 `json:"max_completion_tokens,omitempty"`
	MaxTokens           int                 `json:"max_tokens,omitempty"`
}

func openAIMaxTokensField(baseURL string) string {
	for _, marker := range []string{
		"chutes",
		"api.deepseek.com",
		"api.moonshot.",
		"gateway.ai.cloudflare.com",
		"api.together.ai",
		"api.together.xyz",
		"integrate.api.nvidia.com",
		"api.ant-ling.com",
		"api.z.ai",
		"open.bigmodel.cn",
	} {
		if strings.Contains(baseURL, marker) {
			return "max_tokens"
		}
	}
	return "max_completion_tokens"
}

func buildOpenAIRequest(req ChatRequest, model, baseURL string) ([]byte, error) {
	messages := make([]openAIMessage, 0, len(req.Messages)+1)
	if req.System != "" {
		messages = append(messages, openAIMessage{Role: "system", Content: req.System})
	}
	for _, msg := range req.Messages {
		switch msg.Role {
		case "system":
			if msg.Text != "" {
				messages = append(messages, openAIMessage{Role: "system", Content: msg.Text})
			}
		case "user":
			messages = append(messages, openAIMessage{Role: "user", Content: userMessageText(msg.Text)})
		case "assistant":
			toolCalls := make([]openAIToolCall, 0, len(msg.ToolCalls))
			for _, call := range msg.ToolCalls {
				args, err := argumentsObject(call.Arguments, fmt.Sprintf("tool call %q arguments", call.Name))
				if err != nil {
					return nil, err
				}
				toolCalls = append(toolCalls, openAIToolCall{
					ID:   call.ID,
					Type: "function",
					Function: openAIFunction{
						Name:      call.Name,
						Arguments: string(args),
					},
				})
			}
			if msg.Text == "" && len(toolCalls) == 0 {
				continue
			}
			assistant := openAIMessage{Role: "assistant", ToolCalls: toolCalls}
			if msg.Text != "" {
				assistant.Content = msg.Text
			}
			messages = append(messages, assistant)
		case "tool":
			content := msg.Text
			if strings.TrimSpace(content) == "" {
				content = "(no tool output)"
			}
			messages = append(messages, openAIMessage{
				Role:       "tool",
				Content:    content,
				ToolCallID: msg.ToolCallID,
			})
		default:
			return nil, fmt.Errorf("unsupported message role %q", msg.Role)
		}
	}

	body := openAIRequestBody{
		Model:         model,
		Messages:      messages,
		Stream:        true,
		StreamOptions: openAIStreamOptions{IncludeUsage: true},
	}
	if req.MaxTokens > 0 {
		if openAIMaxTokensField(baseURL) == "max_tokens" {
			body.MaxTokens = req.MaxTokens
		} else {
			body.MaxCompletionTokens = req.MaxTokens
		}
	}
	if len(req.Tools) > 0 {
		body.Tools = make([]openAIToolSpec, 0, len(req.Tools))
		for _, tool := range req.Tools {
			params, err := schemaObject(tool.Parameters, fmt.Sprintf("tool %q parameters", tool.Name))
			if err != nil {
				return nil, err
			}
			body.Tools = append(body.Tools, openAIToolSpec{
				Type: "function",
				Function: openAIFunctionSpec{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  params,
				},
			})
		}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode provider request: %w", err)
	}
	return encoded, nil
}

func (c *Client) streamOpenAIChat(parent context.Context, base, model string, cfg Config, req ChatRequest, onText func(string)) (Response, error) {
	payload, err := buildOpenAIRequest(req, model, base)
	if err != nil {
		return Response{StopReason: "error"}, providerErrorf(cfg.APIKey, 0, "%v", err)
	}

	requestCtx, cancel := context.WithTimeout(parent, c.requestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodPost, openAIChatEndpoint(base), bytes.NewReader(payload))
	if err != nil {
		return Response{StopReason: "error"}, providerErrorf(cfg.APIKey, 0, "build provider request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.applyCommonHeaders(httpReq)
	key := cfg.APIKey
	if key == "" {
		key = "not-needed"
	}
	httpReq.Header.Set("Authorization", "Bearer "+key)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		partial := Response{StopReason: "error"}
		if stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, partial); ok {
			return stopped, stopErr
		}
		return partial, providerErrorf(cfg.APIKey, 0, "provider request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{StopReason: "error"}, providerHTTPError(resp, cfg.APIKey)
	}
	return c.readOpenAIStream(parent, requestCtx, resp.Body, cfg.APIKey, onText)
}

type openAIChunk struct {
	Choices []openAIChoice  `json:"choices"`
	Usage   *openAIUsage    `json:"usage"`
	Error   json.RawMessage `json:"error"`
}

type openAIChoice struct {
	Delta        *openAIDelta `json:"delta"`
	FinishReason *string      `json:"finish_reason"`
	Usage        *openAIUsage `json:"usage"`
}

type openAIDelta struct {
	Content          *string               `json:"content"`
	ToolCalls        []openAIToolCallDelta `json:"tool_calls"`
	ReasoningContent *string               `json:"reasoning_content"`
	Reasoning        *string               `json:"reasoning"`
	ReasoningText    *string               `json:"reasoning_text"`
}

type openAIToolCallDelta struct {
	Index    *int                 `json:"index"`
	ID       string               `json:"id"`
	Type     string               `json:"type"`
	Function *openAIFunctionDelta `json:"function"`
}

type openAIFunctionDelta struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIPromptDetails struct {
	CachedTokens     *int `json:"cached_tokens"`
	CacheWriteTokens *int `json:"cache_write_tokens"`
}

type openAICompletionDetails struct {
	ReasoningTokens *int `json:"reasoning_tokens"`
}

type openAIUsage struct {
	PromptTokens            *int                     `json:"prompt_tokens"`
	CompletionTokens        *int                     `json:"completion_tokens"`
	PromptTokensDetails     *openAIPromptDetails     `json:"prompt_tokens_details"`
	PromptCacheHitTokens    *int                     `json:"prompt_cache_hit_tokens"`
	CachedTokens            *int                     `json:"cached_tokens"`
	CompletionTokensDetails *openAICompletionDetails `json:"completion_tokens_details"`
	ReasoningTokens         *int                     `json:"reasoning_tokens"`
}

func intValue(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func parseOpenAIUsage(raw *openAIUsage) Usage {
	if raw == nil {
		return Usage{}
	}
	prompt := intValue(raw.PromptTokens)
	completion := intValue(raw.CompletionTokens)
	cacheRead := intValue(raw.CachedTokens)
	if raw.PromptTokensDetails != nil && raw.PromptTokensDetails.CachedTokens != nil {
		cacheRead = *raw.PromptTokensDetails.CachedTokens
	} else if raw.PromptCacheHitTokens != nil {
		cacheRead = *raw.PromptCacheHitTokens
	}
	cacheWrite := 0
	if raw.PromptTokensDetails != nil {
		cacheWrite = intValue(raw.PromptTokensDetails.CacheWriteTokens)
	}
	reasoning := intValue(raw.ReasoningTokens)
	if raw.CompletionTokensDetails != nil && raw.CompletionTokensDetails.ReasoningTokens != nil {
		reasoning = *raw.CompletionTokensDetails.ReasoningTokens
	}
	input := max(0, prompt-cacheRead-cacheWrite)
	return Usage{
		InputTokens:      input,
		OutputTokens:     completion,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
		ReasoningTokens:  reasoning,
		TotalTokens:      input + completion + cacheRead + cacheWrite,
	}
}

type openAIToolCallBlock struct {
	id        string
	name      string
	arguments strings.Builder
}

func applyOpenAIToolCallDelta(delta openAIToolCallDelta, blocks *[]*openAIToolCallBlock, byIndex map[int]*openAIToolCallBlock, byID map[string]*openAIToolCallBlock) {
	var block *openAIToolCallBlock
	if delta.Index != nil {
		block = byIndex[*delta.Index]
	} else if delta.ID != "" {
		block = byID[delta.ID]
	} else if len(*blocks) > 0 {
		block = (*blocks)[len(*blocks)-1]
	}
	if block == nil {
		block = &openAIToolCallBlock{}
		*blocks = append(*blocks, block)
	}
	if delta.Index != nil {
		byIndex[*delta.Index] = block
	}
	if delta.ID != "" {
		if block.id == "" {
			block.id = delta.ID
		}
		byID[delta.ID] = block
	}
	if block.name == "" && delta.Function != nil && delta.Function.Name != "" {
		block.name = delta.Function.Name
	}
	if delta.Function != nil && delta.Function.Arguments != "" {
		block.arguments.WriteString(delta.Function.Arguments)
	}
}

func mapOpenAIFinishReason(reason string) (string, string) {
	switch reason {
	case "stop", "end":
		return "stop", ""
	case "length":
		return "length", ""
	case "tool_calls", "function_call":
		return "tool_use", ""
	case "content_filter":
		return "error", "Provider finish_reason: content_filter"
	case "network_error":
		return "error", "Provider finish_reason: network_error"
	default:
		return "error", "Provider finish_reason: " + reason
	}
}

func (c *Client) readOpenAIStream(parent, requestCtx context.Context, body io.Reader, apiKey string, onText func(string)) (Response, error) {
	var text strings.Builder
	var usage Usage
	blocks := make([]*openAIToolCallBlock, 0)
	byIndex := make(map[int]*openAIToolCallBlock)
	byID := make(map[string]*openAIToolCallBlock)
	hasFinish := false
	finishReason := ""

	partial := func() Response {
		return Response{Text: text.String(), Usage: usage}
	}
	fail := func(format string, args ...any) (Response, error) {
		resp := partial()
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, format, args...)
	}

	parser := newSSEParser(body)
	for {
		event, err := parser.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			resp := partial()
			resp.StopReason = "error"
			if stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, resp); ok {
				return stopped, stopErr
			}
			return fail("provider stream read failed: %v", err)
		}

		data := strings.TrimSpace(event.Data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}

		var chunk openAIChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			resp := partial()
			resp.StopReason = "error"
			if stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, resp); ok {
				return stopped, stopErr
			}
			return fail("malformed server-sent event JSON: %v", err)
		}
		if len(chunk.Error) > 0 && strings.TrimSpace(string(chunk.Error)) != "null" {
			return fail("provider returned error: %s", extractProviderErrorMessage(string(chunk.Error)))
		}
		if chunk.Usage != nil {
			usage = parseOpenAIUsage(chunk.Usage)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if chunk.Usage == nil && choice.Usage != nil {
			usage = parseOpenAIUsage(choice.Usage)
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			hasFinish = true
			finishReason = *choice.FinishReason
		}
		if choice.Delta == nil {
			continue
		}
		if choice.Delta.Content != nil && *choice.Delta.Content != "" {
			text.WriteString(*choice.Delta.Content)
			if onText != nil {
				onText(text.String())
			}
		}
		for _, delta := range choice.Delta.ToolCalls {
			applyOpenAIToolCallDelta(delta, &blocks, byIndex, byID)
		}
	}

	resp := partial()
	if stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, resp); ok {
		return stopped, stopErr
	}
	if !hasFinish {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "stream ended without finish_reason")
	}
	stopReason, finishErr := mapOpenAIFinishReason(finishReason)
	if finishErr != "" {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "%s", finishErr)
	}

	calls := make([]ToolCall, 0, len(blocks))
	for _, block := range blocks {
		args, argsErr := parseToolCallArguments(block.arguments.String())
		calls = append(calls, ToolCall{ID: block.id, Name: block.name, Arguments: args, ArgumentsError: argsErr})
	}
	if len(calls) > 0 {
		finalizeToolCallIDs(calls)
		resp.ToolCalls = calls
	}
	resp.StopReason = stopReason
	return resp, nil
}

// extractProviderErrorMessage pulls the most useful message out of a provider
// error payload, falling back to the raw payload text.
func extractProviderErrorMessage(data string) string {
	trimmed := strings.TrimSpace(data)
	if trimmed == "" {
		return "provider returned an empty error"
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err == nil {
		if object, ok := value.(map[string]any); ok {
			if msg, ok := object["message"].(string); ok && msg != "" {
				return msg
			}
			if nested, ok := object["error"].(map[string]any); ok {
				if msg, ok := nested["message"].(string); ok && msg != "" {
					return msg
				}
			}
			if nested, ok := object["error"].(string); ok && nested != "" {
				return nested
			}
		}
		if str, ok := value.(string); ok && str != "" {
			return str
		}
	}
	return trimmed
}
