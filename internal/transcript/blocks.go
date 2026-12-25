package transcript

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

const (
	assistantStatusComplete    = "complete"
	assistantStatusFailed      = "failed"
	assistantStatusCancelled   = "cancelled"
	assistantStatusInterrupted = "interrupted"
)

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// decodeContentBlocks preserves the positional index of every element so tool
// calls decoded by decodeContentBlocks align with agent.ToolCallsOfMessage.
func decodeContentBlocks(raw json.RawMessage) []contentBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) == nil {
			return []contentBlock{{Type: "text", Text: text}}
		}
		return nil
	}
	if trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil
	}
	out := make([]contentBlock, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 {
			out = append(out, contentBlock{})
			continue
		}
		if it[0] == '"' {
			var text string
			if json.Unmarshal(it, &text) == nil {
				out = append(out, contentBlock{Type: "text", Text: text})
			} else {
				out = append(out, contentBlock{})
			}
			continue
		}
		var block contentBlock
		_ = json.Unmarshal(it, &block)
		out = append(out, block)
	}
	return out
}

type assistantTextBlock struct {
	index int
	text  string
}

func assistantTextBlocks(blocks []contentBlock) []assistantTextBlock {
	out := make([]assistantTextBlock, 0, len(blocks))
	for i, block := range blocks {
		if block.Type != "text" || strings.TrimSpace(block.Text) == "" {
			continue
		}
		out = append(out, assistantTextBlock{index: i, text: block.Text})
	}
	return out
}

func userText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) == nil {
			return text
		}
		return ""
	}
	blocks := decodeContentBlocks(raw)
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts, "\n")
}

func markerText(m domain.LhMessage) string {
	trimmed := bytes.TrimSpace(m.Content)
	if len(trimmed) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(trimmed, &text) == nil {
		return text
	}
	return strings.TrimSpace(string(trimmed))
}

func markerDetailsMap(m domain.LhMessage) map[string]any {
	trimmed := bytes.TrimSpace(m.Details)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var details map[string]any
	if json.Unmarshal(trimmed, &details) != nil {
		return nil
	}
	return details
}

func markerStringDetail(m domain.LhMessage, key string) string {
	details := markerDetailsMap(m)
	if details == nil {
		return ""
	}
	if value, ok := details[key].(string); ok {
		return value
	}
	return ""
}

func stringArgument(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if value, ok := args[key].(string); ok {
		return value
	}
	return ""
}

func assistantStatus(m domain.LhMessage) string {
	switch m.StopReason {
	case "error":
		if strings.EqualFold(strings.TrimSpace(m.ErrorMessage), "interrupted") {
			return assistantStatusInterrupted
		}
		return assistantStatusFailed
	case "aborted":
		return assistantStatusCancelled
	case "interrupted":
		return assistantStatusInterrupted
	default:
		return assistantStatusComplete
	}
}

var errorRedactions = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)sk-[a-z0-9_-]{8,}`), "[redacted]"},
	{regexp.MustCompile(`(?i)bearer\s+[a-z0-9._~+/=-]+`), "Bearer [redacted]"},
	{regexp.MustCompile(`(?i)(api[_-]?key\s*[=:]\s*)[^\s,;]+`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)(x-api-key\s*[:=]\s*)[^\s,;]+`), "${1}[redacted]"},
}

func sanitizeErrorMessage(raw string) string {
	message := strings.TrimSpace(raw)
	if message == "" {
		return ""
	}
	for _, redaction := range errorRedactions {
		message = redaction.pattern.ReplaceAllString(message, redaction.replacement)
	}
	return strings.TrimSpace(message)
}

func assistantErrorFor(m domain.LhMessage, status string) *domain.AppError {
	if status == "" || status == assistantStatusComplete {
		return nil
	}
	message := sanitizeErrorMessage(m.ErrorMessage)
	switch status {
	case assistantStatusCancelled:
		if message == "" {
			message = "The response was stopped before it finished."
		}
		return &domain.AppError{Code: domain.CodeCancelled, Message: message}
	case assistantStatusInterrupted:
		if message == "" || strings.EqualFold(message, "interrupted") {
			message = "The app was interrupted before the turn finished. Retry to try again."
		}
		return &domain.AppError{Code: domain.CodeError, Message: message}
	default:
		code := domain.CodeProviderError
		lower := strings.ToLower(message)
		if strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out") {
			code = domain.CodeProviderTimeout
		}
		if message == "" {
			message = "The model request failed. Retry to try again."
		}
		return &domain.AppError{Code: code, Message: message}
	}
}

func assistantStreamingText(m domain.LhMessage) string {
	blocks := decodeContentBlocks(m.Content)
	var builder strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			builder.WriteString(block.Text)
		}
	}
	return builder.String()
}
