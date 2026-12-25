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

func decodeRawJSON(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("json.RawMessage %q is not valid JSON: %v", raw, err)
	}
	return value
}

func TestStreamChatOpenAIToolCallsStreaming(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "data: {\"choices\":[{\"delta\":{\"content\":\"calling \"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_a\",\"type\":\"function\",\"function\":{\"name\":\"first\",\"arguments\":\"{\\\"a\\\":\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"call_b\",\"type\":\"function\",\"function\":{\"name\":\"second\",\"arguments\":\"\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"\",\"function\":{\"arguments\":\"{\\\"b\\\":[1,2]}\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
			"data: [DONE]\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}

	var callbacks []string
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, func(text string) {
		callbacks = append(callbacks, text)
	})
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	<-requests
	if resp.StopReason != "tool_use" {
		t.Errorf("StopReason = %q, want tool_use", resp.StopReason)
	}
	if resp.Text != "calling " {
		t.Errorf("Text = %q, want %q", resp.Text, "calling ")
	}
	if !reflect.DeepEqual(callbacks, []string{"calling "}) {
		t.Errorf("callbacks = %q, want [calling ]", callbacks)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("ToolCalls = %+v, want 2 calls", resp.ToolCalls)
	}
	first, second := resp.ToolCalls[0], resp.ToolCalls[1]
	if first.ID != "call_a" || first.Name != "first" {
		t.Errorf("first call = %+v", first)
	}
	if got := decodeRawJSON(t, first.Arguments); !reflect.DeepEqual(got, map[string]any{"a": float64(1)}) {
		t.Errorf("first arguments = %v, want {a:1}", got)
	}
	if second.ID != "call_b" || second.Name != "second" {
		t.Errorf("second call = %+v", second)
	}
	if got := decodeRawJSON(t, second.Arguments); !reflect.DeepEqual(got, map[string]any{"b": []any{float64(1), float64(2)}}) {
		t.Errorf("second arguments = %v, want {b:[1,2]}", got)
	}
}

func TestStreamChatOpenAIToolCallIDFallback(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"a\",\"arguments\":\"\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"dup\",\"function\":{\"name\":\"b\",\"arguments\":\"{}\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":2,\"id\":\"dup\",\"function\":{\"name\":\"c\",\"arguments\":\"{}\"}}]}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	<-requests
	if len(resp.ToolCalls) != 3 {
		t.Fatalf("ToolCalls = %+v, want 3", resp.ToolCalls)
	}
	seen := map[string]bool{}
	for _, call := range resp.ToolCalls {
		if call.ID == "" {
			t.Errorf("tool call %q has empty ID", call.Name)
		}
		if seen[call.ID] {
			t.Errorf("duplicate tool call ID %q", call.ID)
		}
		seen[call.ID] = true
		if got := decodeRawJSON(t, call.Arguments); !reflect.DeepEqual(got, map[string]any{}) {
			t.Errorf("call %q arguments = %v, want {}", call.Name, got)
		}
	}
}

func TestStreamChatOpenAIFinishReasonMapping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		finish   string
		wantStop string
		wantErr  string
	}{
		{finish: "stop", wantStop: "stop"},
		{finish: "end", wantStop: "stop"},
		{finish: "length", wantStop: "length"},
		{finish: "tool_calls", wantStop: "tool_use"},
		{finish: "function_call", wantStop: "tool_use"},
		{finish: "content_filter", wantStop: "error", wantErr: "content_filter"},
		{finish: "network_error", wantStop: "error", wantErr: "network_error"},
		{finish: "unexpected", wantStop: "error", wantErr: "unexpected"},
	}
	for _, tc := range cases {
		t.Run(tc.finish, func(t *testing.T) {
			t.Parallel()
			server, requests := sseServer(t, func(capturedRequest) string {
				return "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"" + tc.finish + "\"}]}\n\ndata: [DONE]\n\n"
			})
			client := providers.NewClient(providers.Options{})
			cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
			resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
			<-requests
			if resp.StopReason != tc.wantStop {
				t.Errorf("StopReason = %q, want %q", resp.StopReason, tc.wantStop)
			}
			if resp.Text != "x" {
				t.Errorf("Text = %q, want x", resp.Text)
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
			if !ok {
				t.Fatalf("err = %T, want *providers.ProviderError", err)
			}
			if pe.Status != 0 || !strings.Contains(pe.Message, tc.wantErr) {
				t.Errorf("ProviderError = %+v, want status 0 and message containing %q", pe, tc.wantErr)
			}
		})
	}
}

func TestStreamChatOpenAIMissingFinishReason(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "data: {\"choices\":[{\"delta\":{\"content\":\"truncated\"}}]}\n\ndata: [DONE]\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	<-requests
	if resp.StopReason != "error" || resp.Text != "truncated" {
		t.Errorf("resp = %+v, want StopReason error and partial Text", resp)
	}
	pe, ok := errAsProviderError(err)
	if !ok || !strings.Contains(pe.Message, "finish_reason") {
		t.Errorf("err = %v, want ProviderError mentioning finish_reason", err)
	}
}

func TestStreamChatOpenAISSEFraming(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "data: {\"choices\":\ndata: [{\"delta\":{\"content\":\"A\"}}]}\n\n" +
			": comment\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"B\"}}]}\r\r" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"C\"},\"finish_reason\":\"stop\"}]}"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	var callbacks []string
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, func(text string) {
		callbacks = append(callbacks, text)
	})
	<-requests
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	if resp.Text != "ABC" || resp.StopReason != "stop" {
		t.Errorf("resp = %+v, want Text ABC stop", resp)
	}
	if !reflect.DeepEqual(callbacks, []string{"A", "AB", "ABC"}) {
		t.Errorf("callbacks = %q", callbacks)
	}
}

func TestStreamChatOpenAIErrors(t *testing.T) {
	t.Parallel()

	t.Run("non-2xx redacts key", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusUnauthorized, `{"error":{"message":"bad key sk-super-secret"}}`)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "sk-super-secret", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok {
			t.Fatalf("err = %v, want *ProviderError", err)
		}
		if pe.Status != http.StatusUnauthorized {
			t.Errorf("Status = %d, want 401", pe.Status)
		}
		if !strings.Contains(pe.Message, "bad key") || !strings.Contains(pe.Message, "[REDACTED]") {
			t.Errorf("Message = %q, want body with redacted key", pe.Message)
		}
		if strings.Contains(pe.Message, "sk-super-secret") {
			t.Errorf("Message leaked API key: %q", pe.Message)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})

	t.Run("error chunk", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "data: {\"error\":{\"message\":\"boom from stream\"}}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "boom from stream") {
			t.Errorf("err = %v, want ProviderError containing boom from stream", err)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})

	t.Run("error event", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "event: error\ndata: {\"error\":{\"message\":\"stream broke\"}}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		_, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "stream broke") {
			t.Errorf("err = %v, want ProviderError containing stream broke", err)
		}
	})

	t.Run("malformed SSE JSON", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: {not-json}\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "malformed") {
			t.Errorf("err = %v, want malformed JSON ProviderError", err)
		}
		if resp.StopReason != "error" || resp.Text != "ok" {
			t.Errorf("resp = %+v, want error stop with partial text ok", resp)
		}
	})

	t.Run("malformed tool arguments", func(t *testing.T) {
		t.Parallel()
		server, requests := sseServer(t, func(capturedRequest) string {
			return "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"function\":{\"name\":\"f\",\"arguments\":\"{\\\"a\\\":\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n"
		})
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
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

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, io.ErrUnexpectedEOF
		})}})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "http://127.0.0.1:9", APIKey: "k", ModelID: "m"}
		resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "failed") {
			t.Errorf("err = %v, want wrapped network ProviderError", err)
		}
		if resp.StopReason != "error" {
			t.Errorf("StopReason = %q, want error", resp.StopReason)
		}
	})
}

func TestStreamChatOpenAICancellation(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	var once sync.Once
	var callbacks []string
	resp, err := client.StreamChat(ctx, cfg, providers.ChatRequest{}, func(text string) {
		callbacks = append(callbacks, text)
		once.Do(cancel)
	})
	if err != nil {
		t.Fatalf("StreamChat error = %v, want nil on cancellation", err)
	}
	if resp.StopReason != "aborted" || resp.Text != "partial" {
		t.Errorf("resp = %+v, want aborted with partial text", resp)
	}
	if !reflect.DeepEqual(callbacks, []string{"partial"}) {
		t.Errorf("callbacks = %q, want [partial]", callbacks)
	}
}

func TestStreamChatOpenAITimeout(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	client := providers.NewClient(providers.Options{RequestTimeout: 60 * time.Millisecond})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	pe, ok := errAsProviderError(err)
	if !ok {
		t.Fatalf("err = %v, want *ProviderError on timeout", err)
	}
	if !strings.Contains(pe.Message, "timed out") {
		t.Errorf("Message = %q, want timed out", pe.Message)
	}
	if resp.StopReason != "error" || resp.Text != "partial" {
		t.Errorf("resp = %+v, want error with partial text", resp)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestStreamChatOpenAIKnownHostMaxTokens(t *testing.T) {
	t.Parallel()
	var capturedBody []byte
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		capturedBody, _ = io.ReadAll(r.Body)
		body := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: transport}})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "https://api.deepseek.com", APIKey: "k", ModelID: "deepseek-chat"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{MaxTokens: 64}, nil)
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	if resp.Text != "ok" {
		t.Errorf("Text = %q, want ok", resp.Text)
	}
	var body map[string]any
	if err := json.Unmarshal(capturedBody, &body); err != nil {
		t.Fatalf("request body JSON: %v", err)
	}
	if body["max_tokens"] != float64(64) {
		t.Errorf("body.max_tokens = %v, want 64", body["max_tokens"])
	}
	if _, exists := body["max_completion_tokens"]; exists {
		t.Errorf("body.max_completion_tokens unexpectedly present")
	}
}
