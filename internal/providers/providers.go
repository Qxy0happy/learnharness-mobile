// Package providers implements streaming model clients for the two v1
// provider protocols: OpenAI-compatible Chat Completions and Anthropic
// Messages. It depends only on the standard library so it builds and tests on
// the host and on Android without Wails or Android bindings.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// Kind selects the provider wire protocol.
type Kind string

const (
	// KindOpenAICompatible speaks OpenAI Chat Completions (`{base}/chat/completions`).
	KindOpenAICompatible Kind = "openai-compatible"
	// KindAnthropic speaks Anthropic Messages (`{base}/v1/messages`).
	KindAnthropic Kind = "anthropic"
)

// Default request timeout matches the desktop provider clients (10 minutes).
const defaultRequestTimeout = 10 * time.Minute

// Discovery/model-list requests are capped at 15 seconds like the desktop
// custom-endpoint discovery.
const discoveryTimeout = 15 * time.Second

const (
	maxErrorBodyBytes = 64 << 10
	maxErrorTextRunes = 4000
	maxModelListBytes = 8 << 20
	maxModelEntries   = 10_000
)

// Message is one model-facing message in a ChatRequest.
type Message struct {
	Role       string // "user" | "assistant" | "tool"
	Text       string
	ToolCalls  []ToolCall // assistant
	ToolCallID string     // tool
	ToolName   string     // tool
	IsError    bool
}

// ToolCall is a model tool invocation. Arguments is always a JSON object.
type ToolCall struct {
	ID             string
	Name           string
	Arguments      json.RawMessage
	ArgumentsError string
}

// userMessageText keeps attachment-only learner turns visible to providers
// that reject empty user content.
func userMessageText(text string) string {
	if strings.TrimSpace(text) == "" {
		return "(see attached session files)"
	}
	return text
}

// parseToolCallArguments parses a finished streamed tool-call argument text.
// Invalid or non-object arguments become an empty object plus the desktop
// argumentsError description so the engine can return a correctable error
// tool result instead of failing the Turn.
func parseToolCallArguments(raw string) (json.RawMessage, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}"), ""
	}
	args, err := argumentsObject(json.RawMessage(trimmed), "tool call arguments")
	if err != nil {
		return json.RawMessage("{}"), err.Error() + "\n\nReceived arguments:\n" + raw
	}
	return args, ""
}

// ToolSpec describes one tool the model may call. Parameters is a JSON Schema
// object.
type ToolSpec struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ChatRequest is one streaming chat completion request.
type ChatRequest struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolSpec
	MaxTokens int
}

// Usage is token usage reported by the provider.
type Usage struct {
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	ReasoningTokens  int
	TotalTokens      int
}

// Response is the result of StreamChat. StopReason is one of "stop",
// "tool_use", "length", "error", or "aborted". Text is the full accumulated
// assistant text.
type Response struct {
	Text       string
	ToolCalls  []ToolCall
	StopReason string
	Usage      Usage
}

// ModelInfo is one model advertised by ListModels.
type ModelInfo struct {
	ID   string
	Name string
}

// ProviderError is a provider failure. Status is the HTTP status when the
// provider answered an HTTP request, or 0 for validation, transport, timeout,
// and stream errors. Message never contains the API key.
type ProviderError struct {
	Status  int
	Message string
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "provider error"
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Status != 0 {
		return fmt.Sprintf("provider error: HTTP %d", e.Status)
	}
	return "provider error"
}

// Config is the provider configuration for one request.
type Config struct {
	Kind    Kind
	BaseURL string
	APIKey  string
	ModelID string
}

// Options configures a Client.
type Options struct {
	HTTPClient     *http.Client
	RequestTimeout time.Duration
	UserAgent      string
}

// Client issues provider requests. It is safe for concurrent use.
type Client struct {
	httpClient     *http.Client
	requestTimeout time.Duration
	userAgent      string
}

// NewClient builds a provider client. Nil HTTPClient uses http.DefaultClient;
// a non-positive RequestTimeout defaults to 10 minutes.
func NewClient(opts Options) *Client {
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	timeout := opts.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	return &Client{
		httpClient:     httpClient,
		requestTimeout: timeout,
		userAgent:      opts.UserAgent,
	}
}

// DefaultBaseURL returns the standard endpoint for a provider kind.
func DefaultBaseURL(kind Kind) string {
	return domain.DefaultBaseURL(string(kind))
}

// NormalizeBaseURL canonicalizes a configured base URL: empty selects the
// provider default, trailing slashes are removed, and only absolute http(s)
// URLs without credentials, query, or fragment are accepted. Error messages
// never echo the raw URL.
func NormalizeBaseURL(kind Kind, raw string) (string, error) {
	switch kind {
	case KindOpenAICompatible, KindAnthropic:
	default:
		return "", &ProviderError{Message: fmt.Sprintf("unsupported provider kind: %s", kind)}
	}
	if strings.TrimSpace(raw) == "" {
		return DefaultBaseURL(kind), nil
	}
	normalized, err := domain.NormalizeBaseURL(string(kind), raw)
	if err != nil {
		return "", &ProviderError{Message: err.Error()}
	}
	return normalized, nil
}

func openAIChatEndpoint(base string) string {
	return base + "/chat/completions"
}

func openAIModelsEndpoint(base string) string {
	return base + "/models"
}

func anthropicMessagesEndpoint(base string) string {
	if strings.HasSuffix(base, "/v1") {
		return base + "/messages"
	}
	return base + "/v1/messages"
}

func anthropicModelsEndpoint(base string) string {
	if strings.HasSuffix(base, "/v1") {
		return base + "/models"
	}
	return base + "/v1/models"
}

// redact removes API key occurrences from provider-controlled text before it
// reaches an error message. Matching requires non-alphanumeric boundaries so
// short test keys do not corrupt ordinary words.
func redact(apiKey, text string) string {
	if apiKey == "" {
		return text
	}
	if len(apiKey) >= 8 {
		return strings.ReplaceAll(text, apiKey, "[REDACTED]")
	}
	var out strings.Builder
	for {
		idx := strings.Index(text, apiKey)
		if idx < 0 {
			out.WriteString(text)
			return out.String()
		}
		end := idx + len(apiKey)
		leftOK := idx == 0 || !isASCIIAlnum(text[idx-1])
		rightOK := end == len(text) || !isASCIIAlnum(text[end])
		out.WriteString(text[:idx])
		if leftOK && rightOK {
			out.WriteString("[REDACTED]")
		} else {
			out.WriteString(apiKey)
		}
		text = text[end:]
	}
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func providerErrorf(apiKey string, status int, format string, args ...any) *ProviderError {
	return &ProviderError{Status: status, Message: redact(apiKey, fmt.Sprintf(format, args...))}
}

func truncateErrorText(text string) string {
	runes := []rune(text)
	if len(runes) <= maxErrorTextRunes {
		return text
	}
	return string(runes[:maxErrorTextRunes])
}

func defaultParametersSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

// argumentsObject validates that raw is a JSON object and returns it trimmed.
// Empty arguments mean an empty object.
func argumentsObject(raw json.RawMessage, subject string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return json.RawMessage("{}"), nil
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		return nil, fmt.Errorf("%s are not valid JSON: %w", subject, err)
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, fmt.Errorf("%s must be a JSON object", subject)
	}
	return json.RawMessage(trimmed), nil
}

func schemaObject(raw json.RawMessage, subject string) (json.RawMessage, error) {
	if strings.TrimSpace(string(raw)) == "" {
		return defaultParametersSchema(), nil
	}
	return argumentsObject(raw, subject)
}

// finalizeToolCallIDs guarantees every returned tool call has a non-empty
// unique ID, generating deterministic fallbacks when the provider omits or
// repeats one.
func finalizeToolCallIDs(calls []ToolCall) {
	used := make(map[string]bool, len(calls))
	for i := range calls {
		id := strings.TrimSpace(calls[i].ID)
		if id == "" {
			for n := i + 1; ; n++ {
				candidate := fmt.Sprintf("call_%d", n)
				if !used[candidate] {
					id = candidate
					break
				}
			}
		} else if used[id] {
			base := id
			for n := 2; ; n++ {
				candidate := fmt.Sprintf("%s_%d", base, n)
				if !used[candidate] {
					id = candidate
					break
				}
			}
		}
		used[id] = true
		calls[i].ID = id
	}
}

// contextStop classifies context termination. It reports whether the request
// stopped early and the response/error to return for it.
func contextStop(parent, requestCtx context.Context, timeout time.Duration, partial Response) (Response, error, bool) {
	if errors.Is(parent.Err(), context.Canceled) {
		partial.StopReason = "aborted"
		return partial, nil, true
	}
	if errors.Is(parent.Err(), context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		partial.StopReason = "error"
		return partial, &ProviderError{Message: fmt.Sprintf("provider request timed out after %s", timeout)}, true
	}
	return partial, nil, false
}

func (c *Client) applyCommonHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
}

func (c *Client) discoveryTimeoutValue() time.Duration {
	if c.requestTimeout < discoveryTimeout {
		return c.requestTimeout
	}
	return discoveryTimeout
}

func readBoundedBody(r io.Reader, limit int64) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return string(data), err
	}
	if int64(len(data)) > limit {
		return string(data[:limit]), nil
	}
	return string(data), nil
}
