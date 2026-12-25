package providers_test

import (
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestDefaultBaseURL(t *testing.T) {
	t.Parallel()
	cases := map[providers.Kind]string{
		providers.KindOpenAICompatible: "https://api.openai.com/v1",
		providers.KindAnthropic:        "https://api.anthropic.com",
	}
	for kind, want := range cases {
		if got := providers.DefaultBaseURL(kind); got != want {
			t.Errorf("DefaultBaseURL(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name string
		kind providers.Kind
		raw  string
		want string
	}{
		{name: "empty openai uses default", kind: providers.KindOpenAICompatible, raw: "", want: "https://api.openai.com/v1"},
		{name: "empty anthropic uses default", kind: providers.KindAnthropic, raw: "   ", want: "https://api.anthropic.com"},
		{name: "trims trailing slashes and host case", kind: providers.KindOpenAICompatible, raw: "  https://Example.COM/v1///  ", want: "https://example.com/v1"},
		{name: "keeps loopback port and path", kind: providers.KindOpenAICompatible, raw: "http://127.0.0.1:11434/v1/", want: "http://127.0.0.1:11434/v1"},
		{name: "drops default https port", kind: providers.KindAnthropic, raw: "https://example.com:443/prefix/", want: "https://example.com/prefix"},
		{name: "bare host anthropic", kind: providers.KindAnthropic, raw: "https://api.anthropic.com/", want: "https://api.anthropic.com"},
		{name: "http path without trailing slash", kind: providers.KindOpenAICompatible, raw: "http://localhost:8080/v1/chat", want: "http://localhost:8080/v1/chat"},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := providers.NormalizeBaseURL(tc.kind, tc.raw)
			if err != nil {
				t.Fatalf("NormalizeBaseURL(%q, %q) error = %v", tc.kind, tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeBaseURL(%q, %q) = %q, want %q", tc.kind, tc.raw, got, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		kind providers.Kind
		raw  string
	}{
		{name: "unsupported scheme", kind: providers.KindOpenAICompatible, raw: "ftp://example.com/v1"},
		{name: "not absolute", kind: providers.KindAnthropic, raw: "example.com/v1"},
		{name: "scheme relative", kind: providers.KindAnthropic, raw: "//example.com/v1"},
		{name: "credentials", kind: providers.KindOpenAICompatible, raw: "https://user:pass@example.com/v1"},
		{name: "query", kind: providers.KindOpenAICompatible, raw: "https://example.com/v1?key=secret"},
		{name: "empty query marker", kind: providers.KindOpenAICompatible, raw: "https://example.com/v1?"},
		{name: "fragment", kind: providers.KindAnthropic, raw: "https://example.com/v1#frag"},
		{name: "unknown kind", kind: providers.Kind("other"), raw: "https://example.com"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := providers.NormalizeBaseURL(tc.kind, tc.raw)
			if err == nil {
				t.Fatalf("NormalizeBaseURL(%q, %q) = %q, nil; want error", tc.kind, tc.raw, got)
			}
			if pe, ok := errAsProviderError(err); ok {
				if pe.Message == "" {
					t.Error("ProviderError.Message is empty")
				}
				if pe.Status != 0 {
					t.Errorf("ProviderError.Status = %d, want 0", pe.Status)
				}
			}
		})
	}
}
