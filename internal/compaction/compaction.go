// Package compaction owns the context-fitting mechanic: token estimation
// anchored on provider-reported usage, cutoff selection, marker creation and
// the verbatim summary prompt. It is pure Go and depends only on domain and
// the pure context projection.
package compaction

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	lhcontext "github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

const (
	// KeepRecentTokens is the retained verbatim tail budget.
	KeepRecentTokens = 20_000
	// CompactionReserveTokens is the context-window reserve (kept for parity;
	// v1 has no model catalog window adjustment).
	CompactionReserveTokens = 16_384
	// DefaultCompactionThresholdTokens is the fixed v1 trigger threshold.
	DefaultCompactionThresholdTokens = 150_000
	// SummaryToolResultTruncate is the tool-result character cap in the
	// summarizer input.
	SummaryToolResultTruncate = 2_000
	// EstimatedImageChars is the per-image character allowance.
	EstimatedImageChars = 4_800
	// CompactedHistoryHeader prefixes every compaction marker's content.
	CompactedHistoryHeader = "[SESSION HISTORY COMPACTED] The transcript before this point was summarized to fit the context window; the summary below replaces it. Everything after this message is the verbatim recent transcript."
)

// Usage is the subset of provider usage needed for context estimation.
type Usage struct {
	TotalTokens int `json:"totalTokens"`
	Input       int `json:"input"`
	Output      int `json:"output"`
	CacheRead   int `json:"cacheRead"`
	CacheWrite  int `json:"cacheWrite"`
}

// ParseUsage decodes a raw usage object, returning the zero Usage when absent
// or malformed.
func ParseUsage(raw json.RawMessage) Usage {
	var usage Usage
	if len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, &usage)
	}
	return usage
}

// CalculateContextTokens mirrors the desktop usage bucket law: totalTokens
// wins when non-zero, otherwise input + output + cacheRead + cacheWrite.
func CalculateContextTokens(usage Usage) int {
	if usage.TotalTokens != 0 {
		return usage.TotalTokens
	}
	return usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

type rawBlock struct {
	Type              string          `json:"type"`
	Text              string          `json:"text"`
	Thinking          string          `json:"thinking"`
	ThinkingSignature string          `json:"thinkingSignature"`
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Arguments         json.RawMessage `json:"arguments"`
}

func rawBlocks(raw json.RawMessage) []rawBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil
	}
	blocks := make([]rawBlock, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 || it[0] != '{' {
			continue
		}
		var block rawBlock
		if err := json.Unmarshal(it, &block); err != nil {
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks
}

func compactJSON(raw json.RawMessage, fallback string) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fallback
	}
	var b bytes.Buffer
	if err := json.Compact(&b, trimmed); err != nil {
		return string(trimmed)
	}
	return b.String()
}

func argumentsForEstimate(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "{}"
	}
	return compactJSON(trimmed, "{}")
}

func argumentsForSummary(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "undefined"
	}
	return compactJSON(trimmed, "undefined")
}

func textCharsOfContent(raw json.RawMessage) int {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return utf16Len(text)
		}
		return 0
	}
	if trimmed[0] != '[' {
		return 0
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return 0
	}
	chars := 0
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 {
			continue
		}
		if it[0] == '"' {
			var text string
			if err := json.Unmarshal(it, &text); err == nil {
				chars += utf16Len(text)
			}
			continue
		}
		var block rawBlock
		if err := json.Unmarshal(it, &block); err != nil {
			continue
		}
		switch block.Type {
		case "image":
			chars += EstimatedImageChars
		case "text":
			chars += utf16Len(block.Text)
		}
	}
	return chars
}

func estimateMessageTokens(message domain.LhMessage) int {
	chars := 0
	if message.Role == domain.RoleAssistant {
		for _, block := range rawBlocks(message.Content) {
			switch block.Type {
			case "text":
				chars += utf16Len(block.Text)
			case "thinking":
				chars += utf16Len(block.Thinking)
			case "toolCall":
				chars += utf16Len(block.Name) + utf16Len(argumentsForEstimate(block.Arguments))
			}
		}
	} else {
		chars += textCharsOfContent(message.Content)
	}
	return (chars + 3) / 4
}

// EstimateMessageTokens estimates a single message from its wire-visible text
// only; ids, usage and other scaffolding are never JSON-stringified.
func EstimateMessageTokens(message domain.LhMessage) int {
	return estimateMessageTokens(message)
}

// EstimateTokens sums EstimateMessageTokens over messages.
func EstimateTokens(messages []domain.LhMessage) int {
	total := 0
	for _, m := range messages {
		total += estimateMessageTokens(m)
	}
	return total
}

// LastAssistantUsageIndex returns the newest assistant message carrying valid
// provider-reported usage. It skips aborted/error and zero-usage assistants
// and stops at the newest compaction marker. -1 means no anchor.
func LastAssistantUsageIndex(messages []domain.LhMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == domain.RoleCustom && m.CustomType == domain.MarkerCompaction {
			return -1
		}
		if m.Role != domain.RoleAssistant {
			continue
		}
		if m.StopReason == "aborted" || m.StopReason == "error" || m.StopReason == "interrupted" {
			continue
		}
		if CalculateContextTokens(ParseUsage(m.Usage)) == 0 {
			continue
		}
		return i
	}
	return -1
}

// ContextTokenEstimate is the usage-anchored context estimate.
type ContextTokenEstimate struct {
	Tokens         int
	UsageTokens    int
	TrailingTokens int
	LastUsageIndex int // -1 when no usage anchor exists
}

// EstimateContextTokens anchors on the newest valid assistant usage and
// chars/4-estimates only the messages appended after it. Without an anchor it
// estimates every message.
func EstimateContextTokens(messages []domain.LhMessage) ContextTokenEstimate {
	anchor := LastAssistantUsageIndex(messages)
	if anchor < 0 {
		trailing := EstimateTokens(messages)
		return ContextTokenEstimate{Tokens: trailing, TrailingTokens: trailing, LastUsageIndex: -1}
	}
	usageTokens := CalculateContextTokens(ParseUsage(messages[anchor].Usage))
	trailing := 0
	for i := anchor + 1; i < len(messages); i++ {
		trailing += estimateMessageTokens(messages[i])
	}
	return ContextTokenEstimate{
		Tokens:         usageTokens + trailing,
		UsageTokens:    usageTokens,
		TrailingTokens: trailing,
		LastUsageIndex: anchor,
	}
}

// SystemPromptTokens estimates the composed system prompt at chars/4.
func SystemPromptTokens(systemPromptText string) int {
	return (utf16Len(systemPromptText) + 3) / 4
}

func estimateWireMessageTokens(message lhcontext.WireMessage) int {
	chars := 0
	if message.Role == domain.RoleAssistant {
		for _, block := range message.Content {
			switch block.Type {
			case "text":
				chars += utf16Len(block.Text)
			case "thinking":
				chars += utf16Len(block.Thinking)
			case "toolCall":
				chars += utf16Len(block.Name) + utf16Len(argumentsForEstimate(block.Arguments))
			}
		}
	} else {
		for _, block := range message.Content {
			switch block.Type {
			case "text":
				chars += utf16Len(block.Text)
			case "image":
				chars += EstimatedImageChars
			}
		}
	}
	return (chars + 3) / 4
}

func estimateWireTokens(messages []lhcontext.WireMessage) int {
	total := 0
	for _, m := range messages {
		total += estimateWireMessageTokens(m)
	}
	return total
}

// ProjectedContextTokens estimates what the next request would carry. An
// anchored record returns the usage anchor plus trailing estimates; an
// unanchored record estimates the flattened/cut projection plus the system
// prompt.
func ProjectedContextTokens(messages []domain.LhMessage, systemPromptTokens int) int {
	est := EstimateContextTokens(messages)
	if est.LastUsageIndex >= 0 {
		return est.Tokens
	}
	return estimateWireTokens(lhcontext.ToModelMessages(messages)) + systemPromptTokens
}

func isFailedAssistant(message domain.LhMessage) bool {
	return message.Role == domain.RoleAssistant && (message.StopReason == "error" || message.StopReason == "aborted" || message.StopReason == "interrupted")
}

func markerContent(m domain.LhMessage) (string, bool) {
	trimmed := bytes.TrimSpace(m.Content)
	if len(trimmed) == 0 {
		return "", true
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err != nil {
		return "", false
	}
	return text, true
}

// cutMessage adapts a record entry for cutoff selection. UI-only markers are
// invisible to the model; compaction markers are boundaries, not candidates.
func cutMessage(message domain.LhMessage) (domain.LhMessage, bool) {
	if message.Role != domain.RoleCustom {
		return message, true
	}
	switch message.CustomType {
	case domain.MarkerCompaction, domain.MarkerPlanBlock, domain.MarkerProblemDismissed:
		return domain.LhMessage{}, false
	case domain.MarkerSideQuestion:
		if content, _ := markerContent(message); content == "" {
			return domain.LhMessage{}, false
		}
	}
	return message, true
}

// CutIndex selects the first kept record index with the desktop cutoff walk.
// Optional keepRecentTokens defaults to KeepRecentTokens.
func CutIndex(messages []domain.LhMessage, keepRecentTokens ...int) int {
	budget := KeepRecentTokens
	if len(keepRecentTokens) > 0 {
		budget = keepRecentTokens[0]
	}
	previous := ActiveCompactionOf(messages)
	previousKept := -1
	if previous != nil {
		previousKept = KeptIndexFor(messages, previous.Details.FirstKeptMessageID)
	}
	start := max(0, previousKept)
	points := make([]int, 0, len(messages))
	for i := start; i < len(messages); i++ {
		message, ok := cutMessage(messages[i])
		if !ok || isFailedAssistant(message) {
			continue
		}
		if message.Role == domain.RoleUser || message.Role == domain.RoleAssistant || message.Role == domain.RoleCustom {
			points = append(points, i)
		}
	}
	if len(points) == 0 {
		return start
	}
	cut := points[0]
	accumulated := 0
	for i := len(messages) - 1; i >= start; i-- {
		message, ok := cutMessage(messages[i])
		if !ok || isFailedAssistant(message) {
			continue
		}
		tokens := estimateMessageTokens(message)
		if tokens == 0 {
			continue
		}
		accumulated += tokens
		if accumulated >= budget {
			cut = points[len(points)-1]
			for _, candidate := range points {
				if candidate >= i {
					cut = candidate
					break
				}
			}
			break
		}
	}
	// Native entries preserve adjacent non-context metadata, but never walk
	// backwards across a previous compaction marker.
	for cut > start {
		before := messages[cut-1]
		if before.Role == domain.RoleCustom && before.CustomType == domain.MarkerCompaction {
			break
		}
		if _, ok := cutMessage(before); ok {
			break
		}
		cut--
	}
	return cut
}

// CompactionDetails is the marker's provenance payload.
type CompactionDetails struct {
	FirstKeptMessageID string `json:"firstKeptMessageId"`
	TokensBefore       int    `json:"tokensBefore"`
	Model              string `json:"model,omitempty"`
	At                 string `json:"at"`
}

func newCompactionMarkerAt(summary string, details CompactionDetails, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         msgs.MessageID(now, ""),
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerCompaction,
		Content:    msgs.Raw(CompactedHistoryHeader + "\n\n" + strings.TrimSpace(summary)),
		Display:    true,
		Details:    msgs.Raw(details),
		Timestamp:  now.UnixMilli(),
	}
}

// NewCompactionMarker builds a compaction marker with the header + trimmed
// summary content and its provenance details.
func NewCompactionMarker(summary string, details CompactionDetails) domain.LhMessage {
	return newCompactionMarkerAt(summary, details, time.Now())
}

// ActiveCompaction is the newest compaction marker with a resolvable-shaped
// details payload.
type ActiveCompaction struct {
	Index   int
	Message domain.LhMessage
	Details CompactionDetails
}

type compactionDetailsProbe struct {
	FirstKeptMessageID *string `json:"firstKeptMessageId"`
	TokensBefore       int     `json:"tokensBefore"`
	Model              string  `json:"model"`
	At                 string  `json:"at"`
}

// ActiveCompactionOf returns the newest compaction marker carrying a string
// firstKeptMessageId.
func ActiveCompactionOf(messages []domain.LhMessage) *ActiveCompaction {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != domain.RoleCustom || m.CustomType != domain.MarkerCompaction {
			continue
		}
		var probe compactionDetailsProbe
		if len(bytes.TrimSpace(m.Details)) == 0 || json.Unmarshal(m.Details, &probe) != nil || probe.FirstKeptMessageID == nil {
			continue
		}
		return &ActiveCompaction{
			Index:   i,
			Message: m,
			Details: CompactionDetails{
				FirstKeptMessageID: *probe.FirstKeptMessageID,
				TokensBefore:       probe.TokensBefore,
				Model:              probe.Model,
				At:                 probe.At,
			},
		}
	}
	return nil
}

// KeptIndexFor returns the index of the first message with the given id, or
// -1 when the id no longer resolves.
func KeptIndexFor(messages []domain.LhMessage, firstKeptMessageID string) int {
	for i := range messages {
		if messages[i].ID == firstKeptMessageID {
			return i
		}
	}
	return -1
}

// EffectiveCut reports the compaction head cut: the kept index and whether a
// head applies (only a strictly positive resolvable kept index).
func EffectiveCut(messages []domain.LhMessage) (int, bool) {
	active := ActiveCompactionOf(messages)
	if active == nil {
		return 0, false
	}
	kept := KeptIndexFor(messages, active.Details.FirstKeptMessageID)
	if kept > 0 {
		return kept, true
	}
	return 0, false
}
