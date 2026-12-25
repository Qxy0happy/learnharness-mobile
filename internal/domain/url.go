package domain

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// NormalizeBaseURL validates and normalizes a provider base URL for the
// settings document. An empty value is allowed and stored as empty (use the
// provider default). Trailing slashes are removed; only http(s) URLs without
// credentials, query strings or fragments are accepted.
func NormalizeBaseURL(provider, raw string) (string, error) {
	if !IsSupportedProvider(provider) {
		return "", errors.New("choose a supported provider: openai-compatible or anthropic")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", errors.New("base URL cannot contain whitespace")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !parsed.IsAbs() || parsed.Opaque != "" {
		return "", errors.New("base URL must be a valid http:// or https:// address")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("base URL must start with http:// or https://")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("base URL must include a host")
	}
	if parsed.User != nil {
		return "", errors.New("base URL cannot include a username or password")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", errors.New("base URL cannot include a query string or fragment")
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	}
	path := strings.TrimRight(parsed.EscapedPath(), "/")
	return scheme + "://" + hostPort + path, nil
}

// EffectiveBaseURL returns the URL a provider client should use: the stored
// override when valid, otherwise the provider default.
func EffectiveBaseURL(provider, stored string) string {
	if strings.TrimSpace(stored) != "" {
		return strings.TrimRight(stored, "/")
	}
	return DefaultBaseURL(provider)
}
