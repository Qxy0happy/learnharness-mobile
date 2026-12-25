package agent

import (
	"encoding/json"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func mustRawJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func testAssistant(id, stopReason string, blocks ...map[string]any) domain.LhMessage {
	return domain.LhMessage{
		ID: id, Role: domain.RoleAssistant, StopReason: stopReason,
		Content: mustRawJSON(blocks), Timestamp: 1,
	}
}

func testToolCall(id, name string, args any) map[string]any {
	return map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}
}

func testToolResult(id, callID, toolName string, isError bool, details any) domain.LhMessage {
	var raw json.RawMessage
	if details != nil {
		raw = mustRawJSON(details)
	}
	return domain.LhMessage{
		ID: id, Role: domain.RoleToolResult, ToolCallID: callID, ToolName: toolName,
		Content: mustRawJSON([]map[string]any{{"type": "text", "text": "ok"}}),
		Details: raw, IsError: isError, Timestamp: 2,
	}
}

func TestQuestionCallsScanAndStatuses(t *testing.T) {
	validQuiz := quizArgs()
	validQuiz["nodeId"] = "n1"
	assistant := testAssistant("m1", "toolUse",
		testToolCall("c1", "quiz", validQuiz),
		testToolCall("c2", "ask_user_question", map[string]any{"question": "Q?"}),
	)
	msgs := []domain.LhMessage{
		testAssistant("m0", "toolUse", testToolCall("old", "quiz", validQuiz)),
		assistant,
	}
	calls := QuestionCallsOf(msgs)
	if len(calls) != 2 || calls[0].ToolCallID != "c1" || calls[1].ToolCallID != "c2" {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].Status != StatusAnswerable || calls[1].Status != StatusAnswerable {
		t.Fatalf("statuses = %+v", calls)
	}
	pending := PendingQuestions(msgs)
	if len(pending) != 2 {
		t.Fatalf("pending = %+v", pending)
	}
	if d, ok := DanglingQuestionOf(msgs); !ok || d.ToolCallID != "c1" {
		t.Fatalf("dangling = %+v ok=%v", d, ok)
	}
	if !HasUnresolvedQuestion(msgs) {
		t.Fatal("should have unresolved question")
	}

	// Answered siblings drop out in any order; newest assistant only.
	answered := append(msgs, testToolResult("r1", "c1", "quiz", false, map[string]any{"kind": "quiz"}))
	calls = QuestionCallsOf(answered)
	if len(calls) != 1 || calls[0].ToolCallID != "c2" {
		t.Fatalf("after answer c1 calls = %+v", calls)
	}
	answered = append(answered, testToolResult("r2", "c2", "ask_user_question", false, map[string]any{"kind": "ask"}))
	if calls := QuestionCallsOf(answered); len(calls) != 0 || HasUnresolvedQuestion(answered) {
		t.Fatalf("all answered calls = %+v", calls)
	}
	// Older unanswered calls are never revived.
	olderOnly := []domain.LhMessage{
		testAssistant("m0", "toolUse", testToolCall("old", "quiz", validQuiz)),
		testAssistant("m1", "stop", map[string]any{"type": "text", "text": "hi"}),
	}
	if calls := QuestionCallsOf(olderOnly); len(calls) != 0 {
		t.Fatalf("revived older calls: %+v", calls)
	}

	// Statuses: streaming, failed, malformed.
	streaming := testAssistant("m2", "pending", testToolCall("c3", "quiz", validQuiz))
	if got := QuestionCallsOf([]domain.LhMessage{streaming}); len(got) != 1 || got[0].Status != StatusStreaming {
		t.Fatalf("streaming = %+v", got)
	}
	failed := testAssistant("m3", "error", testToolCall("c4", "quiz", validQuiz))
	if got := QuestionCallsOf([]domain.LhMessage{failed}); len(got) != 1 || got[0].Status != StatusFailed {
		t.Fatalf("failed = %+v", got)
	}
	badArgs := testAssistant("m4", "toolUse", testToolCall("c5", "quiz", map[string]any{"question": "Q"}))
	if got := QuestionCallsOf([]domain.LhMessage{badArgs}); len(got) != 1 || got[0].Status != StatusMalformed {
		t.Fatalf("malformed = %+v", got)
	}
	truncated := testAssistant("m5", "length", testToolCall("c6", "quiz", validQuiz))
	if got := QuestionCallsOf([]domain.LhMessage{truncated}); len(got) != 1 || got[0].Status != StatusMalformed {
		t.Fatalf("length malformed = %+v", got)
	}
	if mal := MalformedQuestionsOf([]domain.LhMessage{badArgs, truncated}); len(mal) != 1 {
		// newest assistant only
		t.Fatalf("malformed newest = %+v", mal)
	}
}

func TestProbeDoneCleanScanAndValidation(t *testing.T) {
	call := testAssistant("a1", "toolUse", testToolCall("pc1", "probe_done", map[string]any{"assessment": map[string]any{}}))
	clean := []domain.LhMessage{
		call,
		testToolResult("r1", "pc1", "probe_done", false, map[string]any{"ok": true}),
	}
	if ids := ProbeDoneResultIDs(clean); !ids["r1"] || !HasProbeDone(clean) {
		t.Fatalf("clean ids = %v", ids)
	}
	// Older clean ack without ok:true counts.
	legacy := []domain.LhMessage{call, testToolResult("r2", "pc1", "probe_done", false, nil)}
	if !HasProbeDone(legacy) {
		t.Fatal("legacy clean ack not counted")
	}
	// Refusal (ok:false), errored result, call from failed generation, mismatched toolName do not count.
	for name, msgs := range map[string][]domain.LhMessage{
		"refused": {call, testToolResult("r3", "pc1", "probe_done", false, map[string]any{"ok": false, "error": "no"})},
		"errored": {call, testToolResult("r4", "pc1", "probe_done", true, map[string]any{"ok": true})},
		"failed generation": {
			testAssistant("a2", "error", testToolCall("pc2", "probe_done", map[string]any{})),
			testToolResult("r5", "pc2", "probe_done", false, map[string]any{"ok": true}),
		},
		"mismatched name": {call, testToolResult("r6", "pc1", "other", false, map[string]any{"ok": true})},
	} {
		if HasProbeDone(msgs) {
			t.Fatalf("%s incorrectly counted", name)
		}
	}

	// Validate/execute semantics.
	open := []domain.LhMessage{
		testAssistant("a3", "toolUse", testToolCall("qc1", "ask_user_question", map[string]any{"question": "Q?"})),
	}
	res := ExecuteProbeDone(open)
	if res.IsError || res.Content[0].Text != `{"ok":false,"error":"`+ProbeDoneOpenQuestionError+`"}` {
		t.Fatalf("open refusal = %+v text=%s", res, res.Content[0].Text)
	}
	res = ExecuteProbeDone([]domain.LhMessage{call})
	if res.Content[0].Text != PROBE_DONE_ACK_TEXT || res.IsError {
		t.Fatalf("clean ack = %+v", res)
	}
	details, _ := res.Details.(map[string]any)
	if details["ok"] != true || !CleanProbeDoneResult(res) {
		t.Fatalf("clean details = %#v", res.Details)
	}
	again := ExecuteProbeDone(append(clean, testAssistant("a4", "toolUse", testToolCall("pc2", "probe_done", map[string]any{}))))
	if again.Content[0].Text != `{"ok":false,"error":"`+ProbeDoneAlreadyConcludedError+`"}` {
		t.Fatalf("already concluded = %s", again.Content[0].Text)
	}
	if CleanProbeDoneResult(again) {
		t.Fatal("refusal must not stop")
	}
	if !CleanProbeDoneResult(ToolResult{Content: []ResultContent{{Type: "text", Text: PROBE_DONE_ACK_TEXT}}, Details: map[string]any{"ok": true}}) {
		t.Fatal("clean ack should stop")
	}
}

func TestPhaseFold(t *testing.T) {
	msgs := []domain.LhMessage{
		testAssistant("a1", "toolUse", testToolCall("p1", "probe", quizArgs())),
		testAssistant("a2", "toolUse", testToolCall("pd1", "probe_done", map[string]any{})),
		testToolResult("r1", "pd1", "probe_done", false, map[string]any{"ok": true}),
		testAssistant("a3", "toolUse", testToolCall("pl1", "plan_init", map[string]any{"mermaid": "graph TD\n a --> b"})),
		testToolResult("r2", "pl1", "plan_init", false, map[string]any{"ok": true}),
		testAssistant("a4", "toolUse", testToolCall("q1", "quiz", quizArgs())),
	}
	if got := PhaseAt(msgs, -1); got != PhaseTeach {
		t.Fatalf("final phase = %q", got)
	}
	want := []string{PhaseProbe, PhaseProbe, PhasePlan, PhasePlan, PhasePlan, PhaseTeach}
	for i, w := range want {
		if got := PhaseAt(msgs, i); got != w {
			t.Fatalf("phase at %d = %q, want %q", i, got, w)
		}
	}
	timeline := PhaseTimeline(msgs)
	for i, w := range want {
		if timeline[i] != w {
			t.Fatalf("timeline[%d] = %q, want %q", i, timeline[i], w)
		}
	}
	// plan_init alone does not advance to teach.
	if got := PhaseAt(msgs[:5], -1); got != PhasePlan {
		t.Fatalf("plan phase = %q", got)
	}
	// A failed probe_done refusal does not advance.
	refused := []domain.LhMessage{msgs[1], testToolResult("r0", "pd1", "probe_done", false, map[string]any{"ok": false})}
	if got := PhaseAt(refused, -1); got != PhaseProbe {
		t.Fatalf("refused phase = %q", got)
	}
	// Untagged quiz does not advance plan→teach.
	untagged := []domain.LhMessage{msgs[0], msgs[1], msgs[2], testAssistant("a5", "toolUse", testToolCall("q2", "quiz", map[string]any{"type": "check"}))}
	if got := PhaseAt(untagged, -1); got != PhasePlan {
		t.Fatalf("untagged phase = %q", got)
	}
}

func TestDerivedPlanStatusesCallsOnly(t *testing.T) {
	tree := &domain.PlanTree{Nodes: []domain.PlanNode{
		{ID: "a", Title: "A"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C"},
	}}
	quizWithNode := func(node string) map[string]any {
		args := quizArgs()
		args["nodeId"] = node
		return args
	}
	msgs := []domain.LhMessage{
		testAssistant("a1", "toolUse", testToolCall("q1", "quiz", quizWithNode("a"))),
		testAssistant("a2", "toolUse", testToolCall("e1", "explain", map[string]any{"type": "check", "nodeId": "b", "question": "Q", "correctAnswer": "A"})),
		testAssistant("a3", "toolUse", testToolCall("q2", "quiz", quizWithNode("unknown")), testToolCall("q3", "probe", quizWithNode("c"))),
	}
	statuses := DerivedPlanStatuses(tree, msgs)
	if statuses.Current != "b" {
		t.Fatalf("current = %q", statuses.Current)
	}
	if !statuses.IsVisited("a") || statuses.IsVisited("b") || statuses.IsVisited("c") {
		t.Fatalf("visited = %v", statuses.Visited)
	}
	if statuses.NodeStatus("b") != "current" || statuses.NodeStatus("a") != "visited" || statuses.NodeStatus("c") != "upcoming" {
		t.Fatal("node status mapping wrong")
	}
	// Revisit: a -> b -> a: current a wins over visited a; b visited.
	revisit := DerivedPlanStatuses(tree, []domain.LhMessage{
		testAssistant("r1", "toolUse", testToolCall("q1", "quiz", quizWithNode("a"))),
		testAssistant("r2", "toolUse", testToolCall("q2", "quiz", quizWithNode("b"))),
		testAssistant("r3", "toolUse", testToolCall("q3", "quiz", quizWithNode("a"))),
	})
	if revisit.Current != "a" || revisit.NodeStatus("a") != "current" || revisit.NodeStatus("b") != "visited" {
		t.Fatalf("revisit statuses = %+v", revisit)
	}
	// Results/answers do not affect statuses; no calls -> none current.
	none := DerivedPlanStatuses(tree, []domain.LhMessage{
		testAssistant("n1", "toolUse", testToolCall("pd", "probe_done", map[string]any{})),
		testToolResult("nr", "pd", "probe_done", false, map[string]any{"ok": true}),
	})
	if none.Current != "" || len(none.Visited) != 0 {
		t.Fatalf("none = %+v", none)
	}
}
