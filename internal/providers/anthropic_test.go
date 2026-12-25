package providers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestStreamChatAnthropicRequestAndStream(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "event: message_start\n" +
			"data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-test\",\"usage\":{\"input_tokens\":10,\"output_tokens\":0,\"cache_read_input_tokens\":2,\"cache_creation_input_tokens\":3}}}\n\n" +
			"event: ping\ndata: not-json\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" there\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\",\"signature\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hmm\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"lookup\",\"input\":{}}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"x\\\"}\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":2}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":5,\"output_tokens_details\":{\"thinking_tokens\":2}}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	})

	client := providers.NewClient(providers.Options{UserAgent: "learnharness/test"})
	cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "sk-ant-secret", ModelID: "fallback"}
	req := providers.ChatRequest{
		Model:     "claude-test",
		System:    "You are a teacher.",
		MaxTokens: 1024,
		Messages: []providers.Message{
			{Role: "user", Text: "Hello"},
			{Role: "assistant", Text: "Calling", ToolCalls: []providers.ToolCall{{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)}}},
			{Role: "tool", ToolCallID: "call_1", Text: "result one"},
			{Role: "tool", ToolCallID: "call_2", Text: "result two", IsError: true},
			{Role: "user", Text: "follow up"},
		},
		Tools: []providers.ToolSpec{{
			Name:        "lookup",
			Description: "Find facts",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
		}},
	}

	var callbacks []string
	resp, err := client.StreamChat(t.Context(), cfg, req, func(text string) {
		callbacks = append(callbacks, text)
	})
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}

	captured := <-requests
	if captured.Method != "POST" || captured.Path != "/v1/messages" {
		t.Errorf("request = %s %s, want POST /v1/messages", captured.Method, captured.Path)
	}
	if got := captured.Header.Get("x-api-key"); got != "sk-ant-secret" {
		t.Errorf("x-api-key = %q", got)
	}
	if got := captured.Header.Get("anthropic-version"); got != "2023-06-01" {
		t.Errorf("anthropic-version = %q", got)
	}
	if got := captured.Header.Get("content-type"); got != "application/json" {
		t.Errorf("content-type = %q", got)
	}
	if got := captured.Header.Get("accept"); got != "application/json" {
		t.Errorf("accept = %q", got)
	}
	if got := captured.Header.Get("user-agent"); got != "learnharness/test" {
		t.Errorf("user-agent = %q", got)
	}

	var body map[string]any
	if err := json.Unmarshal(captured.Body, &body); err != nil {
		t.Fatalf("request body is not JSON: %v\n%s", err, captured.Body)
	}
	if body["model"] != "claude-test" {
		t.Errorf("body.model = %v", body["model"])
	}
	if body["max_tokens"] != float64(1024) {
		t.Errorf("body.max_tokens = %v, want 1024", body["max_tokens"])
	}
	if body["stream"] != true {
		t.Errorf("body.stream = %v", body["stream"])
	}
	system, ok := body["system"].([]any)
	if !ok || len(system) != 1 {
		t.Fatalf("body.system = %#v, want one text block", body["system"])
	}
	sysBlock := system[0].(map[string]any)
	if sysBlock["type"] != "text" || sysBlock["text"] != "You are a teacher." {
		t.Errorf("system block = %#v", sysBlock)
	}

	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 4 {
		t.Fatalf("body.messages = %#v, want 4 messages", body["messages"])
	}
	userMsg := messages[0].(map[string]any)
	if userMsg["role"] != "user" || userMsg["content"] != "Hello" {
		t.Errorf("user message = %#v", userMsg)
	}
	assistantMsg := messages[1].(map[string]any)
	if assistantMsg["role"] != "assistant" {
		t.Errorf("assistant role = %v", assistantMsg["role"])
	}
	assistantBlocks := assistantMsg["content"].([]any)
	if len(assistantBlocks) != 2 {
		t.Fatalf("assistant blocks = %#v, want text + tool_use", assistantBlocks)
	}
	textBlock := assistantBlocks[0].(map[string]any)
	if textBlock["type"] != "text" || textBlock["text"] != "Calling" {
		t.Errorf("assistant text block = %#v", textBlock)
	}
	toolUse := assistantBlocks[1].(map[string]any)
	if toolUse["type"] != "tool_use" || toolUse["id"] != "call_1" || toolUse["name"] != "lookup" {
		t.Errorf("tool_use block = %#v", toolUse)
	}
	var inputGot, inputWant any
	encodedInput, _ := json.Marshal(toolUse["input"])
	_ = json.Unmarshal(encodedInput, &inputGot)
	_ = json.Unmarshal([]byte(`{"q":"x"}`), &inputWant)
	if !reflect.DeepEqual(inputGot, inputWant) {
		t.Errorf("tool_use input = %v, want %v", inputGot, inputWant)
	}

	toolResultsMsg := messages[2].(map[string]any)
	if toolResultsMsg["role"] != "user" {
		t.Errorf("tool results role = %v, want user", toolResultsMsg["role"])
	}
	resultBlocks := toolResultsMsg["content"].([]any)
	if len(resultBlocks) != 2 {
		t.Fatalf("tool result blocks = %#v, want 2 grouped blocks", resultBlocks)
	}
	firstResult := resultBlocks[0].(map[string]any)
	if firstResult["type"] != "tool_result" || firstResult["tool_use_id"] != "call_1" || firstResult["content"] != "result one" || firstResult["is_error"] != false {
		t.Errorf("first tool result = %#v", firstResult)
	}
	secondResult := resultBlocks[1].(map[string]any)
	if secondResult["tool_use_id"] != "call_2" || secondResult["content"] != "result two" || secondResult["is_error"] != true {
		t.Errorf("second tool result = %#v", secondResult)
	}
	followUp := messages[3].(map[string]any)
	if followUp["role"] != "user" || followUp["content"] != "follow up" {
		t.Errorf("follow up message = %#v", followUp)
	}

	tools, ok := body["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("body.tools = %#v, want 1 tool", body["tools"])
	}
	toolSpec := tools[0].(map[string]any)
	if toolSpec["name"] != "lookup" || toolSpec["description"] != "Find facts" {
		t.Errorf("tool spec = %#v", toolSpec)
	}
	var schemaGot, schemaWant any
	encodedSchema, _ := json.Marshal(toolSpec["input_schema"])
	_ = json.Unmarshal(encodedSchema, &schemaGot)
	_ = json.Unmarshal([]byte(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`), &schemaWant)
	if !reflect.DeepEqual(schemaGot, schemaWant) {
		t.Errorf("input_schema = %v, want %v", schemaGot, schemaWant)
	}

	if !reflect.DeepEqual(callbacks, []string{"Hi", "Hi there"}) {
		t.Errorf("callbacks = %q, want [Hi Hi there]", callbacks)
	}
	if resp.Text != "Hi there" {
		t.Errorf("resp.Text = %q, want Hi there", resp.Text)
	}
	if resp.StopReason != "tool_use" {
		t.Errorf("resp.StopReason = %q, want tool_use", resp.StopReason)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %+v, want 1", resp.ToolCalls)
	}
	call := resp.ToolCalls[0]
	if call.ID != "toolu_1" || call.Name != "lookup" {
		t.Errorf("tool call = %+v", call)
	}
	if got := decodeRawJSON(t, call.Arguments); !reflect.DeepEqual(got, map[string]any{"q": "x"}) {
		t.Errorf("tool call arguments = %v, want {q:x}", got)
	}
	wantUsage := providers.Usage{
		InputTokens:      10,
		OutputTokens:     5,
		CacheReadTokens:  2,
		CacheWriteTokens: 3,
		ReasoningTokens:  2,
		TotalTokens:      20,
	}
	if resp.Usage != wantUsage {
		t.Errorf("resp.Usage = %+v, want %+v", resp.Usage, wantUsage)
	}
}

func TestStreamChatAnthropicV1BaseAndInitialInput(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_a\",\"name\":\"solve\",\"input\":{\"q\":\"hi\"}}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL + "/v1/", APIKey: "k", ModelID: "claude-fallback"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	captured := <-requests
	if captured.Path != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages (no double /v1)", captured.Path)
	}
	var body map[string]any
	if err := json.Unmarshal(captured.Body, &body); err != nil {
		t.Fatalf("request body JSON: %v", err)
	}
	if body["model"] != "claude-fallback" {
		t.Errorf("model = %v, want fallback from config", body["model"])
	}
	if body["max_tokens"] != float64(4096) {
		t.Errorf("max_tokens = %v, want default 4096", body["max_tokens"])
	}
	if _, exists := body["system"]; exists {
		t.Errorf("system unexpectedly present: %v", body["system"])
	}
	if len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) == "" {
		t.Fatalf("ToolCalls = %+v, want one with initial input", resp.ToolCalls)
	}
	if got := decodeRawJSON(t, resp.ToolCalls[0].Arguments); !reflect.DeepEqual(got, map[string]any{"q": "hi"}) {
		t.Errorf("arguments = %v, want {q:hi}", got)
	}
}

func TestStreamChatAnthropicStopReasonMapping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		stopBody string // JSON for message_delta event, or "" to omit stop_reason
		wantStop string
		wantErr  string
	}{
		{name: "end_turn", stopBody: `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, wantStop: "stop"},
		{name: "stop_sequence", stopBody: `{"type":"message_delta","delta":{"stop_reason":"stop_sequence"}}`, wantStop: "stop"},
		{name: "pause_turn", stopBody: `{"type":"message_delta","delta":{"stop_reason":"pause_turn"}}`, wantStop: "stop"},
		{name: "max_tokens", stopBody: `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, wantStop: "length"},
		{name: "tool_use", stopBody: `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, wantStop: "tool_use"},
		{name: "refusal", stopBody: `{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"explanation":"policy refused"}}}`, wantStop: "error", wantErr: "policy refused"},
		{name: "refusal default", stopBody: `{"type":"message_delta","delta":{"stop_reason":"refusal"}}`, wantStop: "error", wantErr: "refused"},
		{name: "sensitive", stopBody: `{"type":"message_delta","delta":{"stop_reason":"sensitive"}}`, wantStop: "error", wantErr: "sensitive"},
		{name: "unknown", stopBody: `{"type":"message_delta","delta":{"stop_reason":"weird"}}`, wantStop: "error", wantErr: "weird"},
		{name: "missing stop reason", stopBody: `{"type":"message_delta","delta":{}}`, wantStop: "error", wantErr: "stop reason"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server, requests := sseServer(t, func(capturedRequest) string {
				return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
					"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
					"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n" +
					"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
					"event: message_delta\ndata: " + tc.stopBody + "\n\n" +
					"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
			})
			client := providers.NewClient(providers.Options{})
			cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
			resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
			<-requests
			if resp.StopReason != tc.wantStop {
				t.Errorf("StopReason = %q, want %q", resp.StopReason, tc.wantStop)
			}
			if resp.Text != "partial" {
				t.Errorf("Text = %q, want partial", resp.Text)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("err = nil, want ProviderError containing %q", tc.wantErr)
			}
			pe, ok := errAsProviderError(err)
			if !ok || !strings.Contains(pe.Message, tc.wantErr) {
				t.Errorf("err = %v, want ProviderError containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestStreamChatAnthropicIncompleteStreams(t *testing.T) {
	t.Parallel()
	t.Run("missing message_stop", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "message_stop") {
			t.Errorf("err = %v, want message_stop error", err)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})

	t.Run("missing message_start", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		_, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "message_start") {
			t.Errorf("err = %v, want message_start error", err)
		}
	})
}

func TestStreamChatAnthropicErrors(t *testing.T) {
	t.Parallel()

	t.Run("non-2xx redacts key", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusInternalServerError, `{"error":{"message":"server saw sk-ant-super-secret"}}`)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "sk-ant-super-secret", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || pe.Status != http.StatusInternalServerError {
			t.Fatalf("err = %v, want ProviderError status 500", err)
		}
		if strings.Contains(pe.Message, "sk-ant-super-secret") || !strings.Contains(pe.Message, "[REDACTED]") {
			t.Errorf("Message = %q, want redacted", pe.Message)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})

	t.Run("error event", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		_, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "Overloaded") {
			t.Errorf("err = %v, want ProviderError containing Overloaded", err)
		}
	})

	t.Run("malformed event JSON", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: message_start\ndata: {oops\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "parse") {
			t.Errorf("err = %v, want SSE parse error", err)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})

	t.Run("malformed tool arguments", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t1\",\"name\":\"f\",\"input\":{}}}\n\n" +
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\":\"}}\n\n" +
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		if err != nil {
			t.Fatalf("malformed tool arguments should not fail the stream: %v", err)
		}
		if resp.StopReason != "tool_use" || len(resp.ToolCalls) != 1 {
			t.Fatalf("resp = %+v, want tool_use with one tool call", resp)
		}
		if resp.ToolCalls[0].ArgumentsError == "" || string(resp.ToolCalls[0].Arguments) != "{}" {
			t.Fatalf("tool call = %+v, want {} plus argumentsError", resp.ToolCalls[0])
		}
	})
}

func TestStreamChatAnthropicCancellation(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	var once sync.Once
	var callbacks []string
	resp, err := client.StreamChat(ctx, cfg, providers.ChatRequest{}, func(text string) {
		callbacks = append(callbacks, text)
		once.Do(cancel)
	})
	if err != nil {
		t.Fatalf("StreamChat error = %v, want nil", err)
	}
	if resp.StopReason != "aborted" || resp.Text != "partial" {
		t.Errorf("resp = %+v, want aborted partial", resp)
	}
	if !reflect.DeepEqual(callbacks, []string{"partial"}) {
		t.Errorf("callbacks = %q", callbacks)
	}
}

func TestStreamChatAnthropicTimeout(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	client := providers.NewClient(providers.Options{RequestTimeout: 60 * time.Millisecond})
	cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	pe, ok := errAsProviderError(err)
	if !ok || !strings.Contains(pe.Message, "timed out") {
		t.Fatalf("err = %v, want timeout ProviderError", err)
	}
	if resp.StopReason != "error" {
		t.Errorf("StopReason = %q, want error", resp.StopReason)
	}
}

func TestStreamChatAnthropicSendsEmptyUserPlaceholder(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"claude-test\",\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{
		Messages: []providers.Message{{Role: "user", Text: "   "}},
	}, nil)
	captured := <-requests
	if err != nil || resp.StopReason != "stop" {
		t.Fatalf("StreamChat = %+v, %v; want stop", resp, err)
	}
	var body map[string]any
	if err := json.Unmarshal(captured.Body, &body); err != nil {
		t.Fatalf("request body JSON: %v", err)
	}
	messages, _ := body["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %#v, want one user message", body["messages"])
	}
	user, _ := messages[0].(map[string]any)
	if user["role"] != "user" || user["content"] != "(see attached session files)" {
		t.Fatalf("user message = %#v", user)
	}
}
