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

const (
	anthropicVersion = "2023-06-01"
	defaultMaxTokens = 4096
)

type anthropicTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type anthropicToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error"`
}

type anthropicToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicRequestBody struct {
	Model     string               `json:"model"`
	MaxTokens int                  `json:"max_tokens"`
	Stream    bool                 `json:"stream"`
	System    []anthropicTextBlock `json:"system,omitempty"`
	Messages  []anthropicMessage   `json:"messages"`
	Tools     []anthropicToolSpec  `json:"tools,omitempty"`
}

// normalizeAnthropicID matches Anthropic's tool id alphabet and 64-character
// limit so tool_use and tool_result ids stay in sync.
func normalizeAnthropicID(id string) string {
	var out strings.Builder
	for _, r := range id {
		if out.Len() >= 64 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			out.WriteRune(r)
		} else {
			out.WriteByte('_')
		}
	}
	return out.String()
}

func buildAnthropicRequest(req ChatRequest, model string) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	body := anthropicRequestBody{
		Model:     model,
		MaxTokens: maxTokens,
		Stream:    true,
	}
	if req.System != "" {
		body.System = append(body.System, anthropicTextBlock{Type: "text", Text: req.System})
	}

	for i := 0; i < len(req.Messages); {
		msg := req.Messages[i]
		switch msg.Role {
		case "system":
			if msg.Text != "" {
				body.System = append(body.System, anthropicTextBlock{Type: "text", Text: msg.Text})
			}
			i++
		case "user":
			body.Messages = append(body.Messages, anthropicMessage{Role: "user", Content: userMessageText(msg.Text)})
			i++
		case "assistant":
			blocks := make([]any, 0, len(msg.ToolCalls)+1)
			if strings.TrimSpace(msg.Text) != "" {
				blocks = append(blocks, anthropicTextBlock{Type: "text", Text: msg.Text})
			}
			for _, call := range msg.ToolCalls {
				input, err := argumentsObject(call.Arguments, fmt.Sprintf("tool call %q arguments", call.Name))
				if err != nil {
					return nil, err
				}
				blocks = append(blocks, anthropicToolUseBlock{
					Type:  "tool_use",
					ID:    normalizeAnthropicID(call.ID),
					Name:  call.Name,
					Input: input,
				})
			}
			if len(blocks) > 0 {
				body.Messages = append(body.Messages, anthropicMessage{Role: "assistant", Content: blocks})
			}
			i++
		case "tool":
			blocks := make([]any, 0)
			for i < len(req.Messages) && req.Messages[i].Role == "tool" {
				toolMsg := req.Messages[i]
				blocks = append(blocks, anthropicToolResultBlock{
					Type:      "tool_result",
					ToolUseID: normalizeAnthropicID(toolMsg.ToolCallID),
					Content:   toolMsg.Text,
					IsError:   toolMsg.IsError,
				})
				i++
			}
			body.Messages = append(body.Messages, anthropicMessage{Role: "user", Content: blocks})
		default:
			return nil, fmt.Errorf("unsupported message role %q", msg.Role)
		}
	}

	if len(req.Tools) > 0 {
		body.Tools = make([]anthropicToolSpec, 0, len(req.Tools))
		for _, tool := range req.Tools {
			schema, err := schemaObject(tool.Parameters, fmt.Sprintf("tool %q parameters", tool.Name))
			if err != nil {
				return nil, err
			}
			body.Tools = append(body.Tools, anthropicToolSpec{
				Name:        tool.Name,
				Description: tool.Description,
				InputSchema: schema,
			})
		}
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode provider request: %w", err)
	}
	return encoded, nil
}

func (c *Client) streamAnthropicChat(parent context.Context, base, model string, cfg Config, req ChatRequest, onText func(string)) (Response, error) {
	payload, err := buildAnthropicRequest(req, model)
	if err != nil {
		return Response{StopReason: "error"}, providerErrorf(cfg.APIKey, 0, "%v", err)
	}

	requestCtx, cancel := context.WithTimeout(parent, c.requestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodPost, anthropicMessagesEndpoint(base), bytes.NewReader(payload))
	if err != nil {
		return Response{StopReason: "error"}, providerErrorf(cfg.APIKey, 0, "build provider request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	c.applyCommonHeaders(httpReq)
	httpReq.Header.Set("x-api-key", cfg.APIKey)
	httpReq.Header.Set("anthropic-version", anthropicVersion)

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
	return c.readAnthropicStream(parent, requestCtx, resp.Body, cfg.APIKey, onText)
}

type anthropicStreamEnvelope struct {
	Type         string                  `json:"type"`
	Index        *int                    `json:"index"`
	Message      *anthropicStreamMessage `json:"message"`
	ContentBlock *anthropicContentBlock  `json:"content_block"`
	Delta        *anthropicDelta         `json:"delta"`
	Usage        *anthropicUsage         `json:"usage"`
}

type anthropicStreamMessage struct {
	ID    string          `json:"id"`
	Model string          `json:"model"`
	Usage *anthropicUsage `json:"usage"`
}

type anthropicContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type anthropicStopDetails struct {
	Explanation string `json:"explanation"`
}

type anthropicDelta struct {
	Type        string                `json:"type"`
	Text        string                `json:"text"`
	Thinking    string                `json:"thinking"`
	PartialJSON string                `json:"partial_json"`
	Signature   string                `json:"signature"`
	StopReason  string                `json:"stop_reason"`
	StopDetails *anthropicStopDetails `json:"stop_details"`
}

type anthropicOutputDetails struct {
	ThinkingTokens *int `json:"thinking_tokens"`
}

type anthropicUsage struct {
	InputTokens              *int                    `json:"input_tokens"`
	OutputTokens             *int                    `json:"output_tokens"`
	CacheReadInputTokens     *int                    `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int                    `json:"cache_creation_input_tokens"`
	OutputTokensDetails      *anthropicOutputDetails `json:"output_tokens_details"`
}

func applyAnthropicUsage(raw *anthropicUsage, usage *Usage) {
	if raw == nil {
		return
	}
	if raw.InputTokens != nil {
		usage.InputTokens = *raw.InputTokens
	}
	if raw.OutputTokens != nil {
		usage.OutputTokens = *raw.OutputTokens
	}
	if raw.CacheReadInputTokens != nil {
		usage.CacheReadTokens = *raw.CacheReadInputTokens
	}
	if raw.CacheCreationInputTokens != nil {
		usage.CacheWriteTokens = *raw.CacheCreationInputTokens
	}
	if raw.OutputTokensDetails != nil && raw.OutputTokensDetails.ThinkingTokens != nil {
		usage.ReasoningTokens = *raw.OutputTokensDetails.ThinkingTokens
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens + usage.CacheReadTokens + usage.CacheWriteTokens
}

func isAnthropicStreamEvent(name string) bool {
	switch name {
	case "message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop":
		return true
	default:
		return false
	}
}

func mapAnthropicStopReason(reason string, details *anthropicStopDetails) (string, string) {
	switch reason {
	case "end_turn", "stop_sequence", "pause_turn":
		return "stop", ""
	case "max_tokens":
		return "length", ""
	case "tool_use":
		return "tool_use", ""
	case "refusal":
		if details != nil && strings.TrimSpace(details.Explanation) != "" {
			return "error", details.Explanation
		}
		return "error", "The model refused to complete the request"
	case "sensitive":
		return "error", "Provider stopped with: sensitive"
	default:
		return "error", "Unhandled stop reason: " + reason
	}
}

type anthropicToolState struct {
	id           string
	name         string
	initialInput json.RawMessage
	rawArgs      strings.Builder
	sawDelta     bool
	finalized    bool
	args         json.RawMessage
	argsErr      string
}

func finalizeAnthropicTool(tool *anthropicToolState) {
	if tool.finalized {
		return
	}
	tool.finalized = true
	raw := ""
	if tool.sawDelta {
		raw = tool.rawArgs.String()
	} else if len(tool.initialInput) > 0 && strings.TrimSpace(string(tool.initialInput)) != "null" {
		raw = string(tool.initialInput)
	}
	tool.args, tool.argsErr = parseToolCallArguments(raw)
}

type anthropicBlock struct {
	kind string // "text", "thinking", "tool"
	text string
	tool *anthropicToolState
}

func (c *Client) readAnthropicStream(parent, requestCtx context.Context, body io.Reader, apiKey string, onText func(string)) (Response, error) {
	var blocks []*anthropicBlock
	openBlocks := make(map[int]*anthropicBlock)
	var usage Usage
	sawStart := false
	sawStop := false
	hasStopReason := false
	stopReason := ""
	stopErrMsg := ""

	accumulated := func() string {
		var out strings.Builder
		for _, block := range blocks {
			if block.kind == "text" {
				out.WriteString(block.text)
			}
		}
		return out.String()
	}
	fail := func(format string, args ...any) (Response, error) {
		return Response{Text: accumulated(), StopReason: "error", Usage: usage}, providerErrorf(apiKey, 0, format, args...)
	}
	// stopEarly classifies reads that fail because the caller or timeout
	// cancelled the request context.
	stopEarly := func() (Response, error, bool) {
		partial := Response{Text: accumulated(), StopReason: "error", Usage: usage}
		stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, partial)
		return stopped, stopErr, ok
	}

	parser := newSSEParser(body)
	for {
		event, err := parser.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if stopped, stopErr, ok := stopEarly(); ok {
				return stopped, stopErr
			}
			return fail("provider stream read failed: %v", err)
		}
		if event.Event == "error" {
			return fail("provider stream error: %s", extractProviderErrorMessage(event.Data))
		}
		if !isAnthropicStreamEvent(event.Event) {
			continue
		}

		var envelope anthropicStreamEnvelope
		if err := json.Unmarshal([]byte(event.Data), &envelope); err != nil {
			return fail("Could not parse Anthropic SSE event %s: %v", event.Event, err)
		}
		eventType := envelope.Type
		if eventType == "" {
			eventType = event.Event
		}

		switch eventType {
		case "message_start":
			sawStart = true
			if envelope.Message != nil {
				applyAnthropicUsage(envelope.Message.Usage, &usage)
			}
		case "content_block_start":
			if envelope.ContentBlock == nil {
				return fail("Malformed Anthropic SSE event content_block_start: missing content_block")
			}
			index := 0
			if envelope.Index != nil {
				index = *envelope.Index
			}
			block := envelope.ContentBlock
			switch block.Type {
			case "fallback":
				if len(blocks) > 0 {
					return fail("Anthropic performed an unsupported mid-output model fallback")
				}
			case "text":
				entry := &anthropicBlock{kind: "text", text: block.Text}
				blocks = append(blocks, entry)
				openBlocks[index] = entry
				if block.Text != "" && onText != nil {
					onText(accumulated())
				}
			case "thinking", "redacted_thinking":
				entry := &anthropicBlock{kind: "thinking", text: block.Thinking}
				blocks = append(blocks, entry)
				openBlocks[index] = entry
			case "tool_use":
				entry := &anthropicBlock{
					kind: "tool",
					tool: &anthropicToolState{
						id:           block.ID,
						name:         block.Name,
						initialInput: block.Input,
					},
				}
				blocks = append(blocks, entry)
				openBlocks[index] = entry
			}
		case "content_block_delta":
			index := 0
			if envelope.Index != nil {
				index = *envelope.Index
			}
			entry := openBlocks[index]
			if entry == nil || envelope.Delta == nil {
				continue
			}
			delta := envelope.Delta
			switch delta.Type {
			case "text_delta":
				if entry.kind == "text" && delta.Text != "" {
					entry.text += delta.Text
					if onText != nil {
						onText(accumulated())
					}
				}
			case "thinking_delta", "signature_delta":
				// Reasoning is tracked by the provider but not exposed as text.
			case "input_json_delta":
				if entry.kind == "tool" && entry.tool != nil && delta.PartialJSON != "" {
					entry.tool.rawArgs.WriteString(delta.PartialJSON)
					entry.tool.sawDelta = true
				}
			}
		case "content_block_stop":
			index := 0
			if envelope.Index != nil {
				index = *envelope.Index
			}
			entry := openBlocks[index]
			delete(openBlocks, index)
			if entry != nil && entry.kind == "tool" && entry.tool != nil {
				finalizeAnthropicTool(entry.tool)
			}
		case "message_delta":
			if envelope.Delta != nil {
				if envelope.Delta.StopReason != "" {
					hasStopReason = true
					stopReason, stopErrMsg = mapAnthropicStopReason(envelope.Delta.StopReason, envelope.Delta.StopDetails)
				}
			}
			if envelope.Usage != nil {
				applyAnthropicUsage(envelope.Usage, &usage)
			}
		case "message_stop":
			sawStop = true
		}
	}

	resp := Response{Text: accumulated(), Usage: usage}
	if stopped, stopErr, ok := contextStop(parent, requestCtx, c.requestTimeout, resp); ok {
		return stopped, stopErr
	}
	if !sawStart {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "Anthropic stream ended before message_start")
	}
	if !sawStop {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "Anthropic stream ended before message_stop")
	}
	if !hasStopReason {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "Anthropic stream ended without a stop reason")
	}
	if stopErrMsg != "" {
		resp.StopReason = "error"
		return resp, providerErrorf(apiKey, 0, "%s", stopErrMsg)
	}

	calls := make([]ToolCall, 0)
	for _, block := range blocks {
		if block.kind != "tool" || block.tool == nil {
			continue
		}
		finalizeAnthropicTool(block.tool)
		calls = append(calls, ToolCall{
			ID:             block.tool.id,
			Name:           block.tool.name,
			Arguments:      block.tool.args,
			ArgumentsError: block.tool.argsErr,
		})
	}
	if len(calls) > 0 {
		finalizeToolCallIDs(calls)
		resp.ToolCalls = calls
	}
	resp.StopReason = stopReason
	return resp, nil
}
