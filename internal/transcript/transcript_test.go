package transcript_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/transcript"
)

const ts = "2026-12-25T10:00:00.000Z"

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func toolCallBlock(id, name string, args map[string]any) map[string]any {
	return map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}
}

func assistantWith(id, stopReason string, blocks ...map[string]any) domain.LhMessage {
	content := make([]any, 0, len(blocks))
	for _, b := range blocks {
		content = append(content, b)
	}
	return domain.LhMessage{
		ID:         id,
		Role:       domain.RoleAssistant,
		Content:    mustJSON(content),
		API:        "openai-completions",
		Provider:   "openai",
		Model:      "gpt-test",
		StopReason: stopReason,
		Timestamp:  1700000000000,
	}
}

func assistantText(id, text string) domain.LhMessage {
	return assistantWith(id, "stop", textBlock(text))
}

func assistantFail(id, stopReason, errMsg string, blocks ...map[string]any) domain.LhMessage {
	m := assistantWith(id, stopReason, blocks...)
	m.ErrorMessage = errMsg
	return m
}

func userMsg(id, text string, attachmentIDs ...string) domain.LhMessage {
	return domain.LhMessage{
		ID:            id,
		Role:          domain.RoleUser,
		Content:       mustJSON(text),
		Timestamp:     1700000000000,
		AttachmentIDs: attachmentIDs,
	}
}

func toolResult(id, callID, toolName string, details any, isError bool) domain.LhMessage {
	m := domain.LhMessage{
		ID:         id,
		Role:       domain.RoleToolResult,
		ToolCallID: callID,
		ToolName:   toolName,
		Content:    mustJSON([]map[string]any{{"type": "text", "text": "result"}}),
		IsError:    isError,
		Timestamp:  1700000000000,
	}
	if details != nil {
		m.Details = mustJSON(details)
	}
	return m
}

func marker(id, customType, content string, details any) domain.LhMessage {
	m := domain.LhMessage{
		ID:         id,
		Role:       domain.RoleCustom,
		CustomType: customType,
		Content:    mustJSON(content),
		Display:    true,
		Timestamp:  1700000000000,
	}
	if details != nil {
		m.Details = mustJSON(details)
	}
	return m
}

func project(record *domain.ChatRecord, opts transcript.Options) domain.SessionSnapshot {
	return transcript.Project(record, opts)
}

func entriesOfKind(entries []domain.TranscriptEntry, kind string) []domain.TranscriptEntry {
	var out []domain.TranscriptEntry
	for _, e := range entries {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func summaryKinds(entries []domain.TranscriptEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Kind
	}
	return out
}

func assertKinds(t *testing.T, entries []domain.TranscriptEntry, want ...string) {
	t.Helper()
	got := summaryKinds(entries)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transcript kinds = %v, want %v", got, want)
	}
}

func requireJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func requireNotContains(t *testing.T, haystack string, needles ...string) {
	t.Helper()
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			t.Fatalf("serialized snapshot leaked %q: %s", needle, haystack)
		}
	}
}

func quizArgs(typ, nodeID, question, ctx string, options []map[string]any, multi bool, explanation string, correctAnswer any) map[string]any {
	args := map[string]any{
		"question":      question,
		"options":       options,
		"multiSelect":   multi,
		"explanation":   explanation,
		"correctAnswer": correctAnswer,
	}
	if typ != "" {
		args["type"] = typ
	}
	if nodeID != "" {
		args["nodeId"] = nodeID
	}
	if ctx != "" {
		args["details"] = ctx
	}
	return args
}

func explainArgs(typ, nodeID, question, committed, ctx string) map[string]any {
	args := map[string]any{
		"question":      question,
		"correctAnswer": committed,
	}
	if typ != "" {
		args["type"] = typ
	}
	if nodeID != "" {
		args["nodeId"] = nodeID
	}
	if ctx != "" {
		args["details"] = ctx
	}
	return args
}

func quizAnswerData(tool, qtype, question string, options []agent.OptionSnapshot, answers []agent.OptionAnswer, correct bool, explanation, readingThinking string) agent.QuestionAnswerData {
	return agent.QuestionAnswerData{
		Kind:            agent.KindQuiz,
		Tool:            tool,
		QuestionType:    qtype,
		QuestionText:    question,
		Options:         options,
		DontKnow:        false,
		Answers:         answers,
		Correct:         new(correct),
		CorrectIndices:  []int{1},
		Explanation:     new(explanation),
		ReadingThinking: readingThinking,
		AnsweredAt:      ts,
	}
}

func TestProjectEmptySession(t *testing.T) {
	record := &domain.ChatRecord{
		ID:        "sess_empty",
		Title:     "Empty",
		CreatedAt: ts,
		UpdatedAt: ts,
	}
	snap := project(record, transcript.Options{
		Revision:  3,
		Readiness: domain.Readiness{Ready: true},
	})
	if snap.Session.ID != "sess_empty" || snap.Session.Title != "Empty" {
		t.Fatalf("session = %+v", snap.Session)
	}
	if snap.Session.Kind != domain.KindTeach {
		t.Fatalf("kind = %q, want teach", snap.Session.Kind)
	}
	if snap.Session.Phase != "probe" {
		t.Fatalf("phase = %q, want probe", snap.Session.Phase)
	}
	if snap.Session.MessageCount != 0 || snap.Session.Busy || snap.Session.Compacting {
		t.Fatalf("summary = %+v", snap.Session)
	}
	if snap.Session.PendingQuestion || snap.Session.PendingProblem {
		t.Fatalf("pending flags = %+v", snap.Session)
	}
	if snap.Transcript == nil || len(snap.Transcript) != 0 {
		t.Fatalf("transcript = %#v, want empty non-nil", snap.Transcript)
	}
	if snap.PendingQuestions == nil || len(snap.PendingQuestions) != 0 {
		t.Fatalf("pendingQuestions = %#v, want empty non-nil", snap.PendingQuestions)
	}
	if snap.Attachments == nil || len(snap.Attachments) != 0 {
		t.Fatalf("attachments = %#v, want empty non-nil", snap.Attachments)
	}
	if snap.Plan != nil || snap.Practice != nil || snap.ActiveTurn != nil {
		t.Fatalf("optional pointers not nil: plan=%v practice=%v active=%v", snap.Plan, snap.Practice, snap.ActiveTurn)
	}
	if snap.Revision != 3 || !snap.Readiness.Ready {
		t.Fatalf("revision/readiness = %d %+v", snap.Revision, snap.Readiness)
	}
	if snap.CanRetry || snap.NextPracticeAvailable {
		t.Fatalf("flags = canRetry:%v next:%v", snap.CanRetry, snap.NextPracticeAvailable)
	}
	jsonText := requireJSON(t, snap)
	requireNotContains(t, jsonText, `"transcript":null`, `"pendingQuestions":null`, `"attachments":null`)
}

func TestTeachTranscriptProjection(t *testing.T) {
	treeV1 := domain.PlanTree{
		Nodes: []domain.PlanNode{
			{ID: "limits", Title: "Limits"},
			{ID: "chain-rule", Title: "Chain rule"},
		},
		Edges:   []domain.PlanEdge{{From: "limits", To: "chain-rule"}},
		Version: 1,
	}
	treeV2 := domain.PlanTree{
		Nodes: []domain.PlanNode{
			{ID: "limits", Title: "Limits"},
			{ID: "chain-rule", Title: "Chain rule"},
			{ID: "trig", Title: "Trig derivatives"},
		},
		Edges: []domain.PlanEdge{
			{From: "limits", To: "chain-rule"},
			{From: "chain-rule", To: "trig"},
		},
		Version: 1,
	}

	probeArgs := quizArgs("", "", "What is d(x^2)/dx?", "probe ctx",
		[]map[string]any{
			{"label": "2x", "value": "2x"},
			{"label": "x^2", "value": "x2"},
		},
		false, "power rule", "2x")
	probeAnswer := quizAnswerData("probe", "", "What is d(x^2)/dx?",
		[]agent.OptionSnapshot{{Index: 1, Label: "2x"}, {Index: 2, Label: "x^2"}},
		[]agent.OptionAnswer{{Label: "2x", Value: "2x", Index: 1}},
		true, "power rule", "")
	probeAnswer.Confidence = new(70)

	teachQuizArgs := quizArgs("check", "chain-rule", "What is d/dx sin(3x)?", "Think it through",
		[]map[string]any{
			{"label": "3cos(3x)", "value": "a"},
			{"label": "cos(3x)", "value": "b"},
			{"label": "-3cos(3x)", "value": "c"},
		},
		false, "chain rule", "a")
	teachQuizAnswer := quizAnswerData("quiz", "check", "What is d/dx sin(3x)?",
		[]agent.OptionSnapshot{{Index: 1, Label: "3cos(3x)"}, {Index: 2, Label: "cos(3x)"}, {Index: 3, Label: "-3cos(3x)"}},
		[]agent.OptionAnswer{{Label: "3cos(3x)", Value: "a", Index: 1}},
		true, "chain rule", "I think sine derivative cos then times 3")

	explainArgs := explainArgs("predict", "chain-rule", "Explain why.", "Because the inner derivative multiplies.", "")
	explainAnswer := agent.QuestionAnswerData{
		Kind:            agent.KindExplain,
		Tool:            "explain",
		QuestionType:    agent.QuestionTypePredict,
		QuestionText:    "Explain why.",
		Options:         []agent.OptionSnapshot{},
		DontKnow:        false,
		Answers:         []agent.OptionAnswer{},
		Text:            "my explanation",
		Committed:       "Because the inner derivative multiplies.",
		AnsweredAt:      ts,
		ReadingThinking: "",
	}

	record := &domain.ChatRecord{
		ID:        "sess_teach",
		Title:     "Derivatives",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindTeach,
		Tree:      &treeV2,
		Messages: []domain.LhMessage{
			userMsg("m_user_goal", "goal"),
			assistantWith("m_probe", "toolUse",
				textBlock("Let me probe you."),
				toolCallBlock("call_probe_1", "probe", probeArgs)),
			toolResult("m_res_probe", "call_probe_1", "probe", probeAnswer, false),
			assistantWith("m_done", "toolUse",
				toolCallBlock("call_done_1", "probe_done", map[string]any{
					"assessment": map[string]any{
						"strands": []map[string]any{{"strand": "derivatives", "assessment": "ok"}},
					},
				})),
			toolResult("m_res_done", "call_done_1", "probe_done", map[string]any{"ok": true}, false),
			assistantWith("m_plan1", "toolUse",
				toolCallBlock("call_plan_1", "plan_init", map[string]any{"mermaid": "graph TD\n  limits[Limits] --> chain-rule[Chain rule]"})),
			toolResult("m_res_plan1", "call_plan_1", "plan_init", map[string]any{"ok": true, "tree": treeV1}, false),
			assistantWith("m_teach", "toolUse",
				textBlock("Here is the chain rule."),
				toolCallBlock("call_quiz_1", "quiz", teachQuizArgs)),
			toolResult("m_res_quiz", "call_quiz_1", "quiz", teachQuizAnswer, false),
			assistantWith("m_explain", "toolUse",
				toolCallBlock("call_explain_1", "explain", explainArgs)),
			toolResult("m_res_explain", "call_explain_1", "explain", explainAnswer, false),
			assistantWith("m_plan2", "toolUse",
				textBlock("Good. Next plan rewrite."),
				toolCallBlock("call_plan_2", "plan_init", map[string]any{"mermaid": "graph TD\n  limits[Limits] --> chain-rule[Chain rule] --> trig[Trig derivatives]"})),
			toolResult("m_res_plan2", "call_plan_2", "plan_init", map[string]any{"ok": true, "tree": treeV2}, false),
			assistantText("m_final", "Now learn trig."),
			marker("m_handoff", domain.MarkerProbeHandoff, agent.HANDOFF_TEXT, map[string]any{"chatId": "sess_teach"}),
		},
	}

	snap := project(record, transcript.Options{Readiness: domain.Readiness{Ready: true}})
	assertKinds(t, snap.Transcript,
		"learner_message",
		"assistant_text",
		"question",
		"assistant_text",
		"reading_thinking",
		"question",
		"question",
		"assistant_text",
		"plan",
		"assistant_text",
	)

	if snap.Transcript[0].Text != "goal" || snap.Transcript[0].ID != "m_user_goal" {
		t.Fatalf("learner entry = %+v", snap.Transcript[0])
	}
	if snap.Transcript[1].Text != "Let me probe you." || snap.Transcript[1].Status != "complete" {
		t.Fatalf("assistant entry = %+v", snap.Transcript[1])
	}

	probeCard := snap.Transcript[2].Question
	if probeCard == nil {
		t.Fatal("probe question card missing")
	}
	if probeCard.ToolCallID != "call_probe_1" || probeCard.Tool != "probe" || probeCard.Kind != agent.KindQuiz {
		t.Fatalf("probe card identity = %+v", probeCard)
	}
	if probeCard.Phase != "probe" || probeCard.RevealRequired || probeCard.Pending {
		t.Fatalf("probe card flags = %+v", probeCard)
	}
	if got := []string{probeCard.Options[0].Label, probeCard.Options[1].Label}; !reflect.DeepEqual(got, []string{"2x", "x^2"}) {
		t.Fatalf("probe options = %v", got)
	}
	if probeCard.Explanation != "power rule" || !reflect.DeepEqual(probeCard.CorrectValues, []string{"2x"}) {
		t.Fatalf("answered probe hidden-now-visible fields = %+v", probeCard)
	}
	if probeCard.Answer == nil || !reflect.DeepEqual(probeCard.Answer.SelectedValues, []string{"2x"}) ||
		probeCard.Answer.Correct == nil || !*probeCard.Answer.Correct || probeCard.Answer.Confidence == nil || *probeCard.Answer.Confidence != 70 {
		t.Fatalf("probe answer = %+v", probeCard.Answer)
	}

	if snap.Transcript[3].Text != "Here is the chain rule." {
		t.Fatalf("teach assistant text = %+v", snap.Transcript[3])
	}
	if snap.Transcript[4].Kind != "reading_thinking" || snap.Transcript[4].Text != "I think sine derivative cos then times 3" {
		t.Fatalf("reading thinking entry = %+v", snap.Transcript[4])
	}

	quizCard := snap.Transcript[5].Question
	if quizCard == nil {
		t.Fatal("teach quiz card missing")
	}
	if quizCard.ToolCallID != "call_quiz_1" || quizCard.Tool != "quiz" || quizCard.Kind != agent.KindQuiz {
		t.Fatalf("quiz identity = %+v", quizCard)
	}
	if quizCard.QuestionType != agent.QuestionTypeCheck || quizCard.Phase != "teach" || !quizCard.RevealRequired || quizCard.Pending {
		t.Fatalf("quiz flags = %+v", quizCard)
	}
	if quizCard.NodeID != "chain-rule" || quizCard.Context != "Think it through" {
		t.Fatalf("quiz node/context = %+v", quizCard)
	}
	if quizCard.Explanation != "chain rule" || !reflect.DeepEqual(quizCard.CorrectValues, []string{"a"}) {
		t.Fatalf("quiz answered fields = %+v", quizCard)
	}
	if quizCard.Answer == nil || !reflect.DeepEqual(quizCard.Answer.SelectedValues, []string{"a"}) ||
		quizCard.Answer.ReadingThinking != "I think sine derivative cos then times 3" {
		t.Fatalf("quiz answer = %+v", quizCard.Answer)
	}

	explainCard := snap.Transcript[6].Question
	if explainCard == nil {
		t.Fatal("explain card missing")
	}
	if explainCard.ToolCallID != "call_explain_1" || explainCard.Tool != "explain" || explainCard.Kind != agent.KindExplain {
		t.Fatalf("explain identity = %+v", explainCard)
	}
	if explainCard.Phase != "teach" || explainCard.RevealRequired || explainCard.Pending {
		t.Fatalf("explain flags = %+v", explainCard)
	}
	if explainCard.CommittedAnswer != "Because the inner derivative multiplies." || explainCard.Explanation != "" || explainCard.CorrectValues != nil {
		t.Fatalf("explain answered fields = %+v", explainCard)
	}
	if explainCard.Answer == nil || explainCard.Answer.Text != "my explanation" {
		t.Fatalf("explain answer = %+v", explainCard.Answer)
	}

	if snap.Transcript[7].Text != "Good. Next plan rewrite." {
		t.Fatalf("second plan assistant text = %+v", snap.Transcript[7])
	}
	planEntry := snap.Transcript[8]
	if planEntry.Kind != "plan" || planEntry.Plan == nil {
		t.Fatalf("plan entry = %+v", planEntry)
	}
	if !reflect.DeepEqual(*planEntry.Plan, treeV2) {
		t.Fatalf("inline plan = %+v, want %+v", *planEntry.Plan, treeV2)
	}
	if snap.Transcript[9].Text != "Now learn trig." {
		t.Fatalf("final assistant text = %+v", snap.Transcript[9])
	}

	if got := len(entriesOfKind(snap.Transcript, "plan")); got != 1 {
		t.Fatalf("inline plan entries = %d, want 1", got)
	}
	if len(entriesOfKind(snap.Transcript, "question")) != 3 {
		t.Fatalf("question entries = %d, want 3", len(entriesOfKind(snap.Transcript, "question")))
	}
	if snap.Plan == nil || !reflect.DeepEqual(*snap.Plan, treeV2) {
		t.Fatalf("snapshot plan = %+v, want %+v", snap.Plan, treeV2)
	}
	if snap.Session.Phase != "teach" {
		t.Fatalf("phase = %q, want teach", snap.Session.Phase)
	}
	if snap.Session.MessageCount != len(record.Messages) {
		t.Fatalf("message count = %d, want %d", snap.Session.MessageCount, len(record.Messages))
	}
	if snap.Session.PendingQuestion || snap.Session.PendingProblem || snap.Session.Busy || snap.Session.Compacting {
		t.Fatalf("summary flags = %+v", snap.Session)
	}
	if len(snap.PendingQuestions) != 0 {
		t.Fatalf("pending questions = %+v", snap.PendingQuestions)
	}
	if snap.Practice != nil {
		t.Fatalf("practice = %+v, want nil for teach", snap.Practice)
	}
	if snap.CanRetry || snap.NextPracticeAvailable {
		t.Fatalf("canRetry=%v next=%v", snap.CanRetry, snap.NextPracticeAvailable)
	}

	// Pure and deterministic.
	if a, b := requireJSON(t, snap), requireJSON(t, project(record, transcript.Options{Readiness: domain.Readiness{Ready: true}})); a != b {
		t.Fatalf("projection is not deterministic:\n%s\n%s", a, b)
	}
}

func TestPendingQuestionsHiddenUntilSubmit(t *testing.T) {
	quiz := quizArgs("check", "n1", "Pick the right one", "ctx",
		[]map[string]any{
			{"label": "First", "value": "a"},
			{"label": "Second", "value": "b"},
			{"label": "Third", "value": "c"},
		},
		false, "SECRET_EXPLANATION_TEXT", "a")
	explain := explainArgs("check", "n1", "Explain it", "SECRET_COMMITTED_ANSWER", "")
	ask := map[string]any{
		"question": "Which pace?",
		"options": []map[string]any{
			{"label": "Fast", "value": "fast", "description": "Go quickly"},
			{"label": "Slow", "value": "slow", "description": "Take time"},
		},
		"multiSelect": false,
	}

	base := domain.ChatRecord{
		ID:        "sess_pending",
		Title:     "Pending",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindTeach,
		Messages: []domain.LhMessage{
			userMsg("m_u", "start"),
			assistantWith("m_done", "toolUse", toolCallBlock("call_pdone", "probe_done", map[string]any{
				"assessment": map[string]any{"strands": []map[string]any{{"strand": "s", "assessment": "a"}}},
			})),
			toolResult("m_done_res", "call_pdone", "probe_done", map[string]any{"ok": true}, false),
			assistantWith("m_a", "toolUse",
				textBlock("Two checks."),
				toolCallBlock("call_q1", "quiz", quiz),
				toolCallBlock("call_q2", "explain", explain),
				toolCallBlock("call_q3", "ask_user_question", ask)),
		},
	}

	snap := project(&base, transcript.Options{})
	assertKinds(t, snap.Transcript, "learner_message", "assistant_text")
	if len(snap.PendingQuestions) != 3 {
		t.Fatalf("pending questions = %d, want 3", len(snap.PendingQuestions))
	}
	if !snap.Session.PendingQuestion || snap.Session.PendingProblem {
		t.Fatalf("pending summary flags = %+v", snap.Session)
	}
	// Pending cards are ordered by call order.
	if got := []string{snap.PendingQuestions[0].ToolCallID, snap.PendingQuestions[1].ToolCallID, snap.PendingQuestions[2].ToolCallID}; !reflect.DeepEqual(got, []string{"call_q1", "call_q2", "call_q3"}) {
		t.Fatalf("pending order = %v", got)
	}

	q1 := snap.PendingQuestions[0]
	if q1.Tool != "quiz" || q1.Kind != agent.KindQuiz || q1.QuestionType != agent.QuestionTypeCheck {
		t.Fatalf("q1 identity = %+v", q1)
	}
	if q1.Phase != "teach" || !q1.RevealRequired || !q1.Pending || q1.Phase == "" {
		t.Fatalf("q1 flags = %+v", q1)
	}
	if q1.OccurrenceKey != "call_q1" || q1.NodeID != "n1" || q1.Context != "ctx" {
		t.Fatalf("q1 key/node/context = %+v", q1)
	}
	if got := []string{q1.Options[0].Label, q1.Options[1].Label, q1.Options[2].Label}; !reflect.DeepEqual(got, []string{"First", "Second", "Third"}) {
		t.Fatalf("q1 options must be authored order, got %v", got)
	}
	if got := []string{q1.Options[0].Value, q1.Options[1].Value, q1.Options[2].Value}; !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("q1 option values = %v", got)
	}
	if q1.Answer != nil || q1.Explanation != "" || q1.CommittedAnswer != "" || q1.CorrectValues != nil {
		t.Fatalf("q1 pending hidden fields leaked: %+v", q1)
	}

	q2 := snap.PendingQuestions[1]
	if q2.Tool != "explain" || q2.Kind != agent.KindExplain || q2.Phase != "teach" || !q2.RevealRequired || !q2.Pending {
		t.Fatalf("q2 = %+v", q2)
	}
	if q2.Options == nil || len(q2.Options) != 0 {
		t.Fatalf("q2 options = %#v, want empty non-nil", q2.Options)
	}
	if q2.Answer != nil || q2.Explanation != "" || q2.CommittedAnswer != "" || q2.CorrectValues != nil {
		t.Fatalf("q2 pending hidden fields leaked: %+v", q2)
	}

	q3 := snap.PendingQuestions[2]
	if q3.Tool != "ask_user_question" || q3.Kind != agent.KindAsk || q3.Mode != agent.ModeSingleSelect {
		t.Fatalf("q3 = %+v", q3)
	}
	if q3.RevealRequired || !q3.Pending || q3.Pending == false || q3.Answer != nil {
		t.Fatalf("q3 flags = %+v", q3)
	}
	if len(q3.Options) != 2 || q3.Options[0].Description != "Go quickly" || q3.Options[1].Description != "Take time" {
		t.Fatalf("q3 options = %+v", q3.Options)
	}
	for i, card := range snap.PendingQuestions {
		if card.Phase != "teach" {
			t.Fatalf("pending card %d phase = %q", i, card.Phase)
		}
		if card.Answer != nil || card.Explanation != "" || card.CommittedAnswer != "" || card.CorrectValues != nil {
			t.Fatalf("pending card %d leaked hidden fields: %+v", i, card)
		}
	}

	jsonText := requireJSON(t, snap)
	requireNotContains(t, jsonText,
		"SECRET_EXPLANATION_TEXT",
		"SECRET_COMMITTED_ANSWER",
		`"explanation"`,
		`"committedAnswer"`,
		`"correctValues"`,
		`"modelSolution"`,
		`"answer"`,
		`"correctAnswer"`,
	)

	// One sibling answered while its siblings remain pending: the answered
	// card moves into the transcript at its call position; the rest stay
	// pending and are not duplicated.
	answered := quizAnswerData("quiz", "check", "Pick the right one",
		[]agent.OptionSnapshot{{Index: 1, Label: "First"}, {Index: 2, Label: "Second"}, {Index: 3, Label: "Third"}},
		[]agent.OptionAnswer{{Label: "First", Value: "a", Index: 1}},
		true, "SECRET_EXPLANATION_TEXT", "sibling reading")
	mixed := base
	mixed.Messages = append(append([]domain.LhMessage{}, base.Messages...), toolResult("m_ans_q1", "call_q1", "quiz", answered, false))
	mixedSnap := project(&mixed, transcript.Options{})
	assertKinds(t, mixedSnap.Transcript, "learner_message", "assistant_text", "reading_thinking", "question")
	answeredEntry := mixedSnap.Transcript[3]
	if answeredEntry.Question == nil || answeredEntry.Question.Pending || answeredEntry.Question.ToolCallID != "call_q1" {
		t.Fatalf("answered sibling entry = %+v", answeredEntry)
	}
	if answeredEntry.Question.Explanation != "SECRET_EXPLANATION_TEXT" ||
		!reflect.DeepEqual(answeredEntry.Question.CorrectValues, []string{"a"}) ||
		answeredEntry.Question.Answer == nil || !reflect.DeepEqual(answeredEntry.Question.Answer.SelectedValues, []string{"a"}) {
		t.Fatalf("answered sibling fields = %+v", answeredEntry.Question)
	}
	if len(mixedSnap.PendingQuestions) != 2 {
		t.Fatalf("pending after one sibling answered = %d, want 2", len(mixedSnap.PendingQuestions))
	}
	if mixedSnap.PendingQuestions[0].ToolCallID != "call_q2" || mixedSnap.PendingQuestions[1].ToolCallID != "call_q3" {
		t.Fatalf("pending sibling order = %+v", mixedSnap.PendingQuestions)
	}
	// Reading thinking is attached before the answered question, not for pending.
	if mixedSnap.Transcript[2].Text != "sibling reading" {
		t.Fatalf("reading thinking = %+v", mixedSnap.Transcript[2])
	}
}

func TestQuestionKindsAnsweredAndMultiSelect(t *testing.T) {
	multiArgs := quizArgs("", "", "Select both", "",
		[]map[string]any{
			{"label": "Alpha", "value": "a"},
			{"label": "Beta", "value": "b"},
			{"label": "Gamma", "value": "g"},
		},
		true, "both are right", []string{"a", "b"})
	multiAnswer := agent.QuestionAnswerData{
		Kind:           agent.KindQuiz,
		Tool:           "probe",
		QuestionText:   "Select both",
		Options:        []agent.OptionSnapshot{{Index: 1, Label: "Alpha"}, {Index: 2, Label: "Beta"}, {Index: 3, Label: "Gamma"}},
		DontKnow:       false,
		Answers:        []agent.OptionAnswer{{Label: "Alpha", Value: "a", Index: 1}, {Label: "Beta", Value: "b", Index: 2}},
		Correct:        new(true),
		CorrectIndices: []int{1, 2},
		Explanation:    new("both are right"),
		AnsweredAt:     ts,
	}
	askArgs := map[string]any{
		"question": "Which pace?",
		"options": []map[string]any{
			{"label": "Fast", "value": "fast", "description": "Go quickly"},
			{"label": "Slow", "value": "slow", "description": "Take time"},
		},
		"multiSelect": false,
	}
	askAnswer := agent.QuestionAnswerData{
		Kind:         agent.KindAsk,
		Tool:         "ask_user_question",
		QuestionText: "Which pace?",
		Options:      []agent.OptionSnapshot{{Index: 1, Label: "Fast"}, {Index: 2, Label: "Slow"}},
		DontKnow:     false,
		Answers:      []agent.OptionAnswer{{Label: "Fast", Value: "fast", Index: 1}},
		Other:        "Custom path",
		Thinking:     "because reasons",
		AnsweredAt:   ts,
	}
	freeAskArgs := map[string]any{"question": "Anything else?"}

	record := &domain.ChatRecord{
		ID:        "sess_ask",
		Title:     "Kinds",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindTeach,
		Messages: []domain.LhMessage{
			userMsg("m_u", "start"),
			assistantWith("m_multi", "toolUse", toolCallBlock("call_multi", "probe", multiArgs)),
			toolResult("m_r_multi", "call_multi", "probe", multiAnswer, false),
			assistantWith("m_ask", "toolUse", toolCallBlock("call_ask", "ask_user_question", askArgs)),
			toolResult("m_r_ask", "call_ask", "ask_user_question", askAnswer, false),
			assistantWith("m_free", "toolUse", toolCallBlock("call_free", "ask_user_question", freeAskArgs)),
		},
	}
	snap := project(record, transcript.Options{})
	assertKinds(t, snap.Transcript, "learner_message", "question", "question")
	if snap.Session.Phase != "probe" {
		t.Fatalf("phase = %q, want probe", snap.Session.Phase)
	}
	questions := entriesOfKind(snap.Transcript, "question")
	multi := questions[0].Question
	if multi == nil {
		t.Fatal("multi-select question missing")
	}
	if multi.ToolCallID != "call_multi" || multi.Tool != "probe" || multi.Kind != agent.KindQuiz {
		t.Fatalf("multi identity = %+v", multi)
	}
	if multi.Mode != agent.ModeMultiSelect || !multi.MultiSelect || multi.Pending || multi.RevealRequired {
		t.Fatalf("multi flags = %+v", multi)
	}
	if got := []string{multi.Options[0].Label, multi.Options[1].Label, multi.Options[2].Label}; !reflect.DeepEqual(got, []string{"Alpha", "Beta", "Gamma"}) {
		t.Fatalf("multi authored options = %v", got)
	}
	if multi.Explanation != "both are right" || !reflect.DeepEqual(multi.CorrectValues, []string{"a", "b"}) {
		t.Fatalf("multi answered fields = %+v", multi)
	}
	if multi.Answer == nil || !reflect.DeepEqual(multi.Answer.SelectedValues, []string{"a", "b"}) ||
		len(multi.Answer.Selected) != 2 || multi.Answer.Correct == nil || !*multi.Answer.Correct {
		t.Fatalf("multi answer = %+v", multi.Answer)
	}

	ask := questions[1].Question
	if ask == nil {
		t.Fatal("ask question missing")
	}
	if ask.Tool != "ask_user_question" || ask.Kind != agent.KindAsk || ask.Mode != agent.ModeSingleSelect {
		t.Fatalf("ask identity = %+v", ask)
	}
	if ask.Pending || ask.RevealRequired || ask.Explanation != "" || ask.CommittedAnswer != "" || ask.CorrectValues != nil {
		t.Fatalf("ask answered hidden fields = %+v", ask)
	}
	if len(ask.Options) != 2 || ask.Options[0].Description != "Go quickly" {
		t.Fatalf("ask options = %+v", ask.Options)
	}
	if ask.Answer == nil || !reflect.DeepEqual(ask.Answer.SelectedValues, []string{"fast"}) ||
		ask.Answer.Other != "Custom path" || ask.Answer.Thinking != "because reasons" ||
		ask.Answer.Correct != nil || ask.Answer.Confidence != nil {
		t.Fatalf("ask answer = %+v", ask.Answer)
	}

	if len(snap.PendingQuestions) != 1 {
		t.Fatalf("pending questions = %+v, want 1", snap.PendingQuestions)
	}
	free := snap.PendingQuestions[0]
	if free.ToolCallID != "call_free" || free.Tool != "ask_user_question" || free.Kind != agent.KindAsk {
		t.Fatalf("free ask = %+v", free)
	}
	if free.Mode != agent.ModeText || free.Options == nil || len(free.Options) != 0 || !free.Pending || free.Answer != nil {
		t.Fatalf("free ask mode/options = %+v", free)
	}
	if !snap.Session.PendingQuestion {
		t.Fatal("pendingQuestion flag must be true")
	}
}

func TestOccurrenceKeyCollisionStableAndPairing(t *testing.T) {
	probe1 := quizArgs("", "", "Q1", "",
		[]map[string]any{{"label": "A1", "value": "a1"}, {"label": "B1", "value": "b1"}},
		false, "explain 1", "a1")
	probe2 := quizArgs("", "", "Q2", "",
		[]map[string]any{{"label": "A2", "value": "a2"}, {"label": "B2", "value": "b2"}},
		false, "explain 2", "b2")
	probe3 := quizArgs("", "", "Q3", "",
		[]map[string]any{{"label": "A3", "value": "a3"}, {"label": "B3", "value": "b3"}},
		false, "explain 3", "a3")
	ans1 := quizAnswerData("probe", "", "Q1",
		[]agent.OptionSnapshot{{Index: 1, Label: "A1"}, {Index: 2, Label: "B1"}},
		[]agent.OptionAnswer{{Label: "A1", Value: "a1", Index: 1}}, true, "explain 1", "")
	ans2 := quizAnswerData("probe", "", "Q2",
		[]agent.OptionSnapshot{{Index: 1, Label: "A2"}, {Index: 2, Label: "B2"}},
		[]agent.OptionAnswer{{Label: "B2", Value: "b2", Index: 2}}, true, "explain 2", "")
	ans3 := quizAnswerData("probe", "", "Q3",
		[]agent.OptionSnapshot{{Index: 1, Label: "A3"}, {Index: 2, Label: "B3"}},
		[]agent.OptionAnswer{{Label: "A3", Value: "a3", Index: 1}}, true, "explain 3", "")

	record := &domain.ChatRecord{
		ID:        "sess_occ",
		Title:     "Occurrence",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindTeach,
		Messages: []domain.LhMessage{
			userMsg("m_u", "go"),
			assistantWith("m_a", "toolUse", toolCallBlock("call_0", "probe", probe1)),
			toolResult("m_r1", "call_0", "probe", ans1, false),
			assistantWith("m_b", "toolUse", toolCallBlock("call_0", "probe", probe2)),
			toolResult("m_r2", "call_0", "probe", ans2, false),
			assistantWith("m_c", "toolUse", toolCallBlock("call_unique", "probe", probe3)),
			toolResult("m_r3", "call_unique", "probe", ans3, false),
		},
	}
	snap := project(record, transcript.Options{})
	assertKinds(t, snap.Transcript, "learner_message", "question", "question", "question")
	keys := make([]string, 0, 3)
	for _, e := range entriesOfKind(snap.Transcript, "question") {
		keys = append(keys, e.Question.OccurrenceKey)
	}
	wantKeys := []string{`["m_a",0,"call_0"]`, `["m_b",0,"call_0"]`, "call_unique"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("occurrence keys = %v, want %v", keys, wantKeys)
	}
	questions := entriesOfKind(snap.Transcript, "question")
	if questions[0].Question.Question != "Q1" || questions[1].Question.Question != "Q2" || questions[2].Question.Question != "Q3" {
		t.Fatalf("paired questions = %+v", questions)
	}
	if got := questions[0].Question.Answer.SelectedValues; !reflect.DeepEqual(got, []string{"a1"}) {
		t.Fatalf("Q1 selected = %v", got)
	}
	if got := questions[1].Question.Answer.SelectedValues; !reflect.DeepEqual(got, []string{"b2"}) {
		t.Fatalf("Q2 selected = %v", got)
	}

	// Identical keys across reopen/projection.
	snap2 := project(record, transcript.Options{})
	keys2 := make([]string, 0, 3)
	for _, e := range entriesOfKind(snap2.Transcript, "question") {
		keys2 = append(keys2, e.Question.OccurrenceKey)
	}
	if !reflect.DeepEqual(keys, keys2) {
		t.Fatalf("occurrence keys changed across projection: %v vs %v", keys, keys2)
	}
	if a, b := requireJSON(t, snap), requireJSON(t, snap2); a != b {
		t.Fatalf("snapshot changed across reopen:\n%s\n%s", a, b)
	}
}

func problemArgs(statement, solution string) map[string]any {
	return map[string]any{
		"statement":     statement,
		"mode":          "recall",
		"modelSolution": solution,
	}
}

func concludeArgs(outcome string) map[string]any {
	return map[string]any{
		"outcome":   outcome,
		"verdict":   "verdict",
		"rung":      nil,
		"missClass": nil,
		"retest":    false,
	}
}

func TestPracticeProjectionLifecycle(t *testing.T) {
	record := &domain.ChatRecord{
		ID:        "sess_practice",
		Title:     "Practice",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindPractice,
		Messages: []domain.LhMessage{
			userMsg("m_pu", "Give me a problem"),
			assistantWith("m_p1", "toolUse",
				textBlock("Here is one."),
				toolCallBlock("call_prob_1", "problem", problemArgs("Compute 2+2", "SECRET_SOLUTION_1"))),
			toolResult("m_pr1", "call_prob_1", "problem", nil, false),
			marker("m_think1", domain.MarkerPracticeThinking, agent.THINKING_LABEL+":\nI think 4", map[string]any{
				"problemCallId": "call_prob_1",
				"text":          "I think 4",
			}),
		},
	}

	snap := project(record, transcript.Options{})
	assertKinds(t, snap.Transcript, "learner_message", "assistant_text", "practice_problem", "practice_thinking")
	if snap.Session.Kind != domain.KindPractice || snap.Session.Phase != "practice" {
		t.Fatalf("practice summary = %+v", snap.Session)
	}
	if !snap.Session.PendingProblem || snap.Session.PendingQuestion {
		t.Fatalf("practice pending flags = %+v", snap.Session)
	}
	if snap.Practice == nil || snap.Practice.ActiveProblemCallID != "call_prob_1" || snap.Practice.Paused {
		t.Fatalf("practice view = %+v", snap.Practice)
	}
	if snap.NextPracticeAvailable {
		t.Fatal("nextPracticeAvailable must be false while a problem is active")
	}
	card := snap.Transcript[2].Practice
	if card == nil {
		t.Fatal("practice card missing")
	}
	if card.ProblemCallID != "call_prob_1" || card.Statement != "Compute 2+2" || card.Concluded || card.Outcome != "" || card.ModelSolution != "" {
		t.Fatalf("active problem card = %+v", card)
	}
	if snap.Transcript[3].Text != "I think 4" {
		t.Fatalf("practice thinking text = %q, want I think 4", snap.Transcript[3].Text)
	}
	pendingJSON := requireJSON(t, snap)
	requireNotContains(t, pendingJSON, "SECRET_SOLUTION_1", `"modelSolution"`)

	// Add a clean conclude call/result plus closing prose.
	record.Messages = append(record.Messages,
		assistantWith("m_c1", "toolUse",
			textBlock("Nice work."),
			toolCallBlock("call_conc_1", "conclude", concludeArgs("solved"))),
		toolResult("m_cr1", "call_conc_1", "conclude", nil, false),
	)
	concluded := project(record, transcript.Options{})
	assertKinds(t, concluded.Transcript, "learner_message", "assistant_text", "practice_problem", "practice_thinking", "assistant_text")
	card = concluded.Transcript[2].Practice
	if card == nil || !card.Concluded || card.Outcome != "solved" || card.ModelSolution != "SECRET_SOLUTION_1" {
		t.Fatalf("concluded problem card = %+v", card)
	}
	if concluded.Session.PendingProblem {
		t.Fatalf("pendingProblem after conclude = %+v", concluded.Session)
	}
	if concluded.Practice == nil || concluded.Practice.ActiveProblemCallID != "" || !concluded.Practice.Paused {
		t.Fatalf("practice view after conclude = %+v", concluded.Practice)
	}
	if !concluded.NextPracticeAvailable {
		t.Fatal("nextPracticeAvailable must be true after conclude with no active turn")
	}
	if jsonText := requireJSON(t, concluded); !strings.Contains(jsonText, "SECRET_SOLUTION_1") {
		t.Fatalf("concluded snapshot must reveal model solution: %s", jsonText)
	}

	// With an active turn, Next is not available.
	activeSnap := project(record, transcript.Options{ActiveTurn: &domain.ActiveTurnView{
		TurnID: "turn_next", SessionID: "sess_practice", Status: "running", StartedAt: ts,
	}})
	if activeSnap.NextPracticeAvailable {
		t.Fatal("nextPracticeAvailable must be false while a turn is active")
	}

	// practice-next clears pause but keeps historical cards.
	record.Messages = append(record.Messages,
		marker("m_next", domain.MarkerPracticeNext, agent.NEXT_PROBLEM_TEXT, map[string]any{}),
	)
	afterNext := project(record, transcript.Options{})
	assertKinds(t, afterNext.Transcript, "learner_message", "assistant_text", "practice_problem", "practice_thinking", "assistant_text")
	if afterNext.Practice == nil || afterNext.Practice.Paused || afterNext.Practice.ActiveProblemCallID != "" {
		t.Fatalf("practice view after next = %+v", afterNext.Practice)
	}
	if afterNext.NextPracticeAvailable {
		t.Fatal("nextPracticeAvailable must be false after practice-next while no new problem is posed")
	}
	hist := afterNext.Transcript[2].Practice
	if hist == nil || !hist.Concluded || hist.Outcome != "solved" || hist.ModelSolution != "SECRET_SOLUTION_1" {
		t.Fatalf("historical card changed after practice-next: %+v", hist)
	}

	// A second problem then dismissal via marker + synthesized conclude pair.
	record.Messages = append(record.Messages,
		assistantWith("m_p2", "toolUse", toolCallBlock("call_prob_2", "problem", problemArgs("Compute 3+3", "SECRET_SOLUTION_2"))),
		toolResult("m_pr2", "call_prob_2", "problem", nil, false),
		marker("m_dismiss", domain.MarkerProblemDismissed, "", map[string]any{"problemCallId": "call_prob_2"}),
	)
	dismissPair := agent.ConcludedByDismissalPair("call_prob_2", time.Date(2026, 12, 25, 10, 0, 5, 0, time.UTC))
	record.Messages = append(record.Messages, dismissPair...)

	finalSnap := project(record, transcript.Options{})
	assertKinds(t, finalSnap.Transcript,
		"learner_message", "assistant_text", "practice_problem", "practice_thinking", "assistant_text",
		"practice_problem",
	)
	problems := entriesOfKind(finalSnap.Transcript, "practice_problem")
	if len(problems) != 2 {
		t.Fatalf("practice problem entries = %d, want 2", len(problems))
	}
	if problems[0].Practice.ProblemCallID != "call_prob_1" || !problems[0].Practice.Concluded || problems[0].Practice.ModelSolution != "SECRET_SOLUTION_1" {
		t.Fatalf("first historical card = %+v", problems[0].Practice)
	}
	second := problems[1].Practice
	if second.ProblemCallID != "call_prob_2" || second.Statement != "Compute 3+3" || !second.Concluded || second.Outcome != "dismissed" || second.ModelSolution != "SECRET_SOLUTION_2" {
		t.Fatalf("dismissed second card = %+v", second)
	}
	if finalSnap.Practice == nil || finalSnap.Practice.ActiveProblemCallID != "" || !finalSnap.Practice.Paused {
		t.Fatalf("practice view after dismissal = %+v", finalSnap.Practice)
	}
	if !finalSnap.NextPracticeAvailable {
		t.Fatal("nextPracticeAvailable must be true after dismissal")
	}
	if finalSnap.Session.PendingProblem {
		t.Fatalf("pendingProblem after dismissal = %+v", finalSnap.Session)
	}
}

func TestPracticeThinkingContentFallback(t *testing.T) {
	record := &domain.ChatRecord{
		ID:        "sess_think",
		Title:     "Think",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindPractice,
		Messages: []domain.LhMessage{
			userMsg("m_u", "go"),
			marker("m_t", domain.MarkerPracticeThinking, agent.THINKING_LABEL+":\nfallback trace", nil),
		},
	}
	snap := project(record, transcript.Options{})
	assertKinds(t, snap.Transcript, "learner_message", "practice_thinking")
	if snap.Transcript[1].Text != "fallback trace" {
		t.Fatalf("practice thinking fallback = %q", snap.Transcript[1].Text)
	}
}

func TestCompactionNoticeAtCut(t *testing.T) {
	record := &domain.ChatRecord{
		ID:        "sess_comp",
		Title:     "Compaction",
		CreatedAt: ts,
		UpdatedAt: ts,
		Kind:      domain.KindTeach,
		Messages: []domain.LhMessage{
			userMsg("m_old", "old"),
			assistantText("m_old_reply", "old reply"),
			userMsg("m_kept", "kept"),
			assistantText("m_kept_reply", "kept reply"),
			marker("m_comp1", domain.MarkerCompaction,
				agent.COMPACTED_HISTORY_HEADER+"\n\n## Summary\nfirst summary",
				map[string]any{
					"firstKeptMessageId": "m_kept",
					"tokensBefore":       123456,
					"at":                 "2026-12-25T10:05:00.000Z",
				}),
			marker("m_comp2", domain.MarkerCompaction,
				"plain summary body",
				map[string]any{
					"firstKeptMessageId": "m_kept",
					"tokensBefore":       130000,
					"at":                 "2026-12-25T10:06:00.000Z",
				}),
		},
	}
	snap := project(record, transcript.Options{})
	assertKinds(t, snap.Transcript,
		"learner_message", "assistant_text",
		"compaction", "compaction",
		"learner_message", "assistant_text",
	)
	if snap.Transcript[0].Text != "old" || snap.Transcript[1].Text != "old reply" {
		t.Fatalf("pre-cut messages must stay visible: %+v", snap.Transcript[:2])
	}
	firstNotice := snap.Transcript[2].Compaction
	if firstNotice == nil {
		t.Fatal("first compaction notice missing")
	}
	if firstNotice.Summary != "## Summary\nfirst summary" || firstNotice.TokensBefore != 123456 || firstNotice.At != "2026-12-25T10:05:00.000Z" {
		t.Fatalf("first compaction notice = %+v", firstNotice)
	}
	secondNotice := snap.Transcript[3].Compaction
	if secondNotice == nil || secondNotice.Summary != "plain summary body" || secondNotice.TokensBefore != 130000 {
		t.Fatalf("second compaction notice = %+v", secondNotice)
	}
	if snap.Transcript[4].Text != "kept" || snap.Transcript[5].Text != "kept reply" {
		t.Fatalf("kept messages = %+v", snap.Transcript[4:])
	}

	// Unresolved firstKeptMessageId places the notice at the marker position.
	orphan := &domain.ChatRecord{
		ID:        "sess_orphan",
		Title:     "Orphan",
		CreatedAt: ts,
		UpdatedAt: ts,
		Messages: []domain.LhMessage{
			userMsg("m_u", "hello"),
			assistantText("m_a", "reply"),
			marker("m_orphan", domain.MarkerCompaction, "orphan summary", map[string]any{
				"firstKeptMessageId": "missing-id",
				"tokensBefore":       5,
				"at":                 "2026-12-25T10:07:00.000Z",
			}),
		},
	}
	orphanSnap := project(orphan, transcript.Options{})
	assertKinds(t, orphanSnap.Transcript, "learner_message", "assistant_text", "compaction")
	if orphanSnap.Transcript[2].Compaction == nil || orphanSnap.Transcript[2].Compaction.Summary != "orphan summary" {
		t.Fatalf("orphan compaction notice = %+v", orphanSnap.Transcript[2])
	}
}

func TestAssistantFailureStatusesAndRetry(t *testing.T) {
	t.Run("failed partial redacts secrets", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_fail", Title: "Fail", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_fail", "error", "Provider failed: api_key=sk-secret1234567890 and Bearer abcdef123456789", textBlock("partial answer")),
			},
		}
		snap := project(record, transcript.Options{})
		assertKinds(t, snap.Transcript, "learner_message", "assistant_text")
		entry := snap.Transcript[1]
		if entry.Text != "partial answer" || entry.Status != "failed" || entry.Error == nil {
			t.Fatalf("failed entry = %+v", entry)
		}
		if entry.Error.Code != domain.CodeProviderError {
			t.Fatalf("error code = %q", entry.Error.Code)
		}
		if strings.Contains(entry.Error.Message, "sk-secret") || strings.Contains(entry.Error.Message, "abcdef123456") {
			t.Fatalf("error leaked secret: %q", entry.Error.Message)
		}
		if !strings.Contains(entry.Error.Message, "[redacted]") {
			t.Fatalf("error not redacted: %q", entry.Error.Message)
		}
		if !snap.CanRetry {
			t.Fatal("canRetry must be true for a failed tail")
		}
		jsonText := requireJSON(t, snap)
		requireNotContains(t, jsonText, "sk-secret", "abcdef123456")
	})

	t.Run("failed empty text still emits retryable entry", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_fail_empty", Title: "Fail", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_empty", "error", ""),
			},
		}
		snap := project(record, transcript.Options{})
		assertKinds(t, snap.Transcript, "learner_message", "assistant_text")
		entry := snap.Transcript[1]
		if entry.Text != "" || entry.Status != "failed" || entry.Error == nil || entry.Error.Message == "" {
			t.Fatalf("empty failed entry = %+v", entry)
		}
		if !snap.CanRetry {
			t.Fatal("canRetry must be true for an empty failed tail")
		}
	})

	t.Run("aborted is cancelled and retryable", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_abort", Title: "Abort", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_abort", "aborted", "The request was aborted", textBlock("partial")),
			},
		}
		snap := project(record, transcript.Options{})
		entry := snap.Transcript[1]
		if entry.Status != "cancelled" || entry.Error == nil || entry.Error.Code != domain.CodeCancelled {
			t.Fatalf("aborted entry = %+v", entry)
		}
		if !snap.CanRetry {
			t.Fatal("canRetry must be true for a cancelled tail")
		}
	})

	t.Run("interrupted status", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_int", Title: "Int", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_int", "error", "Interrupted", textBlock("partial")),
			},
		}
		snap := project(record, transcript.Options{})
		entry := snap.Transcript[1]
		if entry.Status != "interrupted" || entry.Error == nil || !strings.Contains(strings.ToLower(entry.Error.Message), "interrupted") {
			t.Fatalf("interrupted entry = %+v", entry)
		}
		if !snap.CanRetry {
			t.Fatal("canRetry must be true for an interrupted tail")
		}
	})

	t.Run("explicit interrupted stop reason", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_int_stop", Title: "Int", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_int_stop", "interrupted", "", textBlock("partial")),
			},
		}
		snap := project(record, transcript.Options{})
		if snap.Transcript[1].Status != "interrupted" || snap.Transcript[1].Error == nil {
			t.Fatalf("interrupted stop entry = %+v", snap.Transcript[1])
		}
		if !snap.CanRetry {
			t.Fatal("canRetry must be true for an explicit interrupted stopReason")
		}
	})

	t.Run("active turn restores streaming text and blocks retry", func(t *testing.T) {
		partial := assistantWith("c_partial", "pending", textBlock("stream"), textBlock("ing"))
		record := &domain.ChatRecord{
			ID: "sess_active", Title: "Active", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_fail", "error", "boom", textBlock("partial")),
			},
			ActiveTurn: &domain.ActiveTurnJournal{
				TurnID:           "turn_9",
				StartedAt:        "2026-12-25T10:00:00.000Z",
				PartialAssistant: &partial,
			},
		}
		readiness := domain.Readiness{Ready: true, Provider: "openai-compatible", ModelID: "gpt-test"}
		snap := project(record, transcript.Options{
			Busy:       false,
			Compacting: true,
			Revision:   7,
			Readiness:  readiness,
		})
		if snap.ActiveTurn == nil {
			t.Fatal("active turn view missing")
		}
		if snap.ActiveTurn.TurnID != "turn_9" || snap.ActiveTurn.SessionID != "sess_active" ||
			snap.ActiveTurn.StreamingText != "streaming" || snap.ActiveTurn.StartedAt != "2026-12-25T10:00:00.000Z" ||
			snap.ActiveTurn.Status == "" {
			t.Fatalf("active turn = %+v", snap.ActiveTurn)
		}
		if !snap.Session.Busy || !snap.Session.Compacting {
			t.Fatalf("busy/compacting = %+v", snap.Session)
		}
		if snap.Revision != 7 || !reflect.DeepEqual(snap.Readiness, readiness) {
			t.Fatalf("revision/readiness = %d %+v", snap.Revision, snap.Readiness)
		}
		if snap.CanRetry {
			t.Fatal("canRetry must be false while a turn is active")
		}
	})

	t.Run("later complete response clears retry", func(t *testing.T) {
		record := &domain.ChatRecord{
			ID: "sess_recovered", Title: "Recovered", CreatedAt: ts, UpdatedAt: ts,
			Messages: []domain.LhMessage{
				userMsg("m_u", "hi"),
				assistantFail("m_fail", "error", "boom", textBlock("partial")),
				assistantText("m_ok", "recovered"),
			},
		}
		snap := project(record, transcript.Options{})
		assertKinds(t, snap.Transcript, "learner_message", "assistant_text", "assistant_text")
		if snap.Transcript[1].Status != "failed" || snap.Transcript[2].Status != "complete" {
			t.Fatalf("entries = %+v", snap.Transcript)
		}
		if snap.CanRetry {
			t.Fatal("canRetry must be false once a later response settled")
		}
	})
}

func TestPhaseTransitionsAndPendingFlags(t *testing.T) {
	probeDoneCall := assistantWith("m_done", "toolUse",
		toolCallBlock("call_done", "probe_done", map[string]any{
			"assessment": map[string]any{"strands": []map[string]any{{"strand": "s", "assessment": "a"}}},
		}))
	probeDoneResult := toolResult("m_done_res", "call_done", "probe_done", map[string]any{"ok": true}, false)
	tree := domain.PlanTree{
		Nodes:   []domain.PlanNode{{ID: "n1", Title: "Node 1"}},
		Edges:   []domain.PlanEdge{},
		Version: 1,
	}
	planCall := assistantWith("m_plan", "toolUse",
		toolCallBlock("call_plan", "plan_init", map[string]any{"mermaid": "graph TD\n  n1[Node 1]"}))
	planResult := toolResult("m_plan_res", "call_plan", "plan_init", map[string]any{"ok": true, "tree": tree}, false)
	quizCall := assistantWith("m_quiz", "toolUse",
		toolCallBlock("call_quiz", "quiz", quizArgs("check", "n1", "Q", "",
			[]map[string]any{{"label": "A", "value": "a"}, {"label": "B", "value": "b"}},
			false, "why", "a")))
	predictCall := assistantWith("m_predict", "toolUse",
		toolCallBlock("call_predict", "quiz", quizArgs("predict", "n1", "Q2", "",
			[]map[string]any{{"label": "A", "value": "a"}, {"label": "B", "value": "b"}},
			false, "why", "a")))

	base := []domain.LhMessage{userMsg("m_u", "teach me")}
	if got := project(&domain.ChatRecord{ID: "p0", Messages: base, Kind: domain.KindTeach}, transcript.Options{}).Session.Phase; got != "probe" {
		t.Fatalf("empty phase = %q, want probe", got)
	}
	afterProbe := append(append([]domain.LhMessage{}, base...), probeDoneCall, probeDoneResult)
	if got := project(&domain.ChatRecord{ID: "p1", Messages: afterProbe, Kind: domain.KindTeach}, transcript.Options{}).Session.Phase; got != "plan" {
		t.Fatalf("phase after probe_done = %q, want plan", got)
	}
	afterPlan := append(append([]domain.LhMessage{}, afterProbe...), planCall, planResult)
	planSnap := project(&domain.ChatRecord{ID: "p2", Messages: afterPlan, Kind: domain.KindTeach, Tree: &tree}, transcript.Options{})
	if planSnap.Session.Phase != "plan" {
		t.Fatalf("phase after plan_init = %q, want plan", planSnap.Session.Phase)
	}
	if len(entriesOfKind(planSnap.Transcript, "plan")) != 1 {
		t.Fatalf("plan entries after plan_init = %d", len(entriesOfKind(planSnap.Transcript, "plan")))
	}

	afterQuiz := append(append([]domain.LhMessage{}, afterPlan...), quizCall)
	quizSnap := project(&domain.ChatRecord{ID: "p3", Messages: afterQuiz, Kind: domain.KindTeach, Tree: &tree}, transcript.Options{})
	if quizSnap.Session.Phase != "teach" {
		t.Fatalf("phase after teach quiz call = %q, want teach", quizSnap.Session.Phase)
	}
	if !quizSnap.Session.PendingQuestion || len(quizSnap.PendingQuestions) != 1 {
		t.Fatalf("pending question flag/cards = %v %+v", quizSnap.Session.PendingQuestion, quizSnap.PendingQuestions)
	}
	pending := quizSnap.PendingQuestions[0]
	if pending.Phase != "teach" || !pending.RevealRequired || pending.QuestionType != agent.QuestionTypeCheck {
		t.Fatalf("pending teach check = %+v", pending)
	}

	predictSnap := project(&domain.ChatRecord{
		ID: "p4", Kind: domain.KindTeach, Tree: &tree,
		Messages: append(append([]domain.LhMessage{}, afterPlan...), predictCall),
	}, transcript.Options{})
	if len(predictSnap.PendingQuestions) != 1 {
		t.Fatalf("predict pending cards = %d", len(predictSnap.PendingQuestions))
	}
	predict := predictSnap.PendingQuestions[0]
	if predict.Phase != "teach" || predict.RevealRequired || predict.QuestionType != agent.QuestionTypePredict {
		t.Fatalf("pending prediction = %+v", predict)
	}

	practiceSnap := project(&domain.ChatRecord{ID: "p5", Kind: domain.KindPractice}, transcript.Options{})
	if practiceSnap.Session.Phase != "practice" {
		t.Fatalf("practice phase = %q", practiceSnap.Session.Phase)
	}
	if practiceSnap.Practice == nil {
		t.Fatal("practice view must be present for practice sessions")
	}
}

func TestAttachmentsResolution(t *testing.T) {
	attachments := []domain.Attachment{
		{ID: "att_1", DisplayName: "notes.md", RelPath: "notes.md", Kind: domain.AttachmentKindMarkdown, Readable: true, Bytes: 12, Preview: "hello"},
		{ID: "att_2", DisplayName: "paper.pdf", RelPath: "paper.pdf", Kind: domain.AttachmentKindPDF, Readable: true, Bytes: 200},
		{ID: "att_3", DisplayName: "image.png", RelPath: "image.png", Kind: domain.AttachmentKindOther, Readable: false, Bytes: 1},
	}
	record := &domain.ChatRecord{
		ID: "sess_att", Title: "Attachments", CreatedAt: ts, UpdatedAt: ts,
		Attachments: attachments,
		Messages: []domain.LhMessage{
			userMsg("m_u", "see these", "att_2", "missing", "att_1"),
			assistantText("m_a", "got it"),
		},
	}
	snap := project(record, transcript.Options{})
	if !reflect.DeepEqual(snap.Attachments, attachments) {
		t.Fatalf("snapshot attachments = %+v, want %+v", snap.Attachments, attachments)
	}
	entry := snap.Transcript[0]
	if entry.Kind != "learner_message" || entry.Text != "see these" {
		t.Fatalf("learner entry = %+v", entry)
	}
	if got := []string{entry.Attachments[0].ID, entry.Attachments[1].ID}; !reflect.DeepEqual(got, []string{"att_2", "att_1"}) {
		t.Fatalf("resolved attachment order = %v", got)
	}
	if entry.Attachments[0].Kind != domain.AttachmentKindPDF || entry.Attachments[1].Preview != "hello" {
		t.Fatalf("resolved attachment metadata = %+v", entry.Attachments)
	}
	if a, b := requireJSON(t, snap), requireJSON(t, project(record, transcript.Options{})); a != b {
		t.Fatalf("attachment projection not deterministic")
	}
}
