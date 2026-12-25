package providers_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestStreamChatOpenAITextRequestAndUsage(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return ": keep-alive\r\n" +
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking...\"}}]}\r\n\r\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\r\n\r\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\r\n\r\n" +
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":4,\"prompt_tokens_details\":{\"cached_tokens\":2,\"cache_write_tokens\":1},\"completion_tokens_details\":{\"reasoning_tokens\":1}}}\r\n\r\n" +
			"data: [DONE]\r\n\r\n"
	})

	client := providers.NewClient(providers.Options{UserAgent: "learnharness/test"})
	cfg := providers.Config{
		Kind:    providers.KindOpenAICompatible,
		BaseURL: server.URL + "/v1/",
		APIKey:  "sk-secret-key",
		ModelID: "fallback-model",
	}
	req := providers.ChatRequest{
		Model:     "gpt-test",
		System:    "You are a teacher.",
		MaxTokens: 512,
		Messages: []providers.Message{
			{Role: "user", Text: "Hello"},
			{Role: "assistant", Text: "Calling tool", ToolCalls: []providers.ToolCall{{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)}}},
			{Role: "tool", ToolCallID: "call_1", ToolName: "lookup", Text: "result", IsError: true},
			{Role: "tool", ToolCallID: "call_2", Text: "   "},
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
	if captured.Method != "POST" || captured.Path != "/v1/chat/completions" {
		t.Errorf("request = %s %s, want POST /v1/chat/completions", captured.Method, captured.Path)
	}
	if got := captured.Header.Get("Authorization"); got != "Bearer sk-secret-key" {
		t.Errorf("Authorization = %q", got)
	}
	if got := captured.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := captured.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	if got := captured.Header.Get("User-Agent"); got != "learnharness/test" {
		t.Errorf("User-Agent = %q", got)
	}

	var body map[string]any
	if err := json.Unmarshal(captured.Body, &body); err != nil {
		t.Fatalf("request body is not JSON: %v\n%s", err, captured.Body)
	}
	if body["model"] != "gpt-test" {
		t.Errorf("body.model = %v, want gpt-test", body["model"])
	}
	if body["stream"] != true {
		t.Errorf("body.stream = %v, want true", body["stream"])
	}
	streamOptions, ok := body["stream_options"].(map[string]any)
	if !ok || streamOptions["include_usage"] != true {
		t.Errorf("body.stream_options = %v, want include_usage true", body["stream_options"])
	}
	if got, want := body["max_completion_tokens"], float64(512); got != want {
		t.Errorf("body.max_completion_tokens = %v, want %v", got, want)
	}
	if _, exists := body["max_tokens"]; exists {
		t.Errorf("body.max_tokens unexpectedly present: %v", body["max_tokens"])
	}
	if body["store"] != false {
		t.Errorf("body.store = %v, want false", body["store"])
	}

	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 5 {
		t.Fatalf("body.messages = %#v, want 5 messages", body["messages"])
	}
	system := messages[0].(map[string]any)
	if system["role"] != "system" || system["content"] != "You are a teacher." {
		t.Errorf("system message = %#v", system)
	}
	user := messages[1].(map[string]any)
	if user["role"] != "user" || user["content"] != "Hello" {
		t.Errorf("user message = %#v", user)
	}
	assistant := messages[2].(map[string]any)
	if assistant["role"] != "assistant" || assistant["content"] != "Calling tool" {
		t.Errorf("assistant message = %#v", assistant)
	}
	toolCalls := assistant["tool_calls"].([]any)
	tc := toolCalls[0].(map[string]any)
	if tc["id"] != "call_1" || tc["type"] != "function" {
		t.Errorf("tool call = %#v", tc)
	}
	fn := tc["function"].(map[string]any)
	if fn["name"] != "lookup" || fn["arguments"] != `{"q":"x"}` {
		t.Errorf("tool function = %#v", fn)
	}
	tool1 := messages[3].(map[string]any)
	if tool1["role"] != "tool" || tool1["tool_call_id"] != "call_1" || tool1["content"] != "result" {
		t.Errorf("tool message 1 = %#v", tool1)
	}
	tool2 := messages[4].(map[string]any)
	if tool2["content"] != "(no tool output)" {
		t.Errorf("empty tool message content = %#v, want placeholder", tool2["content"])
	}

	tools, ok := body["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("body.tools = %#v, want 1 tool", body["tools"])
	}
	toolSpec := tools[0].(map[string]any)
	if toolSpec["type"] != "function" {
		t.Errorf("tool type = %v", toolSpec["type"])
	}
	toolFn := toolSpec["function"].(map[string]any)
	if toolFn["name"] != "lookup" || toolFn["description"] != "Find facts" {
		t.Errorf("tool function = %#v", toolFn)
	}
	var gotParams, wantParams any
	encoded, _ := json.Marshal(toolFn["parameters"])
	_ = json.Unmarshal(encoded, &gotParams)
	_ = json.Unmarshal([]byte(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`), &wantParams)
	if !reflect.DeepEqual(gotParams, wantParams) {
		t.Errorf("tool parameters = %v, want %v", gotParams, wantParams)
	}

	if !slices.Equal(callbacks, []string{"Hel", "Hello"}) {
		t.Errorf("callbacks = %q, want [Hel Hello]", callbacks)
	}
	if resp.Text != "Hello" {
		t.Errorf("resp.Text = %q, want Hello", resp.Text)
	}
	if resp.StopReason != "stop" {
		t.Errorf("resp.StopReason = %q, want stop", resp.StopReason)
	}
	wantUsage := providers.Usage{
		InputTokens:      7,
		OutputTokens:     4,
		CacheReadTokens:  2,
		CacheWriteTokens: 1,
		ReasoningTokens:  1,
		TotalTokens:      14,
	}
	if resp.Usage != wantUsage {
		t.Errorf("resp.Usage = %+v, want %+v", resp.Usage, wantUsage)
	}
}
