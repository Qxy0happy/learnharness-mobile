package providers_test

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestDefaultProviderEndpoints(t *testing.T) {
	t.Parallel()

	newTransport := func(t *testing.T, responseBody string) (roundTripFunc, *http.Request, *[]byte) {
		t.Helper()
		var captured *http.Request
		var body []byte
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			captured = r.Clone(r.Context())
			if r.Body != nil {
				body, _ = io.ReadAll(r.Body)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(responseBody)),
				Request:    r,
			}, nil
		})
		return transport, captured, &body
	}

	t.Run("openai stream", func(t *testing.T) {
		t.Parallel()
		transport, _, _ := newTransport(t, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		// Capture inside the transport after the request is executed.
		var gotURL string
		var gotAuth string
		inner := transport
		client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotURL = r.URL.String()
			gotAuth = r.Header.Get("Authorization")
			return inner(r)
		})}})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, APIKey: "sk-default-key"}
		if _, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{Model: "gpt-x"}, nil); err != nil {
			t.Fatalf("StreamChat error = %v", err)
		}
		if gotURL != "https://api.openai.com/v1/chat/completions" {
			t.Errorf("URL = %q, want default OpenAI chat endpoint", gotURL)
		}
		if gotAuth != "Bearer sk-default-key" {
			t.Errorf("Authorization = %q", gotAuth)
		}
	})

	t.Run("anthropic stream", func(t *testing.T) {
		t.Parallel()
		body := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		inner, _, _ := newTransport(t, body)
		var gotURL, gotKey, gotVersion string
		client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotURL = r.URL.String()
			gotKey = r.Header.Get("x-api-key")
			gotVersion = r.Header.Get("anthropic-version")
			return inner(r)
		})}})
		cfg := providers.Config{Kind: providers.KindAnthropic, APIKey: "sk-ant-default", ModelID: "claude-x"}
		if _, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil); err != nil {
			t.Fatalf("StreamChat error = %v", err)
		}
		if gotURL != "https://api.anthropic.com/v1/messages" {
			t.Errorf("URL = %q, want default Anthropic messages endpoint", gotURL)
		}
		if gotKey != "sk-ant-default" || gotVersion != "2023-06-01" {
			t.Errorf("headers = x-api-key %q, anthropic-version %q", gotKey, gotVersion)
		}
	})

	t.Run("model list defaults", func(t *testing.T) {
		t.Parallel()
		var gotURL string
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotURL = r.URL.String()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":[{"id":"m"}]}`)),
				Request:    r,
			}, nil
		})
		client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: transport}})
		if _, err := client.ListModels(t.Context(), providers.Config{Kind: providers.KindOpenAICompatible, APIKey: "k"}); err != nil {
			t.Fatalf("OpenAI ListModels error = %v", err)
		}
		if gotURL != "https://api.openai.com/v1/models" {
			t.Errorf("OpenAI ListModels URL = %q", gotURL)
		}
		if _, err := client.ListModels(t.Context(), providers.Config{Kind: providers.KindAnthropic, APIKey: "k"}); err != nil {
			t.Fatalf("Anthropic ListModels error = %v", err)
		}
		if gotURL != "https://api.anthropic.com/v1/models" {
			t.Errorf("Anthropic ListModels URL = %q", gotURL)
		}
	})
}

func TestStreamChatValidationErrors(t *testing.T) {
	t.Parallel()
	client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("HTTP request must not be sent for invalid requests")
		return nil, io.ErrUnexpectedEOF
	})}})

	cases := []struct {
		name string
		cfg  providers.Config
		req  providers.ChatRequest
		want string
	}{
		{
			name: "invalid base URL",
			cfg:  providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "ftp://example.com", APIKey: "k"},
			req:  providers.ChatRequest{Model: "m"},
			want: "base URL",
		},
		{
			name: "missing model",
			cfg:  providers.Config{Kind: providers.KindAnthropic, APIKey: "k"},
			want: "model",
		},
		{
			name: "unsupported role openai",
			cfg:  providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "https://example.com", APIKey: "k"},
			req:  providers.ChatRequest{Model: "m", Messages: []providers.Message{{Role: "bogus", Text: "x"}}},
			want: "role",
		},
		{
			name: "unsupported role anthropic",
			cfg:  providers.Config{Kind: providers.KindAnthropic, BaseURL: "https://example.com", APIKey: "k"},
			req:  providers.ChatRequest{Model: "m", Messages: []providers.Message{{Role: "bogus", Text: "x"}}},
			want: "role",
		},
		{
			name: "tool argument not an object",
			cfg:  providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "https://example.com", APIKey: "k"},
			req:  providers.ChatRequest{Model: "m", Tools: []providers.ToolSpec{{Name: "t", Parameters: []byte(`[1,2]`)}}},
			want: "JSON object",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp, err := client.StreamChat(t.Context(), tc.cfg, tc.req, nil)
			pe, ok := errAsProviderError(err)
			if !ok {
				t.Fatalf("err = %v, want *ProviderError", err)
			}
			if !strings.Contains(pe.Message, tc.want) {
				t.Errorf("Message = %q, want containing %q", pe.Message, tc.want)
			}
			if resp.StopReason != "error" {
				t.Errorf("StopReason = %q, want error", resp.StopReason)
			}
		})
	}
}

func TestStreamChatOpenAIUsageFallback(t *testing.T) {
	t.Parallel()
	server, requests := sseServer(t, func(capturedRequest) string {
		return "data: {\"choices\":[{\"delta\":{\"content\":\"a\"},\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":2,\"prompt_cache_hit_tokens\":3}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	})
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k", ModelID: "m"}
	resp, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	if err != nil {
		t.Fatalf("StreamChat error = %v", err)
	}
	<-requests
	want := providers.Usage{
		InputTokens:     6,
		OutputTokens:    2,
		CacheReadTokens: 3,
		TotalTokens:     11,
	}
	if !reflect.DeepEqual(resp.Usage, want) {
		t.Errorf("Usage = %+v, want %+v", resp.Usage, want)
	}
}

func TestStreamChatOpenAIErrorRedactsEmbeddedKey(t *testing.T) {
	t.Parallel()
	const apiKey = "sk-super-secret"
	server, requests := staticServer(t, http.StatusBadRequest, `{"error":{"message":"rejected prefix`+apiKey+`suffix"}}`)
	client := providers.NewClient(providers.Options{})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: apiKey, ModelID: "m"}
	_, err := client.StreamChat(t.Context(), cfg, providers.ChatRequest{}, nil)
	<-requests
	pe, ok := errAsProviderError(err)
	if !ok {
		t.Fatalf("err = %v, want *ProviderError", err)
	}
	if strings.Contains(pe.Message, apiKey) {
		t.Errorf("Message leaked key: %q", pe.Message)
	}
	if !strings.Contains(pe.Message, "[REDACTED]") {
		t.Errorf("Message = %q, want redaction marker", pe.Message)
	}
}
