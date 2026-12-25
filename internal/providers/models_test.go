package providers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestListModelsOpenAI(t *testing.T) {
	t.Parallel()
	server, requests := staticServer(t, http.StatusOK, `{"object":"list","data":[{"id":"gpt-b"},{"id":"gpt-a"},{"id":"gpt-c","name":"Gamma"}]}`)
	client := providers.NewClient(providers.Options{UserAgent: "learnharness/test"})
	cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL + "/v1/", APIKey: "sk-list-key"}

	models, err := client.ListModels(t.Context(), cfg)
	if err != nil {
		t.Fatalf("ListModels error = %v", err)
	}
	captured := <-requests
	if captured.Method != http.MethodGet || captured.Path != "/v1/models" {
		t.Errorf("request = %s %s, want GET /v1/models", captured.Method, captured.Path)
	}
	if got := captured.Header.Get("Authorization"); got != "Bearer sk-list-key" {
		t.Errorf("Authorization = %q", got)
	}
	if got := captured.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	if got := captured.Header.Get("User-Agent"); got != "learnharness/test" {
		t.Errorf("User-Agent = %q", got)
	}
	want := []providers.ModelInfo{
		{ID: "gpt-a", Name: "gpt-a"},
		{ID: "gpt-b", Name: "gpt-b"},
		{ID: "gpt-c", Name: "Gamma"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Errorf("models = %+v, want %+v", models, want)
	}
}

func TestListModelsAnthropic(t *testing.T) {
	t.Parallel()
	const response = `{"data":[{"type":"model","id":"claude-b","display_name":"Claude B"},{"type":"model","id":"claude-a","display_name":"Claude A"},{"type":"model","id":"claude-c"}],"has_more":false}`
	cases := []struct {
		name     string
		baseURL  func(serverURL string) string
		wantPath string
	}{
		{name: "bare host appends v1", baseURL: func(s string) string { return s }, wantPath: "/v1/models"},
		{name: "base ending in v1 avoids double v1", baseURL: func(s string) string { return s + "/v1/" }, wantPath: "/v1/models"},
		{name: "path prefix gets v1", baseURL: func(s string) string { return s + "/anthropic" }, wantPath: "/anthropic/v1/models"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server, requests := staticServer(t, http.StatusOK, response)
			client := providers.NewClient(providers.Options{})
			cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: tc.baseURL(server.URL), APIKey: "sk-ant-list"}
			models, err := client.ListModels(t.Context(), cfg)
			if err != nil {
				t.Fatalf("ListModels error = %v", err)
			}
			captured := <-requests
			if captured.Method != http.MethodGet || captured.Path != tc.wantPath {
				t.Errorf("request = %s %s, want GET %s", captured.Method, captured.Path, tc.wantPath)
			}
			if got := captured.Header.Get("x-api-key"); got != "sk-ant-list" {
				t.Errorf("x-api-key = %q", got)
			}
			if got := captured.Header.Get("anthropic-version"); got != "2023-06-01" {
				t.Errorf("anthropic-version = %q", got)
			}
			want := []providers.ModelInfo{
				{ID: "claude-a", Name: "Claude A"},
				{ID: "claude-b", Name: "Claude B"},
				{ID: "claude-c", Name: "claude-c"},
			}
			if !reflect.DeepEqual(models, want) {
				t.Errorf("models = %+v, want %+v", models, want)
			}
		})
	}
}

func TestListModelsAcceptedShapes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want []providers.ModelInfo
	}{
		{
			name: "data array",
			body: `{"data":[{"id":"m1"},{"id":"m2","display_name":"Model Two"}]}`,
			want: []providers.ModelInfo{{ID: "m1", Name: "m1"}, {ID: "m2", Name: "Model Two"}},
		},
		{
			name: "models array",
			body: `{"models":[{"id":"m2"},{"id":"m1"}]}`,
			want: []providers.ModelInfo{{ID: "m1", Name: "m1"}, {ID: "m2", Name: "m2"}},
		},
		{
			name: "bare array of strings",
			body: `["m2","m1"]`,
			want: []providers.ModelInfo{{ID: "m1", Name: "m1"}, {ID: "m2", Name: "m2"}},
		},
		{
			name: "empty data",
			body: `{"data":[]}`,
			want: []providers.ModelInfo{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server, requests := staticServer(t, http.StatusOK, tc.body)
			client := providers.NewClient(providers.Options{})
			cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k"}
			models, err := client.ListModels(t.Context(), cfg)
			if err != nil {
				t.Fatalf("ListModels error = %v", err)
			}
			<-requests
			if !reflect.DeepEqual(models, tc.want) {
				t.Errorf("models = %+v, want %+v", models, tc.want)
			}
		})
	}
}

func TestListModelsFailures(t *testing.T) {
	t.Parallel()

	t.Run("non-2xx redacts key", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusForbidden, `{"error":{"message":"denied for sk-list-secret"}}`)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "sk-list-secret"}
		models, err := client.ListModels(t.Context(), cfg)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok {
			t.Fatalf("err = %v, want *ProviderError", err)
		}
		if pe.Status != http.StatusForbidden {
			t.Errorf("Status = %d, want 403", pe.Status)
		}
		if strings.Contains(pe.Message, "sk-list-secret") || !strings.Contains(pe.Message, "[REDACTED]") {
			t.Errorf("Message = %q, want redacted key", pe.Message)
		}
		if models != nil {
			t.Errorf("models = %+v, want nil on error", models)
		}
	})

	t.Run("redirect rejected", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://example.invalid/models", http.StatusFound)
		}))
		t.Cleanup(server.Close)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		pe, ok := errAsProviderError(err)
		if !ok || pe.Status != http.StatusFound || !strings.Contains(pe.Message, "redirect") {
			t.Errorf("err = %v, want redirect ProviderError", err)
		}
	})

	t.Run("malformed JSON", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusOK, `{"data":[`)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindAnthropic, BaseURL: server.URL, APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "model list") {
			t.Errorf("err = %v, want malformed model list error", err)
		}
	})

	t.Run("unrecognized shape", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusOK, `{"unexpected":true}`)
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "model list") {
			t.Errorf("err = %v, want model list shape error", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(server.Close)
		client := providers.NewClient(providers.Options{RequestTimeout: 60 * time.Millisecond})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "timed out") {
			t.Errorf("err = %v, want timeout ProviderError", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		client := providers.NewClient(providers.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, io.ErrUnexpectedEOF
		})}})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: "http://127.0.0.1:9", APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "failed") {
			t.Errorf("err = %v, want network ProviderError", err)
		}
	})

	t.Run("body too large", func(t *testing.T) {
		t.Parallel()
		server, requests := staticServer(t, http.StatusOK, strings.Repeat(" ", 8<<20+16))
		client := providers.NewClient(providers.Options{})
		cfg := providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: server.URL, APIKey: "k"}
		_, err := client.ListModels(t.Context(), cfg)
		<-requests
		pe, ok := errAsProviderError(err)
		if !ok || !strings.Contains(pe.Message, "large") && !strings.Contains(pe.Message, "exceeded") {
			t.Errorf("err = %v, want oversized body error", err)
		}
	})
}
