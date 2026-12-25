package agent

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

// Model-facing and UI strings single-sourced from desktop core contracts.
const (
	HANDOFF_TEXT = "Next: plan the full teaching arc from my current understanding to the goal understanding. " +
		"Apply the teaching methodology in your system prompt, and find the optimal way to teach me this. " +
		"Find the unconditional truths, plan the motivated derivations/discoveries, so every reasoning step has to land as obviously true. " +
		"Take your time here and really think this through. " +
		"When it's genuinely reasoned out, call plan_init and present the plan; I'll accept it or ask for changes."

	THINKING_LABEL = "Your thinking"

	CONCLUDE_ACK_TEXT = "Problem concluded. Say your closing words about the learner's work if useful, then END YOUR TURN — no further tool calls. " +
		"The next problem is NEVER posed here: it waits for the learner's explicit go-ahead (a *Next problem* message, or their own words asking for the next one). " +
		"Between problems, answer their questions about the concluded one."

	NEXT_PROBLEM_TEXT = "[NEXT PROBLEM] — the learner's explicit go-ahead: pose the next problem now per the selection rules, or wrap the session in text if the arc is complete."

	COMPACTED_HISTORY_HEADER = "[SESSION HISTORY COMPACTED] The transcript before this point was summarized to fit the context window; the summary below replaces it. Everything after this message is the verbatim recent transcript."

	PROBE_DONE_ACK_TEXT = "Assessment recorded — it is shown to the learner now and the teacher plans from it. The turn ends here; the teaching phase takes over from here."

	INTERRUPTED_TEXT = "The question was interrupted — the learner never answered; continue without holding a result for it."

	QuestionPosedText = "Question posed — the turn ends here; the learner's graded answer arrives as this call's result."
	ProblemPosedText  = "Problem posed — the turn ends here; the learner's thinking traces and answer commits arrive as labeled messages."

	PlanNodeIDsReminder = "These are the plan's node ids — the only valid nodeId values for every quiz and explain call from here on. Reference them exactly."
)

// Fixed refusal messages.
const (
	ProbeDoneOpenQuestionError = "A question is still open — resolve it (or let him answer) before concluding the probe. " +
		"probe_done only fires with no question outstanding."
	ProbeDoneAlreadyConcludedError = "The probe is already concluded — probe_done fires exactly once."
	ChatNotFoundPrefix             = "Chat not found: "
)

// ResultContent is one text content block of a tool result.
type ResultContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolResult is the portable native AgentToolResult shape.
type ToolResult struct {
	Content   []ResultContent `json:"content"`
	Details   any             `json:"details"`
	IsError   bool            `json:"isError,omitzero"`
	Terminate bool            `json:"terminate,omitzero"`
}

// QuestionResult is the synthetic, non-persisted terminating placeholder for a
// cleanly posed question.
func QuestionResult() ToolResult {
	return ToolResult{
		Content:   []ResultContent{{Type: "text", Text: QuestionPosedText}},
		Details:   nil,
		Terminate: true,
	}
}

// ProblemResult is the persisted terminating ack for a cleanly posed practice
// problem.
func ProblemResult() ToolResult {
	return ToolResult{
		Content:   []ResultContent{{Type: "text", Text: ProblemPosedText}},
		Details:   nil,
		Terminate: true,
	}
}

// ConcludeResult is the non-terminating conclude ack.
func ConcludeResult() ToolResult {
	return ToolResult{
		Content: []ResultContent{{Type: "text", Text: CONCLUDE_ACK_TEXT}},
		Details: nil,
	}
}

// InvalidInputResult constructs the exact authoring-failure result returned to
// the model for semantic validation failures.
func InvalidInputResult(toolName string, problems []string) ToolResult {
	var b strings.Builder
	b.WriteString(`Invalid tool input for tool "`)
	b.WriteString(toolName)
	b.WriteString(`":`)
	for _, p := range problems {
		b.WriteString("\n- ")
		b.WriteString(p)
	}
	return ToolResult{
		Content: []ResultContent{{Type: "text", Text: b.String()}},
		Details: map[string]any{"tool": toolName, "problems": problems},
		IsError: true,
	}
}

func JsonResult(value any) ToolResult {
	b := msgs.Raw(value)
	return ToolResult{
		Content: []ResultContent{{Type: "text", Text: string(b)}},
		Details: value,
	}
}

// ToToolResult maps a tool body value to the native result shape: strings pass
// verbatim, objects serialize as JSON, and details carries the raw value.
func ToToolResult(value any) ToolResult {
	if s, ok := value.(string); ok {
		return ToolResult{Content: []ResultContent{{Type: "text", Text: s}}, Details: s}
	}
	if r, ok := value.(ToolResult); ok {
		return r
	}
	return JsonResult(value)
}

func nowMilli(now time.Time) int64 {
	if now.IsZero() {
		now = time.Now()
	}
	return now.UnixMilli()
}

func isoTime(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return domain.FormatTimestamp(now)
}

// NewHandoffMessage constructs the deterministic probe→teach handoff marker.
func NewHandoffMessage(chatID string, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         "steer_probe_" + chatID,
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerProbeHandoff,
		Content:    msgs.RawString(HANDOFF_TEXT),
		Display:    true,
		Details:    msgs.Raw(map[string]any{"chatId": chatID}),
		Timestamp:  nowMilli(now),
	}
}

// NewThinkingMessage constructs the learner's practice-thinking marker.
func NewThinkingMessage(problemCallID, text string, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerPracticeThinking,
		Content:    msgs.RawString(THINKING_LABEL + ":\n" + text),
		Display:    true,
		Details: msgs.Raw(map[string]any{
			"problemCallId": problemCallID,
			"text":          text,
		}),
		Timestamp: nowMilli(now),
	}
}

// NewNextMessage constructs the learner's explicit move-on marker.
func NewNextMessage(now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerPracticeNext,
		Content:    msgs.RawString(NEXT_PROBLEM_TEXT),
		Display:    true,
		Details:    json.RawMessage(`{}`),
		Timestamp:  nowMilli(now),
	}
}

// NewProblemDismissedMarker constructs the UI-only problem dismissal marker.
func NewProblemDismissedMarker(problemCallID string, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerProblemDismissed,
		Content:    msgs.RawString(""),
		Display:    true,
		Details:    msgs.Raw(map[string]any{"problemCallId": problemCallID}),
		Timestamp:  nowMilli(now),
	}
}

// NewPlanBlockMessage constructs the UI-only plan-block marker carrying a
// frozen plan snapshot.
func NewPlanBlockMessage(planCallID string, block any, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         msgs.ID("pb", now, ""),
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerPlanBlock,
		Content:    msgs.RawString(""),
		Display:    true,
		Details: msgs.Raw(map[string]any{
			"planCallId": planCallID,
			"block":      block,
		}),
		Timestamp: nowMilli(now),
	}
}

// DismissalConcludeCallID returns the deterministic call id for a synthesized
// conclude call.
func DismissalConcludeCallID(problemCallID string) string {
	return "call_conc_" + problemCallID
}

func syntheticConcludePair(problemCallID, outcome string, now time.Time) []domain.LhMessage {
	ts := nowMilli(now)
	callID := DismissalConcludeCallID(problemCallID)
	args := map[string]any{"outcome": outcome}
	usage := map[string]any{
		"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 0,
		"cost": map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0},
	}
	assistant := domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleAssistant,
		Content:    msgs.Raw([]map[string]any{{"type": "toolCall", "id": callID, "name": "conclude", "arguments": args}}),
		API:        "faux",
		Provider:   "synthetic",
		Model:      "synthetic-conclude",
		Usage:      msgs.Raw(usage),
		StopReason: "toolUse",
		Timestamp:  ts,
	}
	result := domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleToolResult,
		ToolCallID: callID,
		ToolName:   "conclude",
		Content:    msgs.Raw([]map[string]any{{"type": "text", "text": CONCLUDE_ACK_TEXT}}),
		Details:    msgs.Raw(map[string]any{"outcome": outcome, "problemCallId": problemCallID}),
		IsError:    false,
		Timestamp:  ts,
	}
	return []domain.LhMessage{assistant, result}
}

// ConcludedByDismissalPair synthesizes the deterministic conclude call +
// result pair for a learner-dismissed problem.
func ConcludedByDismissalPair(problemCallID string, now time.Time) []domain.LhMessage {
	return syntheticConcludePair(problemCallID, "dismissed", now)
}

// ConcludedByLearnerPair synthesizes the conclude call + result pair for a
// learner-initiated conclusion with the given outcome.
func ConcludedByLearnerPair(problemCallID, outcome string, now time.Time) []domain.LhMessage {
	return syntheticConcludePair(problemCallID, outcome, now)
}
