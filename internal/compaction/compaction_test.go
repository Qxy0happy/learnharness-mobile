package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	lhcontext "github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func userText(t *testing.T, id, text string) domain.LhMessage {
	t.Helper()
	return domain.LhMessage{ID: id, Role: domain.RoleUser, Content: raw(t, text), Timestamp: 1}
}

func assistantWith(t *testing.T, id, stopReason string, blocks ...map[string]any) domain.LhMessage {
	t.Helper()
	arr := make([]any, len(blocks))
	for i, b := range blocks {
		arr[i] = b
	}
	return domain.LhMessage{ID: id, Role: domain.RoleAssistant, Content: raw(t, arr), StopReason: stopReason, Timestamp: 2}
}

func assistantText(t *testing.T, id, text string) domain.LhMessage {
	return assistantWith(t, id, "stop", map[string]any{"type": "text", "text": text})
}

func toolCall(id, name string, args map[string]any) map[string]any {
	return map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}
}

func resultFor(t *testing.T, callID, toolName, text string) domain.LhMessage {
	t.Helper()
	return resultMsg(t, "r_"+callID, callID, toolName, text, false, nil)
}

func resultMsg(t *testing.T, id, callID, toolName, text string, isError bool, details any) domain.LhMessage {
	t.Helper()
	m := domain.LhMessage{
		ID:         id,
		Role:       domain.RoleToolResult,
		ToolCallID: callID,
		ToolName:   toolName,
		Content:    raw(t, []any{map[string]any{"type": "text", "text": text}}),
		IsError:    isError,
		Timestamp:  3,
	}
	if details != nil {
		m.Details = raw(t, details)
	}
	return m
}

func failedAssistant(t *testing.T, id, stopReason, text string) domain.LhMessage {
	t.Helper()
	content := []any{}
	if text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	return domain.LhMessage{ID: id, Role: domain.RoleAssistant, Content: raw(t, content), StopReason: stopReason, Timestamp: 4}
}

func planBlock(id string) domain.LhMessage {
	return domain.LhMessage{ID: id, Role: domain.RoleCustom, CustomType: domain.MarkerPlanBlock, Content: rawValue(`""`), Display: true, Timestamp: 5}
}

func rawValue(s string) json.RawMessage { return json.RawMessage(s) }

func marker(content string, details map[string]any) domain.LhMessage {
	return domain.LhMessage{
		ID:         "cm_test",
		Role:       domain.RoleCustom,
		CustomType: domain.MarkerCompaction,
		Content:    rawValue(mustJSON(content)),
		Display:    true,
		Details:    rawValue(mustJSON(details)),
		Timestamp:  6,
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func bigUser(t *testing.T, id string, chars int) domain.LhMessage {
	t.Helper()
	return userText(t, id, strings.Repeat("x", chars))
}

func TestConstantsAndSummarizerStrings(t *testing.T) {
	if KeepRecentTokens != 20_000 || CompactionReserveTokens != 16_384 || DefaultCompactionThresholdTokens != 150_000 ||
		SummaryToolResultTruncate != 2_000 || EstimatedImageChars != 4_800 {
		t.Fatal("compaction constants drifted")
	}
	if CompactedHistoryHeader != "[SESSION HISTORY COMPACTED] The transcript before this point was summarized to fit the context window; the summary below replaces it. Everything after this message is the verbatim recent transcript." {
		t.Fatalf("header = %q", CompactedHistoryHeader)
	}
	if SummarizerSystemPrompt != "You are the session-compaction summarizer for a tutoring agent. You receive the transcript span to summarize and write exactly the summary the instructions demand — nothing else, no preamble, no meta-commentary." {
		t.Fatalf("system prompt = %q", SummarizerSystemPrompt)
	}
}

func TestEstimateMessageTokens(t *testing.T) {
	// text "abcd" (4) + thinking "efgh" (4) + toolCall "abc" (3) + {"q":"x"} (9) = 20 => 5.
	assistant := assistantWith(t, "a1", "stop",
		map[string]any{"type": "text", "text": "abcd"},
		map[string]any{"type": "thinking", "thinking": "efgh"},
		map[string]any{"type": "toolCall", "id": "c1", "name": "abc", "arguments": map[string]any{"q": "x"}},
	)
	assistant.Usage = raw(t, map[string]any{"totalTokens": 9_999_999})
	if got := EstimateMessageTokens(assistant); got != 5 {
		t.Fatalf("assistant estimate = %d, want 5", got)
	}
	if got := EstimateMessageTokens(userText(t, "u1", "abcd")); got != 1 {
		t.Fatalf("user text estimate = %d, want 1", got)
	}
	// Image allowance is 4,800 chars => 1,200 tokens; text "abcd" + image => 4,804 => 1,201.
	imgUser := domain.LhMessage{ID: "u2", Role: domain.RoleUser, Content: raw(t, []any{
		map[string]any{"type": "text", "text": "abcd"},
		map[string]any{"type": "image", "data": "BASE64DATA", "mimeType": "image/png"},
	})}
	if got := EstimateMessageTokens(imgUser); got != 1_201 {
		t.Fatalf("image user estimate = %d, want 1201", got)
	}
	if got := EstimateMessageTokens(domain.LhMessage{}); got != 0 {
		t.Fatalf("empty message estimate = %d", got)
	}
}

func TestCalculateContextTokens(t *testing.T) {
	if got := CalculateContextTokens(Usage{TotalTokens: 42, Input: 1, Output: 2}); got != 42 {
		t.Fatalf("totalTokens wins: %d", got)
	}
	if got := CalculateContextTokens(Usage{Input: 10, Output: 5, CacheRead: 3, CacheWrite: 2}); got != 20 {
		t.Fatalf("field sum: %d", got)
	}
	if got := CalculateContextTokens(ParseUsage(nil)); got != 0 {
		t.Fatalf("empty usage = %d", got)
	}
}

func TestEstimateContextTokensAnchored(t *testing.T) {
	usageAssistant := func(id string, total int, stop string) domain.LhMessage {
		m := assistantText(t, id, "ok")
		m.Usage = raw(t, map[string]any{"input": total - 10, "output": 10, "cacheRead": 0, "cacheWrite": 0, "totalTokens": total})
		m.StopReason = stop
		return m
	}
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 400_000),
		usageAssistant("a1", 30_000, "toolUse"),
		userText(t, "u2", strings.Repeat("y", 4_000)),
	}
	est := EstimateContextTokens(msgs)
	if est.LastUsageIndex != 1 || est.UsageTokens != 30_000 || est.TrailingTokens != 1_000 || est.Tokens != 31_000 {
		t.Fatalf("anchored estimate = %+v", est)
	}

	// Skip aborted, error and zero-usage assistants while hunting the anchor.
	msgs = []domain.LhMessage{
		usageAssistant("a1", 30_000, "toolUse"),
		usageAssistant("a2", 99_999, "aborted"),
		usageAssistant("a3", 0, "toolUse"),
	}
	est = EstimateContextTokens(msgs)
	if est.LastUsageIndex != 0 || est.UsageTokens != 30_000 || est.TrailingTokens != EstimateMessageTokens(msgs[1])+EstimateMessageTokens(msgs[2]) {
		t.Fatalf("skip estimate = %+v", est)
	}
	if est.Tokens != 30_000+est.TrailingTokens {
		t.Fatalf("tokens = %d", est.Tokens)
	}

	// The newest compaction marker invalidates every older usage anchor.
	cm := marker("summary", map[string]any{"firstKeptMessageId": "u0", "tokensBefore": 500_000, "at": "t"})
	msgs = []domain.LhMessage{usageAssistant("a1", 500_000, "toolUse"), cm, userText(t, "u0", "kept")}
	est = EstimateContextTokens(msgs)
	if est.LastUsageIndex != -1 || est.UsageTokens != 0 {
		t.Fatalf("marker should invalidate anchor: %+v", est)
	}
	if est.Tokens != EstimateTokens(msgs) {
		t.Fatalf("unanchored tokens = %d, want %d", est.Tokens, EstimateTokens(msgs))
	}
}

func TestProjectedContextTokens(t *testing.T) {
	assistant := assistantText(t, "a1", "ok")
	assistant.Usage = raw(t, map[string]any{"totalTokens": 500})
	tail := userText(t, "u2", strings.Repeat("z", 400))
	// Anchored: usage + tail estimate, system prompt is already counted in usage.
	if got := ProjectedContextTokens([]domain.LhMessage{bigUser(t, "u0", 400_000), assistant, tail}, 100); got != 500+100 {
		t.Fatalf("anchored projected = %d, want 600", got)
	}

	// Unanchored: estimate over the flattened/cut projection plus system tokens.
	kept := userText(t, "kept", "hi")
	cm := marker("SUMMARY", map[string]any{"firstKeptMessageId": "kept", "tokensBefore": 1, "at": "t"})
	msgs := []domain.LhMessage{bigUser(t, "old", 40_000), kept, cm}
	if got := ProjectedContextTokens(msgs, 10); got >= 1_000 {
		t.Fatalf("projected = %d, pre-cut span must be dropped", got)
	}
	headText := "SUMMARY" // the test marker's stored content is the head text
	want := (len(headText)+3)/4 + (2+3)/4 + 10
	if got := ProjectedContextTokens(msgs, 10); got != want {
		t.Fatalf("projected = %d, want %d", got, want)
	}
	if got := SystemPromptTokens(strings.Repeat("a", 5)); got != 2 {
		t.Fatalf("SystemPromptTokens(5) = %d, want 2", got)
	}
}

func TestCutIndexBudgetAndOversizedResult(t *testing.T) {
	// 4,000 chars = 1,000 tokens each; budget 2,500 keeps from u1 onward.
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 4_000),
		bigUser(t, "u1", 4_000),
		bigUser(t, "u2", 4_000),
		bigUser(t, "u3", 4_000),
		userText(t, "recent", "hi"),
	}
	if got := CutIndex(msgs, 2_500); got != 1 {
		t.Fatalf("cut = %d, want 1", got)
	}
	if got := CutIndex(msgs[:1], 2_500); got != 0 {
		t.Fatalf("whole history within budget cut = %d, want 0", got)
	}
	if got := CutIndex(msgs); got != 0 {
		t.Fatalf("default budget cut = %d, want 0 (tail under 20k)", got)
	}

	// Oversized tool result: never split call/result, never land on result.
	call := assistantWith(t, "a_call", "toolUse", toolCall("c1", "quiz", map[string]any{"question": "Q?"}))
	res := resultFor(t, "c1", "quiz", strings.Repeat("r", 8_000)) // 2,000 tokens
	msgs = []domain.LhMessage{
		bigUser(t, "u0", 4_000),
		bigUser(t, "u1", 4_000),
		call,
		res,
		bigUser(t, "u3", 4_000),
		bigUser(t, "u4", 4_000),
	}
	// Walk from the end: u4 (1k) + u3 (1k) + res (2k) reaches 2,500 at res;
	// the nearest candidate at/after res is u3 (index 4), dropping the call+result.
	if got := CutIndex(msgs, 2_500); got != 4 {
		t.Fatalf("oversized result cut = %d, want 4", got)
	}

	// Pending question call (no result) always survives.
	msgs = []domain.LhMessage{
		bigUser(t, "u0", 16_000),
		bigUser(t, "u1", 16_000),
		bigUser(t, "u2", 16_000),
		call,
	}
	cut := CutIndex(msgs, 100)
	if cut > 3 {
		t.Fatalf("pending call dropped: cut = %d", cut)
	}
	if !containsID(msgs[cut:], "a_call") {
		t.Fatalf("pending call not kept: cut = %d", cut)
	}
}

func containsID(messages []domain.LhMessage, id string) bool {
	for _, m := range messages {
		if m.ID == id {
			return true
		}
	}
	return false
}

func TestCutIndexFailedAssistantsAndMetadataSweep(t *testing.T) {
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 16_000), // 4,000 tokens
		assistantWith(t, "a_tool", "toolUse", toolCall("call_big", "quiz", map[string]any{"question": "Q?"})),
		resultFor(t, "call_big", "quiz", strings.Repeat("r", 20_000)),
		failedAssistant(t, "a_fail", "error", ""),
	}
	if got := CutIndex(msgs, 4_000); got != 1 || msgs[got].ID != "a_tool" {
		t.Fatalf("trailing failed assistant cut = %d (%s), want 1 (a_tool)", got, msgs[got].ID)
	}

	// Aborted assistant with huge partial text neither consumes budget nor becomes the cut.
	msgs = []domain.LhMessage{
		bigUser(t, "u0", 16_000),
		bigUser(t, "u1", 8_000), // 2,000 tokens
		assistantWith(t, "a_tool", "toolUse", toolCall("call_small", "quiz", map[string]any{"question": "Q?"})),
		resultFor(t, "call_small", "quiz", "ok"),
		failedAssistant(t, "a_abort", "aborted", strings.Repeat("p", 40_000)),
	}
	if got := CutIndex(msgs, 2_000); got != 1 {
		t.Fatalf("aborted partial text cut = %d, want 1", got)
	}

	// Metadata sweep stops before a failed assistant and never lands on it.
	msgs = []domain.LhMessage{
		bigUser(t, "u0", 16_000),
		failedAssistant(t, "a_fail", "error", ""),
		planBlock("pb1"),
		bigUser(t, "u1", 16_000),
	}
	if got := CutIndex(msgs, 2_000); got != 2 {
		t.Fatalf("sweep cut = %d, want 2", got)
	}
	if msgs[CutIndex(msgs, 2_000)].ID == "a_fail" {
		t.Fatal("cut landed on failed assistant")
	}

	msgs = []domain.LhMessage{
		bigUser(t, "u0", 16_000),
		bigUser(t, "u1", 16_000),
		failedAssistant(t, "a_fail", "error", strings.Repeat("e", 20_000)),
		userText(t, "short", "hi"),
	}
	if got := CutIndex(msgs, 2_000); got != 1 {
		t.Fatalf("failed error text cut = %d, want 1", got)
	}
}

func TestCutIndexNoProgressAndChaining(t *testing.T) {
	if got := CutIndex([]domain.LhMessage{failedAssistant(t, "a_fail", "error", "")}, 100); got != 0 {
		t.Fatalf("all-failed cut = %d, want 0", got)
	}
	msgs := []domain.LhMessage{
		failedAssistant(t, "a_fail", "error", ""),
		failedAssistant(t, "a_abort", "aborted", "partial"),
	}
	if got := CutIndex(msgs, 100); got != 0 {
		t.Fatalf("all-failed suffix cut = %d, want 0", got)
	}

	// Chained cut starts at the previous kept boundary; empty tail candidates
	// return start, not an older index.
	prevFailed := failedAssistant(t, "a_prev_fail", "error", "")
	cm := marker("prev summary", map[string]any{"firstKeptMessageId": "a_prev_fail", "tokensBefore": 100_000, "at": "t"})
	msgs = []domain.LhMessage{bigUser(t, "u0", 8_000), prevFailed, cm, failedAssistant(t, "a_abort", "aborted", "partial")}
	if got := CutIndex(msgs, 100); got != 1 {
		t.Fatalf("chained cut = %d, want 1", got)
	}

	// A previous kept boundary prevents dropping history before it.
	kept := bigUser(t, "kept", 10_000) // 2,500 tokens
	tail1 := bigUser(t, "t1", 40_000)  // 10,000 tokens
	tail2 := bigUser(t, "t2", 40_000)  // 10,000 tokens
	cm = marker("prev", map[string]any{"firstKeptMessageId": kept.ID, "tokensBefore": 1, "at": "t"})
	msgs = []domain.LhMessage{bigUser(t, "u_old", 40_000), kept, tail1, tail2, cm}
	cut := CutIndex(msgs, 5_000)
	if cut < 1 {
		t.Fatalf("chained cut crossed previous kept boundary: %d", cut)
	}
	if cut != 3 {
		// walk: cm nil; tail2 10k >= 5k at i=3 -> nearest candidate >=3 is 3 (tail2).
		t.Fatalf("chained cut = %d, want 2 or 3 (must be >= kept index 1)", cut)
	}
}

func TestMarkerAndActiveCompaction(t *testing.T) {
	details := CompactionDetails{FirstKeptMessageID: "m9", TokensBefore: 180_000, Model: "openai:gpt-5.2", At: "2026-10-05T12:00:00.000Z"}
	m := NewCompactionMarker("  The learner knows X.  ", details)
	if m.Role != domain.RoleCustom || m.CustomType != domain.MarkerCompaction || !m.Display {
		t.Fatalf("marker shape = %+v", m)
	}
	if !strings.HasPrefix(m.ID, "msg_") {
		t.Fatalf("marker id = %q", m.ID)
	}
	content, ok := markerContent(m)
	if !ok || content != CompactedHistoryHeader+"\n\nThe learner knows X." {
		t.Fatalf("marker content = %q (ok %v)", content, ok)
	}
	if m.Timestamp <= 0 {
		t.Fatal("marker timestamp missing")
	}

	old := marker("old", map[string]any{"firstKeptMessageId": "m1", "tokensBefore": 1, "at": "t"})
	fresh := marker("fresh", map[string]any{"firstKeptMessageId": "m5", "tokensBefore": 2, "at": "t"})
	active := ActiveCompactionOf([]domain.LhMessage{old, userText(t, "x", "hi"), fresh})
	if active == nil || active.Details.FirstKeptMessageID != "m5" || active.Index != 2 {
		t.Fatalf("active = %+v", active)
	}
	broken := marker("s", map[string]any{"firstKeptMessageId": "m1", "tokensBefore": 1, "at": "t"})
	broken.Details = rawValue(`{}`)
	if got := ActiveCompactionOf([]domain.LhMessage{broken}); got != nil {
		t.Fatalf("malformed marker active = %+v", got)
	}

	messages := []domain.LhMessage{userText(t, "m1", "a"), userText(t, "m2", "b"), userText(t, "m3", "c")}
	if got := KeptIndexFor(messages, "m2"); got != 1 {
		t.Fatalf("KeptIndexFor = %d, want 1", got)
	}
	if got := KeptIndexFor(messages, "missing"); got != -1 {
		t.Fatalf("KeptIndexFor missing = %d, want -1", got)
	}
	activeMarker := NewCompactionMarker("s", CompactionDetails{FirstKeptMessageID: "m2", TokensBefore: 1, At: "t"})
	timeline := []domain.LhMessage{messages[0], messages[1], activeMarker}
	if kept, hasHead := EffectiveCut(timeline); kept != 1 || !hasHead {
		t.Fatalf("EffectiveCut = %d, %v", kept, hasHead)
	}
	missingMarker := NewCompactionMarker("s", CompactionDetails{FirstKeptMessageID: "zzz", TokensBefore: 1, At: "t"})
	if kept, hasHead := EffectiveCut([]domain.LhMessage{messages[0], missingMarker}); kept != 0 || hasHead {
		t.Fatalf("unresolved EffectiveCut = %d, %v", kept, hasHead)
	}
}

func TestSerializeForSummary(t *testing.T) {
	link := lhcontext.SerializeCitation(lhcontext.Citation{Version: 1, ChatID: "c", MessageID: "m", Text: "x y", Start: 0, End: 3})
	long := strings.Repeat("y", 5_000)
	msgs := []domain.LhMessage{
		userText(t, "u1", "hello "+link),
		assistantWith(t, "a1", "toolUse",
			map[string]any{"type": "text", "text": "lecture"},
			map[string]any{"type": "thinking", "thinking": "private thoughts"},
			toolCall("c1", "quiz", map[string]any{"q": "Q?"}),
		),
		resultMsg(t, "r1", "c1", "quiz", long, false, nil),
		resultMsg(t, "r2", "c2", "quiz", "boom", true, nil),
		planBlock("pb"),
		{ID: "side", Role: domain.RoleCustom, CustomType: domain.MarkerSideQuestion, Content: raw(t, "helper chat"), Timestamp: 1},
		{ID: "empty_side", Role: domain.RoleCustom, CustomType: domain.MarkerSideQuestion, Content: raw(t, ""), Timestamp: 1},
		{ID: "practice", Role: domain.RoleCustom, CustomType: domain.MarkerPracticeThinking, Content: raw(t, "Your thinking:\nstep"), Timestamp: 1},
		{ID: "next", Role: domain.RoleCustom, CustomType: domain.MarkerPracticeNext, Content: raw(t, "NEXT"), Timestamp: 1},
	}
	text := SerializeForSummary(msgs)
	for _, want := range []string{
		"[LEARNER] hello \n\n> Tutor quote:\n> x y",
		"[TUTOR] lecture\n(tool call quiz: {\"q\":\"Q?\"})",
		"[RESULT for quiz] ",
		"…[truncated]",
		"[RESULT for quiz (error)] boom",
		"[LEARNER–HELPER CONVERSATION] helper chat",
		"[SYSTEM NOTE] Your thinking:\nstep",
		"[SYSTEM NOTE] NEXT",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("serialized summary missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "private thoughts") {
		t.Fatal("thinking blocks must not serialize")
	}
	if strings.Contains(text, "lh-citation:") || strings.Contains(text, "plan-block") {
		t.Fatal("citation link or UI plan block leaked")
	}
	if strings.Count(text, "y") > 2_100 {
		t.Fatalf("long tool result not truncated (%d y)", strings.Count(text, "y"))
	}

	// Image-bearing learner content renders [image] without leaking base64.
	img := domain.LhMessage{ID: "u_img", Role: domain.RoleUser, Content: raw(t, []any{
		map[string]any{"type": "text", "text": "check"},
		map[string]any{"type": "image", "data": "BASE64DATA", "mimeType": "image/png"},
	})}
	imgText := SerializeForSummary([]domain.LhMessage{img})
	if !strings.Contains(imgText, "[LEARNER] check\n[image]") || strings.Contains(imgText, "BASE64DATA") {
		t.Fatalf("image serialization = %q", imgText)
	}
	// Legacy summary markers in the span serialize as system notes (not skipped).
	legacy := marker("LEGACY SUMMARY", map[string]any{"firstKeptMessageId": "missing", "tokensBefore": 1, "at": "t"})
	if got := SerializeForSummary([]domain.LhMessage{legacy}); !strings.Contains(got, "LEGACY SUMMARY") {
		t.Fatalf("legacy summary = %q", got)
	}
}

func TestBuildPromptVerbatim(t *testing.T) {
	got := BuildPrompt(PromptInput{SpanText: "TRANSCRIPT", PlanTreeText: ""})
	want := `You are compacting the earlier part of a tutoring session — writing the summary your future self will read INSTEAD of that transcript. Everything before the cut is replaced by what you write; everything after stays verbatim. The learner's transcript below labels the learner as [LEARNER], the tutoring agent as [TUTOR], tool traffic as [RESULT …]/[SYSTEM NOTE].

Write the summary with EXACTLY these sections, in this order:

## The learner's understanding
The most detailed picture you can give of what this learner knows and how that EVOLVED across the session: what they answered and how well (quiz outcomes, correct reasoning, mistakes), their stated or displayed confidence, misconceptions that surfaced, which were corrected and which still stand. This section carries the most weight — future teaching decisions hang on it.

## The teaching arc
How the session progressed: what was covered and in what order, which explanations landed and which didn't, how the learner responded, where the momentum went. Include probe-phase findings if present.

## The plan dependency tree
Reproduce the session's current plan tree verbatim from the structure below — do not drop nodes, edges, or statuses.

No plan tree exists in this session (nothing was persisted).

## The current moment
What is happening RIGHT NOW at the cut: any question or problem awaiting the learner's answer, any commitment the agent has made that a later turn must honor, and the immediate next step.

Rules: no praise, no filler, no speculation beyond the transcript. Every claim about the learner must be traceable to what they actually said or answered. Keep every identifier (proposition ids, node ids, file paths) exact.

TRANSCRIPT TO SUMMARIZE:

TRANSCRIPT`
	if got != want {
		t.Fatalf("prompt mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	withPlan := BuildPrompt(PromptInput{SpanText: "S", PlanTreeText: "- [current] A (a1)"})
	if !strings.Contains(withPlan, "\n\n- [current] A (a1)\n\n## The current moment") {
		t.Fatalf("plan section not interpolated: %q", withPlan)
	}
	if strings.Contains(withPlan, "No plan tree exists") {
		t.Fatal("fallback leaked with plan text")
	}
}

func TestPlanTreeToText(t *testing.T) {
	if got := PlanTreeToText(nil, nil); got != "" {
		t.Fatalf("nil tree text = %q", got)
	}
	if got := PlanTreeToText(&domain.PlanTree{Nodes: []domain.PlanNode{}}, nil); got != "" {
		t.Fatalf("empty tree text = %q", got)
	}
	tree := &domain.PlanTree{
		Nodes: []domain.PlanNode{
			{ID: "a", Title: "Alpha", Summary: "first"},
			{ID: "b", Title: "Beta"},
			{ID: "c", Title: "Gamma"},
		},
		Edges:   []domain.PlanEdge{{From: "a", To: "b"}, {From: "b", To: "missing"}},
		Version: 1,
	}
	msgs := []domain.LhMessage{
		assistantWith(t, "a1", "toolUse", toolCall("c1", "quiz", map[string]any{"nodeId": "a"})),
		assistantWith(t, "a2", "toolUse", toolCall("c2", "explain", map[string]any{"nodeId": "a"})),
		assistantWith(t, "a3", "toolUse", toolCall("c3", "explain", map[string]any{"nodeId": "b"})),
		assistantWith(t, "a4", "toolUse", toolCall("c4", "quiz", map[string]any{"nodeId": "unknown"})),
	}
	text := PlanTreeToText(tree, msgs)
	wantLines := []string{
		"- [visited] Alpha (a) — first",
		"- [current] Beta (b)",
		"- [upcoming] Gamma (c)",
		"- Alpha → Beta (a → b)",
	}
	if text != strings.Join(wantLines, "\n") {
		t.Fatalf("plan tree text =\n%s\nwant:\n%s", text, strings.Join(wantLines, "\n"))
	}
	// Revisit: a returns to current and is also visited? Desktop: runs [a,b,a] => current a, visited {a,b} but derivedNodeStatus current wins.
	revisit := []domain.LhMessage{
		assistantWith(t, "a1", "toolUse", toolCall("c1", "quiz", map[string]any{"nodeId": "a"})),
		assistantWith(t, "a2", "toolUse", toolCall("c2", "quiz", map[string]any{"nodeId": "b"})),
		assistantWith(t, "a3", "toolUse", toolCall("c3", "quiz", map[string]any{"nodeId": "a"})),
	}
	text = PlanTreeToText(tree, revisit)
	if !strings.HasPrefix(text, "- [current] Alpha (a) — first\n- [visited] Beta (b)\n- [upcoming] Gamma (c)") {
		t.Fatalf("revisit plan tree =\n%s", text)
	}
}

func TestPlanCompactionUnderThresholdAndNoProgress(t *testing.T) {
	msgs := []domain.LhMessage{userText(t, "u1", "hello")}
	if _, ok := PlanCompaction(msgs, PlanOptions{SystemPromptTokens: 10}); ok {
		t.Fatal("under-threshold record should not plan compaction")
	}
	if _, ok := PlanCompaction(msgs, PlanOptions{SystemPromptTokens: 10, ThresholdTokens: 1}); ok {
		t.Fatal("no-progress cut should not plan compaction")
	}
}

func TestPlanCompactionCutAndPrompt(t *testing.T) {
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 100_000), // 25k tokens
		bigUser(t, "u1", 100_000),
		bigUser(t, "u2", 100_000),
		bigUser(t, "u3", 100_000),
	}
	tree := &domain.PlanTree{Nodes: []domain.PlanNode{{ID: "n1", Title: "Node"}}, Edges: []domain.PlanEdge{}, Version: 1}
	plan, ok := PlanCompaction(msgs, PlanOptions{PlanTree: tree, ThresholdTokens: 100, ModelID: "openai-compatible:gpt"})
	if !ok {
		t.Fatal("expected compaction plan")
	}
	if plan.Cut != 3 || plan.FirstKeptMessageID != "u3" || plan.End != 4 || plan.TokensBefore != 100_000 || plan.Model != "openai-compatible:gpt" {
		t.Fatalf("plan = %+v", plan)
	}
	if !strings.Contains(plan.Prompt, "TRANSCRIPT TO SUMMARIZE:\n\n[LEARNER] xxxx") {
		t.Fatal("prompt missing span transcript")
	}
	if !strings.Contains(plan.Prompt, "- [upcoming] Node (n1)") {
		t.Fatal("prompt missing plan tree")
	}
	if strings.Contains(plan.Prompt, "u3") {
		t.Fatal("kept message must not be in the summarized span")
	}
}

func TestPlanCompactionAntiChurn(t *testing.T) {
	kept := bigUser(t, "u2", 100_000) // 25k tokens
	cm := marker("prev", map[string]any{"firstKeptMessageId": kept.ID, "tokensBefore": 100, "at": "t"})
	msgs := []domain.LhMessage{bigUser(t, "u0", 100_000), bigUser(t, "u1", 100_000), kept, cm}
	if _, ok := PlanCompaction(msgs, PlanOptions{ThresholdTokens: 100}); ok {
		t.Fatal("anti-churn guard failed: cut <= previous kept boundary must skip")
	}
}

func TestPlanCompactionChainedPriorSummary(t *testing.T) {
	u0 := bigUser(t, "u0", 100_000)
	u1 := bigUser(t, "u1", 4_000)
	u2 := bigUser(t, "u2", 4_000)
	u3 := bigUser(t, "u3", 100_000)
	priorContent := CompactedHistoryHeader + "\n\nPRIOR SUMMARY"
	cm := marker(priorContent, map[string]any{"firstKeptMessageId": "u1", "tokensBefore": 100, "at": "t"})
	older := marker("OLDER SUMMARY", map[string]any{"firstKeptMessageId": "u1", "tokensBefore": 50, "at": "t"})
	msgs := []domain.LhMessage{u0, u1, older, u2, u3, cm}
	plan, ok := PlanCompaction(msgs, PlanOptions{ThresholdTokens: 100})
	if !ok {
		t.Fatal("expected chained compaction plan")
	}
	if plan.Cut != 4 {
		t.Fatalf("chained cut = %d, want 4", plan.Cut)
	}
	if !strings.Contains(plan.Prompt, "[SYSTEM NOTE — prior compaction summary, still authoritative where not superseded]\n"+priorContent+"\n\n") {
		t.Fatal("prompt missing prior summary note")
	}
	if strings.Contains(plan.Prompt, "OLDER SUMMARY") {
		t.Fatal("prior summary must replace all summary markers in span")
	}
	if !strings.Contains(plan.Prompt, "xxxx") || strings.Count(plan.Prompt, "xxxx") < 2 {
		t.Fatal("span should include kept-boundary-to-cut messages")
	}
}

func TestCompactOrchestrationAppliesAtSnapshotEnd(t *testing.T) {
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 100_000),
		bigUser(t, "u1", 100_000),
		bigUser(t, "u2", 100_000),
		bigUser(t, "u3", 100_000),
	}
	fixed := time.Date(2026, 12, 25, 10, 0, 0, 123_000_000, time.UTC)
	calls := 0
	var gotPrompt, gotSystem string
	updated := append(append([]domain.LhMessage{}, msgs...), userText(t, "u_later", "learner acted during summary"))
	res, err := Compact(context.Background(), msgs, CompactOptions{
		ThresholdTokens: 100,
		ModelID:         "openai-compatible:gpt",
		Now:             func() time.Time { return fixed },
		CurrentMessages: func() []domain.LhMessage { return updated },
		Summarize: func(_ context.Context, prompt, system string) (string, string, error) {
			calls++
			gotPrompt, gotSystem = prompt, system
			return "  LEARNER SUMMARY  ", "stop", nil
		},
	})
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if calls != 1 || !res.Applied {
		t.Fatalf("calls=%d applied=%v", calls, res.Applied)
	}
	if gotPrompt != res.Plan.Prompt || gotSystem != SummarizerSystemPrompt {
		t.Fatal("summarizer prompt/system mismatch")
	}
	// Marker lands at the end of the summarized snapshot (index 4), before u_later.
	if len(res.Messages) != 6 {
		t.Fatalf("len(result) = %d, want 6", len(res.Messages))
	}
	markerMsg := res.Messages[4]
	if markerMsg.Role != domain.RoleCustom || markerMsg.CustomType != domain.MarkerCompaction || !markerMsg.Display {
		t.Fatalf("marker at snapshot end = %+v", markerMsg)
	}
	if res.Messages[5].ID != "u_later" {
		t.Fatalf("message appended during summary should ride after marker: %+v", res.Messages[5])
	}
	content, _ := markerContent(markerMsg)
	if content != CompactedHistoryHeader+"\n\nLEARNER SUMMARY" {
		t.Fatalf("marker content = %q", content)
	}
	var details CompactionDetails
	if err := json.Unmarshal(markerMsg.Details, &details); err != nil {
		t.Fatalf("details: %v", err)
	}
	if details.FirstKeptMessageID != "u3" || details.TokensBefore != 100_000 || details.Model != "openai-compatible:gpt" ||
		details.At != "2026-12-25T10:00:00.123Z" {
		t.Fatalf("details = %+v", details)
	}
	if markerMsg.Timestamp != fixed.UnixMilli() {
		t.Fatalf("marker timestamp = %d, want %d", markerMsg.Timestamp, fixed.UnixMilli())
	}
	if res.Summary != "LEARNER SUMMARY" {
		t.Fatalf("summary = %q", res.Summary)
	}
}

func TestCompactFailuresLeaveRecordUntouched(t *testing.T) {
	msgs := []domain.LhMessage{
		bigUser(t, "u0", 100_000),
		bigUser(t, "u1", 100_000),
		bigUser(t, "u2", 100_000),
		bigUser(t, "u3", 100_000),
	}
	base := CompactOptions{ThresholdTokens: 100}

	t.Run("summarizer error", func(t *testing.T) {
		boom := errors.New("provider down")
		res, err := Compact(context.Background(), msgs, withSummarize(base, func(context.Context, string, string) (string, string, error) {
			return "partial", "error", boom
		}))
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
		if res.Applied || len(res.Messages) != 0 {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("output limit", func(t *testing.T) {
		res, err := Compact(context.Background(), msgs, withSummarize(base, func(context.Context, string, string) (string, string, error) {
			return "partial summary", "length", nil
		}))
		if !errors.Is(err, ErrSummaryOutputLimit) || err.Error() != "Compaction summary hit the output limit and is incomplete" {
			t.Fatalf("err = %v", err)
		}
		if res.Applied || len(res.Messages) != 0 {
			t.Fatalf("partial output must not checkpoint: %+v", res)
		}
	})

	t.Run("empty summary", func(t *testing.T) {
		res, err := Compact(context.Background(), msgs, withSummarize(base, func(context.Context, string, string) (string, string, error) {
			return "   \n", "stop", nil
		}))
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if res.Applied || len(res.Messages) != len(msgs) {
			t.Fatalf("empty summary must leave record untouched: %+v", res)
		}
	})

	t.Run("under threshold skips summarizer", func(t *testing.T) {
		called := false
		res, err := Compact(context.Background(), []domain.LhMessage{userText(t, "u1", "hi")}, withSummarize(CompactOptions{
			ThresholdTokens: 100_000,
		}, func(context.Context, string, string) (string, string, error) {
			called = true
			return "s", "stop", nil
		}))
		if err != nil || res.Applied || called {
			t.Fatalf("res=%+v err=%v called=%v", res, err, called)
		}
	})

	t.Run("no progress skips summarizer", func(t *testing.T) {
		called := false
		small := []domain.LhMessage{userText(t, "u1", "hi"), userText(t, "u2", "there")}
		res, err := Compact(context.Background(), small, withSummarize(CompactOptions{ThresholdTokens: 1}, func(context.Context, string, string) (string, string, error) {
			called = true
			return "s", "stop", nil
		}))
		if err != nil || res.Applied || called || len(res.Messages) != 2 {
			t.Fatalf("res=%+v err=%v called=%v", res, err, called)
		}
	})
}

func withSummarize(base CompactOptions, fn SummarizeFunc) CompactOptions {
	base.Summarize = fn
	return base
}
