package compaction

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	lhcontext "github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// SummarizerSystemPrompt is the operational framing for the one-shot
// summarizer call.
const SummarizerSystemPrompt = "You are the session-compaction summarizer for a tutoring agent. You receive the transcript span to summarize and write exactly the summary the instructions demand — nothing else, no preamble, no meta-commentary."

// ErrSummaryOutputLimit is returned when the summarizer stops at the output
// limit ("length"); partial output is never checkpointed.
var ErrSummaryOutputLimit = errors.New("Compaction summary hit the output limit and is incomplete")

func truncateUTF16(text string, limit int) (string, bool) {
	if utf16Len(text) <= limit {
		return text, false
	}
	units := utf16.Encode([]rune(text))
	return string(utf16.Decode(units[:limit])), true
}

func userContentToSummaryText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return lhcontext.CitationsToReadableText(text)
		}
		return ""
	}
	if trimmed[0] != '[' {
		return ""
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 {
			continue
		}
		if it[0] == '"' {
			var text string
			if err := json.Unmarshal(it, &text); err == nil && text != "" {
				parts = append(parts, lhcontext.CitationsToReadableText(text))
			}
			continue
		}
		var block rawBlock
		if err := json.Unmarshal(it, &block); err != nil {
			continue
		}
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, lhcontext.CitationsToReadableText(block.Text))
			}
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n")
}

func toolResultText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return ""
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 {
			continue
		}
		var block rawBlock
		if err := json.Unmarshal(it, &block); err == nil && block.Type == "text" {
			parts = append(parts, block.Text)
			continue
		}
		parts = append(parts, compactJSON(it, string(it)))
	}
	return strings.Join(parts, "\n")
}

// SerializeForSummary renders a message span as labeled text for the
// summarizer: [LEARNER], [TUTOR], [RESULT for ...], and [SYSTEM NOTE].
func SerializeForSummary(messages []domain.LhMessage) string {
	lines := make([]string, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case domain.RoleUser:
			lines = append(lines, "[LEARNER] "+userContentToSummaryText(m.Content))
		case domain.RoleAssistant:
			blocks := rawBlocks(m.Content)
			parts := make([]string, 0, len(blocks))
			for _, block := range blocks {
				switch block.Type {
				case "text":
					parts = append(parts, block.Text)
				case "toolCall":
					parts = append(parts, "(tool call "+block.Name+": "+argumentsForSummary(block.Arguments)+")")
				}
			}
			if len(parts) > 0 {
				lines = append(lines, "[TUTOR] "+strings.Join(parts, "\n"))
			}
		case domain.RoleToolResult:
			text, truncated := truncateUTF16(toolResultText(m.Content), SummaryToolResultTruncate)
			if truncated {
				text += "…[truncated]"
			}
			suffix := ""
			if m.IsError {
				suffix = " (error)"
			}
			lines = append(lines, "[RESULT for "+m.ToolName+suffix+"] "+text)
		case domain.RoleCustom:
			content, _ := markerContent(m)
			if m.CustomType == domain.MarkerPlanBlock {
				continue
			}
			if m.CustomType == domain.MarkerSideQuestion && content == "" {
				continue
			}
			switch m.CustomType {
			case domain.MarkerSideQuestion:
				lines = append(lines, "[LEARNER–HELPER CONVERSATION] "+lhcontext.CitationsToReadableText(content))
			case domain.MarkerPracticeThinking:
				lines = append(lines, "[SYSTEM NOTE] "+lhcontext.CitationsToReadableText(content))
			default:
				lines = append(lines, "[SYSTEM NOTE] "+content)
			}
		}
	}
	return strings.Join(lines, "\n\n")
}

// PlanTreeToText renders the plan dependency tree with statuses derived from
// the transcript's quiz/explain calls. It returns "" when no nodes exist.
func PlanTreeToText(tree *domain.PlanTree, messages []domain.LhMessage) string {
	if tree == nil || len(tree.Nodes) == 0 {
		return ""
	}
	statuses := agent.DerivedPlanStatuses(tree, messages)
	byID := make(map[string]domain.PlanNode, len(tree.Nodes))
	for _, node := range tree.Nodes {
		byID[node.ID] = node
	}
	lines := make([]string, 0, len(tree.Nodes)+len(tree.Edges))
	for _, node := range tree.Nodes {
		summary := ""
		if node.Summary != "" {
			summary = " — " + node.Summary
		}
		lines = append(lines, fmt.Sprintf("- [%s] %s (%s)%s", statuses.NodeStatus(node.ID), node.Title, node.ID, summary))
	}
	for _, edge := range tree.Edges {
		from, okFrom := byID[edge.From]
		to, okTo := byID[edge.To]
		if !okFrom || !okTo {
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s → %s (%s → %s)", from.Title, to.Title, from.ID, to.ID))
	}
	return strings.Join(lines, "\n")
}

// PromptInput is the summarizer prompt's transcript span and plan tree text.
type PromptInput struct {
	SpanText     string
	PlanTreeText string
}

// BuildPrompt returns the verbatim compaction summary prompt.
func BuildPrompt(input PromptInput) string {
	planSection := input.PlanTreeText
	if planSection == "" {
		planSection = "No plan tree exists in this session (nothing was persisted)."
	}
	return `You are compacting the earlier part of a tutoring session — writing the summary your future self will read INSTEAD of that transcript. Everything before the cut is replaced by what you write; everything after stays verbatim. The learner's transcript below labels the learner as [LEARNER], the tutoring agent as [TUTOR], tool traffic as [RESULT …]/[SYSTEM NOTE].

Write the summary with EXACTLY these sections, in this order:

## The learner's understanding
The most detailed picture you can give of what this learner knows and how that EVOLVED across the session: what they answered and how well (quiz outcomes, correct reasoning, mistakes), their stated or displayed confidence, misconceptions that surfaced, which were corrected and which still stand. This section carries the most weight — future teaching decisions hang on it.

## The teaching arc
How the session progressed: what was covered and in what order, which explanations landed and which didn't, how the learner responded, where the momentum went. Include probe-phase findings if present.

## The plan dependency tree
Reproduce the session's current plan tree verbatim from the structure below — do not drop nodes, edges, or statuses.

` + planSection + `

## The current moment
What is happening RIGHT NOW at the cut: any question or problem awaiting the learner's answer, any commitment the agent has made that a later turn must honor, and the immediate next step.

Rules: no praise, no filler, no speculation beyond the transcript. Every claim about the learner must be traceable to what they actually said or answered. Keep every identifier (proposition ids, node ids, file paths) exact.

TRANSCRIPT TO SUMMARIZE:

` + input.SpanText
}

// PlanOptions configures PlanCompaction.
type PlanOptions struct {
	PlanTree           *domain.PlanTree
	SystemPromptTokens int
	ThresholdTokens    int
	ModelID            string
}

// CompactionPlan is the pure result of planning one compaction.
type CompactionPlan struct {
	Prompt             string
	Cut                int
	FirstKeptMessageID string
	TokensBefore       int
	Model              string
	End                int
}

// PlanCompaction decides whether a compaction should run and builds its
// prompt without touching the record. It refuses under-threshold records,
// no-progress cuts, and anti-churn cuts that cannot advance past the previous
// kept boundary.
func PlanCompaction(messages []domain.LhMessage, opts PlanOptions) (CompactionPlan, bool) {
	threshold := opts.ThresholdTokens
	if threshold <= 0 {
		threshold = DefaultCompactionThresholdTokens
	}
	tokensBefore := ProjectedContextTokens(messages, opts.SystemPromptTokens)
	if tokensBefore <= threshold {
		return CompactionPlan{}, false
	}
	cut := CutIndex(messages)
	if cut <= 0 || cut >= len(messages) {
		return CompactionPlan{}, false
	}

	previous := ActiveCompactionOf(messages)
	prevKept := -1
	if previous != nil {
		prevKept = KeptIndexFor(messages, previous.Details.FirstKeptMessageID)
	}
	if previous != nil && prevKept != -1 && cut <= prevKept {
		return CompactionPlan{}, false
	}

	spanStart := 0
	priorSummary := ""
	if previous != nil && prevKept > 0 {
		spanStart = prevKept
		priorSummary, _ = markerContent(previous.Message)
	}
	span := messages[spanStart:cut]
	summaryMessages := span
	if priorSummary != "" {
		filtered := make([]domain.LhMessage, 0, len(span))
		for _, m := range span {
			if m.Role == domain.RoleCustom && m.CustomType == domain.MarkerCompaction {
				continue
			}
			filtered = append(filtered, m)
		}
		summaryMessages = filtered
	}
	spanText := SerializeForSummary(summaryMessages)
	fullSpan := spanText
	if priorSummary != "" {
		fullSpan = "[SYSTEM NOTE — prior compaction summary, still authoritative where not superseded]\n" + priorSummary + "\n\n" + spanText
	}
	prompt := BuildPrompt(PromptInput{
		SpanText:     fullSpan,
		PlanTreeText: PlanTreeToText(opts.PlanTree, messages),
	})
	return CompactionPlan{
		Prompt:             prompt,
		Cut:                cut,
		FirstKeptMessageID: messages[cut].ID,
		TokensBefore:       tokensBefore,
		Model:              opts.ModelID,
		End:                len(messages),
	}, true
}

// ApplyCompaction inserts the compaction marker at the end of the summarized
// snapshot (plan.End), not necessarily the current tail. An empty summary
// leaves current unchanged.
func ApplyCompaction(current []domain.LhMessage, plan CompactionPlan, summary string, now time.Time) []domain.LhMessage {
	trimmed := strings.TrimSpace(summary)
	if trimmed == "" {
		return current
	}
	details := CompactionDetails{
		FirstKeptMessageID: plan.FirstKeptMessageID,
		TokensBefore:       plan.TokensBefore,
		Model:              plan.Model,
		At:                 domain.FormatTimestamp(now),
	}
	marker := newCompactionMarkerAt(trimmed, details, now)
	end := plan.End
	if end < 0 {
		end = 0
	}
	if end > len(current) {
		end = len(current)
	}
	updated := make([]domain.LhMessage, 0, len(current)+1)
	updated = append(updated, current[:end]...)
	updated = append(updated, marker)
	updated = append(updated, current[end:]...)
	return updated
}

// SummarizeFunc is an injected one-shot summary model call.
type SummarizeFunc func(ctx context.Context, prompt, system string) (text string, stopReason string, err error)

// CompactOptions configures Compact.
type CompactOptions struct {
	PlanTree           *domain.PlanTree
	SystemPromptTokens int
	ThresholdTokens    int
	ModelID            string
	Kind               string
	Summarize          SummarizeFunc
	Now                func() time.Time
	CurrentMessages    func() []domain.LhMessage
}

// CompactResult is the outcome of one compaction orchestration.
type CompactResult struct {
	Applied  bool
	Plan     CompactionPlan
	Summary  string
	Messages []domain.LhMessage
}

// Compact plans and runs one one-shot summarization, then applies the marker
// to CurrentMessages (or the snapshot when nil). Failures leave the record
// untouched; the caller decides whether to persist Messages.
func Compact(ctx context.Context, messages []domain.LhMessage, opts CompactOptions) (CompactResult, error) {
	plan, ok := PlanCompaction(messages, PlanOptions{
		PlanTree:           opts.PlanTree,
		SystemPromptTokens: opts.SystemPromptTokens,
		ThresholdTokens:    opts.ThresholdTokens,
		ModelID:            opts.ModelID,
	})
	if !ok {
		return CompactResult{Messages: messages}, nil
	}
	if opts.Summarize == nil {
		return CompactResult{Plan: plan}, errors.New("compaction: Summarize is required")
	}
	text, stopReason, err := opts.Summarize(ctx, plan.Prompt, SummarizerSystemPrompt)
	if err != nil {
		return CompactResult{Plan: plan}, err
	}
	if stopReason == "length" {
		return CompactResult{Plan: plan}, ErrSummaryOutputLimit
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return CompactResult{Plan: plan, Messages: messages}, nil
	}
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	current := messages
	if opts.CurrentMessages != nil {
		current = opts.CurrentMessages()
	}
	updated := ApplyCompaction(current, plan, trimmed, now)
	return CompactResult{Applied: true, Plan: plan, Summary: trimmed, Messages: updated}, nil
}
