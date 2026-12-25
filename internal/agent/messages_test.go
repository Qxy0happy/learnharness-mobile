package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestExactStrings(t *testing.T) {
	if !strings.HasPrefix(HANDOFF_TEXT, "Next: plan the full teaching arc from my current understanding to the goal understanding.") {
		t.Fatal("HANDOFF_TEXT drift")
	}
	if !strings.HasSuffix(HANDOFF_TEXT, "When it's genuinely reasoned out, call plan_init and present the plan; I'll accept it or ask for changes.") {
		t.Fatal("HANDOFF_TEXT tail drift")
	}
	if THINKING_LABEL != "Your thinking" {
		t.Fatalf("THINKING_LABEL = %q", THINKING_LABEL)
	}
	if !strings.Contains(CONCLUDE_ACK_TEXT, "END YOUR TURN — no further tool calls") {
		t.Fatal("CONCLUDE_ACK_TEXT drift")
	}
	if !strings.HasPrefix(NEXT_PROBLEM_TEXT, "[NEXT PROBLEM] — the learner's explicit go-ahead:") {
		t.Fatal("NEXT_PROBLEM_TEXT drift")
	}
	if !strings.HasPrefix(COMPACTED_HISTORY_HEADER, "[SESSION HISTORY COMPACTED]") {
		t.Fatal("COMPACTED_HISTORY_HEADER drift")
	}
	if PROBE_DONE_ACK_TEXT != "Assessment recorded — it is shown to the learner now and the teacher plans from it. The turn ends here; the teaching phase takes over from here." {
		t.Fatalf("PROBE_DONE_ACK_TEXT = %q", PROBE_DONE_ACK_TEXT)
	}
	if INTERRUPTED_TEXT != "The question was interrupted — the learner never answered; continue without holding a result for it." {
		t.Fatalf("INTERRUPTED_TEXT = %q", INTERRUPTED_TEXT)
	}
}

func rawAsString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("content not string: %s (%v)", raw, err)
	}
	return s
}

func TestMarkerConstructors(t *testing.T) {
	now := time.UnixMilli(1700000000123).UTC()
	handoff := NewHandoffMessage("sess_1", now)
	if handoff.ID != "steer_probe_sess_1" || handoff.Role != domain.RoleCustom || handoff.CustomType != domain.MarkerProbeHandoff || !handoff.Display || handoff.Timestamp != now.UnixMilli() {
		t.Fatalf("handoff = %+v", handoff)
	}
	if rawAsString(t, handoff.Content) != HANDOFF_TEXT {
		t.Fatal("handoff content drift")
	}
	var hd map[string]any
	if err := json.Unmarshal(handoff.Details, &hd); err != nil || hd["chatId"] != "sess_1" {
		t.Fatalf("handoff details = %s (%v)", handoff.Details, err)
	}

	think := NewThinkingMessage("call_1", "my trace", now)
	if think.CustomType != domain.MarkerPracticeThinking || rawAsString(t, think.Content) != "Your thinking:\nmy trace" {
		t.Fatalf("thinking = %+v content=%s", think, think.Content)
	}
	var td map[string]any
	if err := json.Unmarshal(think.Details, &td); err != nil || td["problemCallId"] != "call_1" || td["text"] != "my trace" {
		t.Fatalf("thinking details = %s", think.Details)
	}

	next := NewNextMessage(now)
	if next.CustomType != domain.MarkerPracticeNext || rawAsString(t, next.Content) != NEXT_PROBLEM_TEXT {
		t.Fatalf("next = %+v", next)
	}
	if string(next.Details) != "{}" {
		t.Fatalf("next details = %s", next.Details)
	}

	dismissed := NewProblemDismissedMarker("call_2", now)
	if dismissed.CustomType != domain.MarkerProblemDismissed || rawAsString(t, dismissed.Content) != "" {
		t.Fatalf("dismissed = %+v", dismissed)
	}
	if !strings.Contains(string(dismissed.Details), `"problemCallId":"call_2"`) {
		t.Fatalf("dismissed details = %s", dismissed.Details)
	}

	block := NewPlanBlockMessage("call_plan", map[string]any{"kind": "full"}, now)
	if block.CustomType != domain.MarkerPlanBlock || !strings.HasPrefix(block.ID, "pb_") || rawAsString(t, block.Content) != "" {
		t.Fatalf("plan block = %+v", block)
	}
	if !strings.Contains(string(block.Details), `"planCallId":"call_plan"`) {
		t.Fatalf("plan block details = %s", block.Details)
	}
}

func TestSyntheticConcludePairs(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	for _, tc := range []struct {
		name    string
		outcome string
	}{
		{"dismissal", "dismissed"},
		{"learner", "solvedWithHints"},
	} {
		var pair []domain.LhMessage
		if tc.outcome == "dismissed" {
			pair = ConcludedByDismissalPair("call_prob", now)
		} else {
			pair = ConcludedByLearnerPair("call_prob", tc.outcome, now)
		}
		if len(pair) != 2 {
			t.Fatalf("%s pair len = %d", tc.name, len(pair))
		}
		assistant, result := pair[0], pair[1]
		if assistant.Role != domain.RoleAssistant || assistant.StopReason != "toolUse" || assistant.API != "faux" || assistant.Provider != "synthetic" || assistant.Model != "synthetic-conclude" {
			t.Fatalf("%s assistant = %+v", tc.name, assistant)
		}
		wantCallID := "call_conc_call_prob"
		if !strings.Contains(string(assistant.Content), `"id":"`+wantCallID+`"`) || !strings.Contains(string(assistant.Content), `"outcome":"`+tc.outcome+`"`) {
			t.Fatalf("%s assistant content = %s", tc.name, assistant.Content)
		}
		if result.Role != domain.RoleToolResult || result.ToolCallID != wantCallID || result.ToolName != "conclude" || result.IsError {
			t.Fatalf("%s result = %+v", tc.name, result)
		}
		var content []map[string]any
		if err := json.Unmarshal(result.Content, &content); err != nil || len(content) != 1 || content[0]["text"] != CONCLUDE_ACK_TEXT {
			t.Fatalf("%s result content = %s", tc.name, result.Content)
		}
		var details map[string]any
		if err := json.Unmarshal(result.Details, &details); err != nil || details["outcome"] != tc.outcome || details["problemCallId"] != "call_prob" {
			t.Fatalf("%s result details = %s", tc.name, result.Details)
		}
	}
}

func TestResultConstructors(t *testing.T) {
	q := QuestionResult()
	if !q.Terminate || q.IsError || q.Details != nil || len(q.Content) != 1 || q.Content[0].Text != "Question posed — the turn ends here; the learner's graded answer arrives as this call's result." {
		t.Fatalf("question result = %+v", q)
	}
	p := ProblemResult()
	if !p.Terminate || p.Details != nil || p.Content[0].Text != "Problem posed — the turn ends here; the learner's thinking traces and answer commits arrive as labeled messages." {
		t.Fatalf("problem result = %+v", p)
	}
	c := ConcludeResult()
	if c.Terminate || c.Content[0].Text != CONCLUDE_ACK_TEXT || c.Details != nil {
		t.Fatalf("conclude result = %+v", c)
	}
	inv := InvalidInputResult("quiz", []string{"one", "two"})
	if !inv.IsError || inv.Terminate || inv.Content[0].Text != "Invalid tool input for tool \"quiz\":\n- one\n- two" {
		t.Fatalf("invalid result = %+v", inv)
	}
	details, ok := inv.Details.(map[string]any)
	if !ok || details["tool"] != "quiz" {
		t.Fatalf("invalid details = %#v", inv.Details)
	}
}
