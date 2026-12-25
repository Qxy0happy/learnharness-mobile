package agent

import (
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func cleanProblemCall(callID string) (domain.LhMessage, domain.LhMessage) {
	assistant := testAssistant("m_"+callID, "toolUse", testToolCall(callID, "problem", map[string]any{
		"statement": "Solve x+1=2", "mode": "recall", "modelSolution": "x=1",
	}))
	result := testToolResult("r_"+callID, callID, "problem", false, nil)
	return assistant, result
}

func cleanConcludeCall(callID string) (domain.LhMessage, domain.LhMessage) {
	assistant := testAssistant("m_"+callID, "toolUse", testToolCall(callID, "conclude", map[string]any{
		"outcome": "solved", "verdict": "ok", "rung": nil, "missClass": nil, "retest": false,
	}))
	result := testToolResult("r_"+callID, callID, "conclude", false, nil)
	return assistant, result
}

func TestActiveProblemFold(t *testing.T) {
	pa, pr := cleanProblemCall("p1")
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr}); got == nil || got.ToolCallID != "p1" || got.MessageID != "m_p1" || got.ContentIndex != 0 || got.ToolName != "problem" {
		t.Fatalf("active = %+v", got)
	}
	// Errored result: pose did not happen.
	dirty := testToolResult("r_p1", "p1", "problem", true, nil)
	if got := ActiveProblemOf([]domain.LhMessage{pa, dirty}); got != nil {
		t.Fatalf("dirty pose active = %+v", got)
	}
	// Dangling pose: no result.
	if got := ActiveProblemOf([]domain.LhMessage{pa}); got != nil {
		t.Fatalf("dangling pose active = %+v", got)
	}
	// Clean pose + clean conclude frees.
	ca, cr := cleanConcludeCall("c1")
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, ca, cr}); got != nil {
		t.Fatalf("concluded still active: %+v", got)
	}
	// Errored/dangling conclude never frees.
	errConclude := testToolResult("r_c1", "c1", "conclude", true, nil)
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, ca, errConclude}); got == nil {
		t.Fatal("errored conclude freed the problem")
	}
	danglingConclude := testAssistant("m_c1", "toolUse", testToolCall("c1", "conclude", map[string]any{"outcome": "solved"}))
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, danglingConclude}); got == nil {
		t.Fatal("dangling conclude freed the problem")
	}
	// Dismissal marker deactivates when supported.
	dismiss := NewProblemDismissedMarker("p1", time.UnixMilli(1))
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, dismiss}); got != nil {
		t.Fatalf("dismissed still active: %+v", got)
	}
	// New clean pose after conclusion activates the newest.
	pb, prb := cleanProblemCall("p2")
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, ca, cr, pb, prb}); got == nil || got.ToolCallID != "p2" {
		t.Fatalf("new pose = %+v", got)
	}
	// A later clean pose without result is ignored; earlier active remains.
	pendingPose := testAssistant("m_p3", "toolUse", testToolCall("p3", "problem", map[string]any{}))
	if got := ActiveProblemOf([]domain.LhMessage{pa, pr, pendingPose}); got == nil || got.ToolCallID != "p1" {
		t.Fatalf("pending newer pose = %+v", got)
	}
}

func TestPracticePausedAndNextAllowed(t *testing.T) {
	pa, pr := cleanProblemCall("p1")
	ca, cr := cleanConcludeCall("c1")
	next := NewNextMessage(time.UnixMilli(2))
	dismiss := NewProblemDismissedMarker("p1", time.UnixMilli(3))

	if PracticePaused(nil) || !NextAllowed(nil) {
		t.Fatal("fresh session should allow the first problem")
	}
	if PracticePaused([]domain.LhMessage{pa, pr}) || NextAllowed([]domain.LhMessage{pa, pr}) {
		t.Fatal("active problem: not paused, next not allowed")
	}
	if !PracticePaused([]domain.LhMessage{pa, pr, ca, cr}) || NextAllowed([]domain.LhMessage{pa, pr, ca, cr}) {
		t.Fatal("concluded problem: paused, next not allowed")
	}
	if PracticePaused([]domain.LhMessage{pa, pr, ca, cr, next}) || !NextAllowed([]domain.LhMessage{pa, pr, ca, cr, next}) {
		t.Fatal("after explicit Next: not paused, next allowed")
	}
	if !PracticePaused([]domain.LhMessage{pa, pr, dismiss}) || NextAllowed([]domain.LhMessage{pa, pr, dismiss}) {
		t.Fatal("dismissed problem: paused, next not allowed")
	}
	if PracticePaused([]domain.LhMessage{pa, pr, dismiss, next}) || !NextAllowed([]domain.LhMessage{pa, pr, dismiss, next}) {
		t.Fatal("dismissed then Next: allowed")
	}
	// Errored pose (no activation) does not override a pause.
	errPose := testAssistant("m_err", "toolUse", testToolCall("pe", "problem", map[string]any{}))
	errPoseResult := testToolResult("r_pe", "pe", "problem", true, map[string]any{"tool": "problem"})
	if !PracticePaused([]domain.LhMessage{pa, pr, ca, cr, errPose, errPoseResult}) {
		t.Fatal("errored pose cleared pause")
	}
}

func TestPracticeGateAndValidationStrings(t *testing.T) {
	pa, pr := cleanProblemCall("p1")
	gate := NewPracticeGate([]domain.LhMessage{pa, pr})
	if !gate.ProblemActive {
		t.Fatal("gate not seeded active")
	}
	if probs := ProblemProblems(gate, false); len(probs) != 1 || probs[0] != "a problem is already active — call conclude on it before posing the next one" {
		t.Fatalf("active problem problems = %v", probs)
	}
	gate2 := NewPracticeGate(nil)
	if gate2.ProblemActive {
		t.Fatal("empty gate active")
	}
	if probs := ProblemProblems(gate2, true); len(probs) != 1 || probs[0] != "the last problem is concluded — wait for the learner's explicit go-ahead (a Next problem message) before posing the next one" {
		t.Fatalf("paused problem problems = %v", probs)
	}
	if probs := AdmitProblem(&gate2, false); len(probs) != 0 || !gate2.ProblemActive {
		t.Fatalf("admit problem = %v active=%v", probs, gate2.ProblemActive)
	}
	if probs := AdmitProblem(&gate2, false); len(probs) == 0 {
		t.Fatal("second pose should be rejected")
	}
	if probs := ConcludeProblems(&PracticeGate{}); len(probs) != 1 || probs[0] != "no active problem to conclude — pose one first" {
		t.Fatalf("conclude problems = %v", probs)
	}
	if probs := AdmitConclude(&gate2); len(probs) != 0 || gate2.ProblemActive {
		t.Fatalf("admit conclude = %v active=%v", probs, gate2.ProblemActive)
	}
	if probs := AdmitConclude(&gate2); len(probs) == 0 {
		t.Fatal("second conclude should be rejected")
	}
}

func TestValidateConcludeAcceptsDismissedShape(t *testing.T) {
	// Synthesized dismissal shape: outcome only, no verdict/rung/missClass/retest.
	if probs := ValidateConcludeInput(map[string]any{"outcome": "dismissed"}); len(probs) != 0 {
		t.Fatalf("dismissed shape rejected: %v", probs)
	}
	full := map[string]any{
		"outcome": "solved", "verdict": "correct", "rung": "R1", "missClass": nil, "retest": true,
	}
	if probs := ValidateConcludeInput(full); len(probs) != 0 {
		t.Fatalf("full conclude rejected: %v", probs)
	}
	missing := map[string]any{"outcome": "solved"}
	if probs := ValidateConcludeInput(missing); len(probs) == 0 {
		t.Fatal("missing required fields accepted")
	}
	badOutcome := map[string]any{"outcome": "unknown", "verdict": "x", "rung": nil, "missClass": nil, "retest": false}
	if probs := ValidateConcludeInput(badOutcome); len(probs) == 0 {
		t.Fatal("bad outcome accepted")
	}
	healed := map[string]any{"outcome": `"solved"`, "verdict": "x", "rung": `null`, "missClass": `null`, "retest": `false`}
	if probs := ValidateConcludeInput(healed); len(probs) != 0 {
		t.Fatalf("healable conclude rejected: %v", probs)
	}
}

func TestValidateProblemInput(t *testing.T) {
	valid := map[string]any{"statement": "S", "mode": "recall", "modelSolution": "M"}
	if probs := ValidateProblemInput(valid); len(probs) != 0 {
		t.Fatalf("valid problem = %v", probs)
	}
	healed := map[string]any{"statement": "S", "mode": `"composition"`, "modelSolution": "M"}
	if probs := ValidateProblemInput(healed); len(probs) != 0 {
		t.Fatalf("healable problem = %v", probs)
	}
	// Empty target is canonicalized away by prepareArguments before validation.
	emptyTarget := map[string]any{"statement": "S", "mode": "recall", "modelSolution": "M", "target": []any{}}
	healedTarget := HealToolArguments("problem", emptyTarget)
	if _, has := healedTarget["target"]; has {
		t.Fatalf("empty target not removed: %#v", healedTarget)
	}
	if probs := ValidateProblemInput(emptyTarget); len(probs) != 0 {
		t.Fatalf("empty target should be canonicalized: %v", probs)
	}
	missing := map[string]any{"mode": "recall"}
	if probs := ValidateProblemInput(missing); len(probs) != 2 {
		t.Fatalf("missing problem fields = %v", probs)
	}
}
