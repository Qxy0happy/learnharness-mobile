package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

func TestStartTurnValidationAndReadinessNoSaveNoForeground(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_teach_1", domain.KindTeach)
	h.resolve = func(*domain.ChatRecord) (providers.Config, domain.Readiness) {
		return providers.Config{}, domain.Readiness{
			Ready:   false,
			Code:    domain.ReadinessAPIKeyMissing,
			Message: "Add an API key for this provider in Settings.",
		}
	}

	err := h.eng.StartTurn("sess_teach_1", "Hello", nil)
	appErr := appError(t, err)
	if appErr.Code != domain.CodeNotReady {
		t.Fatalf("code = %q, want not_ready", appErr.Code)
	}
	if !strings.Contains(appErr.Message, "API key") {
		t.Fatalf("message = %q, want actionable API key message", appErr.Message)
	}
	rec := h.load("sess_teach_1")
	if len(rec.Messages) != 0 {
		t.Fatalf("messages = %d, want 0 (no save on readiness failure)", len(rec.Messages))
	}
	if h.platform.ForegroundStarts != 0 || h.platform.ForegroundStops != 0 {
		t.Fatalf("foreground starts=%d stops=%d, want 0/0", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	if len(h.events.snapshot()) != 0 {
		t.Fatalf("events = %+v, want none", h.events.snapshot())
	}

	// Empty input and unknown attachments are rejected before any save.
	h.resolve = func(*domain.ChatRecord) (providers.Config, domain.Readiness) {
		return providers.Config{Kind: providers.KindOpenAICompatible, BaseURL: h.provider.server.URL, APIKey: testAPIKey, ModelID: "test-model"},
			domain.Readiness{Ready: true}
	}
	if err := h.eng.StartTurn("sess_teach_1", "   ", nil); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("empty input code = %q", appError(t, err).Code)
	}
	if err := h.eng.StartTurn("sess_teach_1", "hi", []string{"missing"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("bad attachment code = %q", appError(t, err).Code)
	}
	if err := h.eng.StartTurn("missing_session", "hi", nil); appError(t, err).Code != domain.CodeNotFound {
		t.Fatalf("missing session code = %q", appError(t, err).Code)
	}
	if len(h.provider.requests()) != 0 {
		t.Fatalf("provider was called for rejected input")
	}
}

func TestTeachingFlowProbeToTeacherPlanQuizExplain(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_teach_1", domain.KindTeach)
	probeArgs := map[string]any{
		"question": "What is the derivative of x^2?",
		"options": []any{
			map[string]any{"label": "2x", "value": "2x"},
			map[string]any{"label": "x", "value": "x"},
		},
		"explanation":   "Power rule.",
		"correctAnswer": "2x",
	}
	probeJSON, _ := json.Marshal(probeArgs)
	probeDoneArgs := map[string]any{
		"assessment": map[string]any{
			"strands": []any{map[string]any{"strand": "derivatives", "assessment": "understands limits"}},
			"summary": "ready for the arc",
		},
	}
	probeDoneJSON, _ := json.Marshal(probeDoneArgs)
	planArgs, _ := json.Marshal(map[string]any{"mermaid": "graph TD\n  limits[Limits] --> derivatives[Derivatives]"})
	quizArgs, _ := json.Marshal(map[string]any{
		"type":          "check",
		"nodeId":        "limits",
		"question":      "What is a limit?",
		"options":       []any{map[string]any{"label": "A value approached", "value": "approach"}, map[string]any{"label": "A random number", "value": "random"}},
		"explanation":   "Limits describe approached values.",
		"correctAnswer": "approach",
	})
	explainArgs, _ := json.Marshal(map[string]any{
		"type":          "check",
		"nodeId":        "derivatives",
		"question":      "Explain the derivative in your own words.",
		"correctAnswer": "The instantaneous rate of change.",
	})

	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{{ID: "call_probe", Name: "probe", Arguments: string(probeJSON)}}, PromptTokens: 100, CompletionTokens: 20},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_done", Name: "probe_done", Arguments: string(probeDoneJSON)}}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_plan", Name: "plan_init", Arguments: string(planArgs)}}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_quiz", Name: "quiz", Arguments: string(quizArgs)}}},
		scriptedResponse{Text: "Nice work on the check."},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_explain", Name: "explain", Arguments: string(explainArgs)}}},
		scriptedResponse{Text: "Good explanation."},
	)

	// 1. Prober poses the probe question and the Turn ends.
	if err := h.eng.StartTurn("sess_teach_1", "Teach me derivatives.", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_teach_1")
	rec := h.load("sess_teach_1")
	if len(rec.Messages) != 2 {
		t.Fatalf("messages after pose = %d, want user+assistant", len(rec.Messages))
	}
	if rec.Messages[1].Role != domain.RoleAssistant || rec.Messages[1].StopReason != "toolUse" {
		t.Fatalf("assistant = %+v, want toolUse", rec.Messages[1])
	}
	if toolResultFor(rec, "call_probe") != nil {
		t.Fatalf("question placeholder must not be persisted")
	}
	pending := agent.PendingQuestions(rec.Messages)
	if len(pending) != 1 || pending[0].ToolCallID != "call_probe" || pending[0].Tool != "probe" {
		t.Fatalf("pending = %+v, want call_probe", pending)
	}
	if h.platform.ForegroundStarts != 1 || h.platform.ForegroundStops != 1 {
		t.Fatalf("foreground starts=%d stops=%d, want 1/1", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}

	// StartTurn while a question is pending is refused.
	if err := h.eng.StartTurn("sess_teach_1", "extra", nil); appError(t, err).Code != domain.CodeQuestionPending {
		t.Fatalf("pending StartTurn code = %q", appError(t, err).Code)
	}

	// Unknown option / empty selection validation.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_teach_1", ToolCallID: "call_probe", SelectedValues: []string{"nope"}}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("bad option code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_teach_1", ToolCallID: "call_probe"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("empty selection code = %q", appError(t, err).Code)
	}

	// 2. Answer the probe question; continuation runs probe_done, which hands
	// off automatically to a Teacher Turn that runs plan_init then poses a quiz.
	confidence := 75
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:      "sess_teach_1",
		ToolCallID:     "call_probe",
		SelectedValues: []string{"2x"},
		Thinking:       "Because the power rule.",
		Confidence:     &confidence,
	}); err != nil {
		t.Fatalf("SubmitQuestionAnswer: %v", err)
	}
	answerRec := h.load("sess_teach_1")
	answerResult := toolResultFor(answerRec, "call_probe")
	if answerResult == nil || answerResult.IsError {
		t.Fatalf("answer result = %+v", answerResult)
	}
	details := detailsMap(t, *answerResult)
	if details["correct"] != true || details["kind"] != "quiz" || details["tool"] != "probe" {
		t.Fatalf("answer details = %+v", details)
	}
	if details["confidence"] != float64(75) || details["thinking"] != "Because the power rule." {
		t.Fatalf("answer confidence/thinking = %+v", details)
	}
	if _, ok := details["questionText"]; !ok {
		t.Fatalf("answer details missing questionText")
	}
	compact := compactAnswerJSON(t, *answerResult)
	if compact["correct"] != true || compact["kind"] != "quiz" {
		t.Fatalf("compact answer = %+v", compact)
	}
	if _, leaked := compact["questionText"]; leaked {
		t.Fatalf("compact model answer leaked questionText: %+v", compact)
	}
	if _, leaked := compact["correctIndices"]; leaked {
		t.Fatalf("compact model answer leaked correctIndices: %+v", compact)
	}

	h.eng.Wait("sess_teach_1")
	rec = h.load("sess_teach_1")

	// Probe_done result + deterministic handoff marker are persisted.
	doneResult := toolResultFor(rec, "call_done")
	if doneResult == nil || doneResult.IsError {
		t.Fatalf("probe_done result = %+v", doneResult)
	}
	doneDetails := detailsMap(t, *doneResult)
	if doneDetails["ok"] != true {
		t.Fatalf("probe_done details = %+v", doneDetails)
	}
	handoff := findCustom(rec, domain.MarkerProbeHandoff)
	if handoff == nil || handoff.ID != "steer_probe_sess_teach_1" {
		t.Fatalf("handoff marker = %+v", handoff)
	}
	if contentText(*handoff) != agent.HANDOFF_TEXT {
		t.Fatalf("handoff content = %q", contentText(*handoff))
	}

	// plan_init persisted the tree immediately and emitted a single plan-block.
	if rec.Tree == nil || rec.Tree.Version != 1 || len(rec.Tree.Nodes) != 2 || len(rec.Tree.Edges) != 1 {
		t.Fatalf("tree = %+v", rec.Tree)
	}
	planResult := toolResultFor(rec, "call_plan")
	if planResult == nil || planResult.IsError {
		t.Fatalf("plan_init result = %+v", planResult)
	}
	planCompact := map[string]any{}
	if err := json.Unmarshal([]byte(contentText(*planResult)), &planCompact); err != nil {
		t.Fatalf("plan compact: %v", err)
	}
	if planCompact["ok"] != true {
		t.Fatalf("plan compact = %+v", planCompact)
	}
	planBlocks := findAllCustom(rec, domain.MarkerPlanBlock)
	if len(planBlocks) != 1 {
		t.Fatalf("plan-block count = %d, want 1", len(planBlocks))
	}
	blockDetails := detailsMap(t, planBlocks[0])
	if blockDetails["planCallId"] != "call_plan" {
		t.Fatalf("plan-block details = %+v", blockDetails)
	}

	// Teacher posed a quiz terminating the Turn.
	pending = agent.PendingQuestions(rec.Messages)
	if len(pending) != 1 || pending[0].ToolCallID != "call_quiz" || pending[0].Tool != "quiz" {
		t.Fatalf("teacher pending = %+v, want call_quiz", pending)
	}

	// Requests reflect role transitions: Prober -> Prober -> Teacher -> Teacher.
	reqs := h.provider.requests()
	if len(reqs) != 4 {
		t.Fatalf("provider requests = %d, want 4", len(reqs))
	}
	for _, name := range reqs[0].toolNames() {
		if name == "quiz" || name == "plan_init" || name == "explain" {
			t.Fatalf("prober exposed out-of-scope tool %q", name)
		}
	}
	if !hasTool(reqs[0].toolNames(), "probe_done") || !hasTool(reqs[0].toolNames(), "probe") {
		t.Fatalf("prober tools = %v", reqs[0].toolNames())
	}
	// Teacher request contains the handoff text and exposes plan_init/quiz/explain.
	teacherMsgs := reqs[2].messages()
	foundHandoff := false
	for _, m := range teacherMsgs {
		if s, ok := m["content"].(string); ok && s == agent.HANDOFF_TEXT {
			foundHandoff = true
		}
	}
	if !foundHandoff {
		t.Fatalf("teacher request messages missing handoff text: %+v", teacherMsgs)
	}
	if !hasTool(reqs[2].toolNames(), "plan_init") || !hasTool(reqs[2].toolNames(), "quiz") || !hasTool(reqs[2].toolNames(), "explain") {
		t.Fatalf("teacher tools = %v", reqs[2].toolNames())
	}
	if hasTool(reqs[2].toolNames(), "probe_done") {
		t.Fatalf("teacher exposed probe_done")
	}
	// The second teacher step sees the plan_init call and its tool result.
	teacherSecond := reqs[3].messages()
	sawPlanResult := false
	for _, m := range teacherSecond {
		if m["role"] == "tool" && m["tool_call_id"] == "call_plan" {
			sawPlanResult = true
		}
	}
	if !sawPlanResult {
		t.Fatalf("teacher second request missing plan_init result")
	}

	// Aborted/duplicate answer rejection.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_teach_1", ToolCallID: "call_probe", SelectedValues: []string{"2x"}}); appError(t, err).Code != "already_answered" {
		t.Fatalf("already answered code = %q", appError(t, err).Code)
	}

	// 3. Answer the teacher quiz with a wrong option; continuation closes the turn.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:       "sess_teach_1",
		ToolCallID:      "call_quiz",
		SelectedValues:  []string{"random"},
		ReadingThinking: "I think random?",
	}); err != nil {
		t.Fatalf("answer quiz: %v", err)
	}
	h.eng.Wait("sess_teach_1")
	rec = h.load("sess_teach_1")
	quizResult := toolResultFor(rec, "call_quiz")
	if quizResult == nil {
		t.Fatalf("missing quiz result")
	}
	quizDetails := detailsMap(t, *quizResult)
	if quizDetails["correct"] != false || quizDetails["readingThinking"] != "I think random?" {
		t.Fatalf("quiz details = %+v", quizDetails)
	}
	if quizDetails["questionType"] != "check" || quizDetails["explanation"] == "" {
		t.Fatalf("quiz details grading/explanation = %+v", quizDetails)
	}

	// 4. Ask for an explain check; answer it with written text.
	if err := h.eng.StartTurn("sess_teach_1", "Check my understanding of derivatives.", nil); err != nil {
		t.Fatalf("StartTurn explain: %v", err)
	}
	h.eng.Wait("sess_teach_1")
	rec = h.load("sess_teach_1")
	pending = agent.PendingQuestions(rec.Messages)
	if len(pending) != 1 || pending[0].ToolCallID != "call_explain" || pending[0].Tool != "explain" {
		t.Fatalf("explain pending = %+v", pending)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_teach_1", ToolCallID: "call_explain"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("empty explain answer code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:  "sess_teach_1",
		ToolCallID: "call_explain",
		Text:       "A derivative is the instantaneous rate of change.",
	}); err != nil {
		t.Fatalf("answer explain: %v", err)
	}
	h.eng.Wait("sess_teach_1")
	rec = h.load("sess_teach_1")
	explainResult := toolResultFor(rec, "call_explain")
	if explainResult == nil {
		t.Fatalf("missing explain result")
	}
	explainDetails := detailsMap(t, *explainResult)
	if explainDetails["committed"] != "The instantaneous rate of change." {
		t.Fatalf("explain committed = %+v", explainDetails)
	}
	if _, hasCorrect := explainDetails["correct"]; hasCorrect {
		t.Fatalf("explain should have no client verdict: %+v", explainDetails)
	}
	if explainDetails["text"] != "A derivative is the instantaneous rate of change." {
		t.Fatalf("explain text = %+v", explainDetails)
	}
	explainCompact := compactAnswerJSON(t, *explainResult)
	if _, leaked := explainCompact["committed"]; leaked {
		t.Fatalf("compact explain leaked committed answer: %+v", explainCompact)
	}

	if h.platform.ForegroundStarts != h.platform.ForegroundStops {
		t.Fatalf("foreground starts=%d stops=%d, want balanced", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	assertContiguousRevisions(t, h.events.snapshot())
	// At least one assistant_text event was emitted and settled events exist.
	if !hasEvent(h.events.snapshot(), domain.EventAssistantText) || !hasEvent(h.events.snapshot(), domain.EventTurnSettled) {
		t.Fatalf("events = %+v", h.events.snapshot())
	}
}

func TestSiblingQuestionsAnyOrderAndInvalidSibling(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_sib", domain.KindTeach)

	validQuiz := func(q string) string {
		b, _ := json.Marshal(map[string]any{
			"question":      q,
			"options":       []any{map[string]any{"label": "Yes", "value": "yes"}, map[string]any{"label": "No", "value": "no"}},
			"explanation":   "Because.",
			"correctAnswer": "yes",
		})
		return string(b)
	}
	badQuiz := `{"question":"Broken?","options":[{"label":"Yes","value":"yes"}],"explanation":"x","correctAnswer":"missing"}`
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_bad", Name: "probe", Arguments: badQuiz},
			{ID: "call_first", Name: "probe", Arguments: validQuiz("First sibling?")},
			{ID: "call_second", Name: "probe", Arguments: validQuiz("Second sibling?")},
		}},
		scriptedResponse{Text: "Both answered."},
	)

	if err := h.eng.StartTurn("sess_sib", "Probe me", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_sib")
	rec := h.load("sess_sib")
	pending := agent.PendingQuestions(rec.Messages)
	if len(pending) != 2 || pending[0].ToolCallID != "call_first" || pending[1].ToolCallID != "call_second" {
		t.Fatalf("pending = %+v, want two valid siblings", pending)
	}
	badResult := toolResultFor(rec, "call_bad")
	if badResult == nil || !badResult.IsError {
		t.Fatalf("invalid sibling result = %+v, want isError", badResult)
	}
	badDetails := detailsMap(t, *badResult)
	if _, ok := badDetails["problems"]; !ok {
		t.Fatalf("invalid sibling details = %+v", badDetails)
	}

	// Answer the second sibling first: persisted but no inference starts.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_sib", ToolCallID: "call_second", SelectedValues: []string{"no"}}); err != nil {
		t.Fatalf("answer second: %v", err)
	}
	if h.eng.IsBusy() {
		t.Fatalf("engine busy after non-final sibling answer")
	}
	if len(h.provider.requests()) != 1 {
		t.Fatalf("provider requests = %d, want 1 before last sibling", len(h.provider.requests()))
	}
	rec = h.load("sess_sib")
	secondResult := toolResultFor(rec, "call_second")
	if secondResult == nil || detailsMap(t, *secondResult)["correct"] != false {
		t.Fatalf("second result = %+v", secondResult)
	}
	if pending := agent.PendingQuestions(rec.Messages); len(pending) != 1 || pending[0].ToolCallID != "call_first" {
		t.Fatalf("pending after one answer = %+v", pending)
	}
	// Answering the same sibling again is rejected, and an unknown id is invalid.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_sib", ToolCallID: "call_second", SelectedValues: []string{"no"}}); appError(t, err).Code != "already_answered" {
		t.Fatalf("duplicate answer code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_sib", ToolCallID: "call_unknown", SelectedValues: []string{"yes"}}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("unknown answer code = %q", appError(t, err).Code)
	}

	// Answer the first sibling last: continuation starts automatically and sees
	// both adjacent results.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_sib", ToolCallID: "call_first", SelectedValues: []string{"yes"}}); err != nil {
		t.Fatalf("answer first: %v", err)
	}
	h.eng.Wait("sess_sib")
	reqs := h.provider.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	msgs := reqs[1].messages()
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i], _ = m["role"].(string)
	}
	// ...user, assistant(tool_calls), tool, tool, tool(invalid? invalid was answered in turn so also tool result)
	// Find the assistant with call_first and confirm both sibling results follow.
	idx := -1
	for i, m := range msgs {
		if m["role"] != "assistant" {
			continue
		}
		rawCalls, _ := m["tool_calls"].([]any)
		for _, rc := range rawCalls {
			call, _ := rc.(map[string]any)
			if call["id"] == "call_first" {
				idx = i
			}
		}
	}
	if idx < 0 {
		t.Fatalf("no assistant with call_first in retry context: %+v", msgs)
	}
	var toolIDs []string
	for _, m := range msgs[idx+1:] {
		if m["role"] == "tool" {
			id, _ := m["tool_call_id"].(string)
			toolIDs = append(toolIDs, id)
		} else {
			break
		}
	}
	seenIDs := map[string]bool{}
	for _, id := range toolIDs {
		seenIDs[id] = true
	}
	if len(toolIDs) != 3 || !seenIDs["call_bad"] || !seenIDs["call_first"] || !seenIDs["call_second"] {
		t.Fatalf("tool results after assistant = %v, want all three calls", toolIDs)
	}
}

func TestProbeDoneBatchSiblingRefusedThenCleanHandoff(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_batch", domain.KindTeach)

	probeDoneJSON, _ := json.Marshal(map[string]any{
		"assessment": map[string]any{"strands": []any{map[string]any{"strand": "s", "assessment": "a"}}},
	})
	quizJSON, _ := json.Marshal(map[string]any{
		"question":      "Q?",
		"options":       []any{map[string]any{"label": "A", "value": "a"}, map[string]any{"label": "B", "value": "b"}},
		"explanation":   "E",
		"correctAnswer": "a",
	})
	h.provider.push(
		// probe_done arrives in the same assistant message as a sibling quiz; it
		// must be refused while the question is unresolved, then the quiz poses.
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_done1", Name: "probe_done", Arguments: string(probeDoneJSON)},
			{ID: "call_quiz", Name: "probe", Arguments: string(quizJSON)},
		}},
		// Continuation after answering: clean probe_done alone -> handoff + Teacher turn.
		scriptedResponse{Calls: []scriptedCall{{ID: "call_done2", Name: "probe_done", Arguments: string(probeDoneJSON)}}},
		scriptedResponse{Text: "Teacher planning."},
	)
	if err := h.eng.StartTurn("sess_batch", "Probe me", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_batch")
	rec := h.load("sess_batch")
	doneResult := toolResultFor(rec, "call_done1")
	if doneResult == nil || doneResult.IsError {
		t.Fatalf("refused probe_done result = %+v", doneResult)
	}
	doneDetails := detailsMap(t, *doneResult)
	if doneDetails["ok"] != false {
		t.Fatalf("probe_done refusal details = %+v, want ok:false", doneDetails)
	}
	if text := contentText(*doneResult); !strings.Contains(text, "question is still open") {
		t.Fatalf("refusal content = %q", text)
	}
	pending := agent.PendingQuestions(rec.Messages)
	if len(pending) != 1 || pending[0].ToolCallID != "call_quiz" {
		t.Fatalf("pending = %+v", pending)
	}
	if findCustom(rec, domain.MarkerProbeHandoff) != nil {
		t.Fatalf("handoff marker must not exist after refusal")
	}

	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_batch", ToolCallID: "call_quiz", SelectedValues: []string{"a"}}); err != nil {
		t.Fatalf("answer quiz: %v", err)
	}
	h.eng.Wait("sess_batch")
	rec = h.load("sess_batch")
	done2 := toolResultFor(rec, "call_done2")
	if done2 == nil || detailsMap(t, *done2)["ok"] != true {
		t.Fatalf("clean probe_done result = %+v", done2)
	}
	if findCustom(rec, domain.MarkerProbeHandoff) == nil {
		t.Fatalf("handoff marker missing after clean probe_done")
	}
	// Auto Teacher turn ran and persisted its text.
	assistants := assistantMessages(rec)
	last := assistants[len(assistants)-1]
	if contentText(last) != "Teacher planning." || last.StopReason != "stop" {
		t.Fatalf("teacher assistant = %+v", last)
	}
	if len(h.provider.requests()) != 3 {
		t.Fatalf("provider requests = %d, want 3", len(h.provider.requests()))
	}
	// Teacher request must not expose probe_done.
	if hasTool(h.provider.requests()[2].toolNames(), "probe_done") {
		t.Fatalf("teacher tools included probe_done")
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func TestInvalidToolHealingAndErrorRetry(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_heal", domain.KindTeach)
	badProbe := `{"question":"Q?","options":[{"label":"A","value":"a"}],"explanation":"E","correctAnswer":"nope"}`
	// Options emitted as a JSON-encoded string must be healed.
	healedProbe := `{"question":"Healed?","options":"[{\"label\":\"A\",\"value\":\"a\"},{\"label\":\"B\",\"value\":\"b\"}]","explanation":"E","correctAnswer":"a"}`
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_unknown", Name: "delete_everything", Arguments: `{}`},
			{ID: "call_bad", Name: "probe", Arguments: badProbe},
			{ID: "call_read_bad", Name: "read", Arguments: `{"path":"/etc/passwd","offset":"not-an-int"}`},
		}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_good", Name: "probe", Arguments: healedProbe}}},
		scriptedResponse{Text: "Closing."},
	)
	if err := h.eng.StartTurn("sess_heal", "Try tools", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_heal")
	rec := h.load("sess_heal")
	for _, id := range []string{"call_unknown", "call_bad", "call_read_bad"} {
		res := toolResultFor(rec, id)
		if res == nil || !res.IsError {
			t.Fatalf("%s result = %+v, want isError", id, res)
		}
		if len(res.Details) == 0 || string(res.Details) == "null" {
			t.Fatalf("%s missing problems details", id)
		}
	}
	pending := agent.PendingQuestions(rec.Messages)
	if len(pending) != 1 || pending[0].ToolCallID != "call_good" {
		t.Fatalf("pending = %+v, want healed call_good", pending)
	}
	// Answer healed probe and finish the continuation.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_heal", ToolCallID: "call_good", SelectedValues: []string{"a"}}); err != nil {
		t.Fatalf("answer healed: %v", err)
	}
	h.eng.Wait("sess_heal")
	rec = h.load("sess_heal")
	answerRes := toolResultFor(rec, "call_good")
	if answerRes == nil || detailsMap(t, *answerRes)["correct"] != true {
		t.Fatalf("healed answer = %+v", answerRes)
	}
}

func hasTool(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func findCustom(rec *domain.ChatRecord, customType string) *domain.LhMessage {
	for i := range rec.Messages {
		m := rec.Messages[i]
		if m.Role == domain.RoleCustom && m.CustomType == customType {
			return &rec.Messages[i]
		}
	}
	return nil
}

func findAllCustom(rec *domain.ChatRecord, customType string) []domain.LhMessage {
	var out []domain.LhMessage
	for _, m := range rec.Messages {
		if m.Role == domain.RoleCustom && m.CustomType == customType {
			out = append(out, m)
		}
	}
	return out
}

func hasEvent(events []domain.SessionEvent, typ string) bool {
	for _, ev := range events {
		if ev.Type == typ {
			return true
		}
	}
	return false
}
