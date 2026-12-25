package engine_test

import (
	"encoding/json"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

type seedCall struct {
	ID   string
	Name string
	Args any
}

func assistantCallMessage(t *testing.T, id, stopReason string, calls []seedCall) domain.LhMessage {
	t.Helper()
	blocks := make([]any, 0, len(calls))
	for _, call := range calls {
		var raw json.RawMessage
		if s, ok := call.Args.(string); ok {
			raw = json.RawMessage(s)
		} else {
			raw = rawJSONTest(t, call.Args)
		}
		blocks = append(blocks, map[string]any{
			"type":      "toolCall",
			"id":        call.ID,
			"name":      call.Name,
			"arguments": raw,
		})
	}
	return domain.LhMessage{
		ID:         id,
		Role:       domain.RoleAssistant,
		Content:    rawJSONTest(t, blocks),
		StopReason: stopReason,
		Timestamp:  1,
	}
}

func TestQuestionGradingValidationDontKnowAskUngraded(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_grade", domain.KindTeach)
	now := h.clock.Now().UnixMilli()
	multiArgs := map[string]any{
		"question": "Pick both.",
		"options": []any{
			map[string]any{"label": "A", "value": "a"},
			map[string]any{"label": "B", "value": "b"},
			map[string]any{"label": "C", "value": "c"},
		},
		"multiSelect":   true,
		"explanation":   "A and B are both correct.",
		"correctAnswer": []any{"a", "b"},
	}
	multiTwoArgs := map[string]any{
		"question": "Pick both again.",
		"options": []any{
			map[string]any{"label": "A", "value": "a"},
			map[string]any{"label": "B", "value": "b"},
		},
		"multiSelect":   true,
		"explanation":   "Exact set.",
		"correctAnswer": []any{"a", "b"},
	}
	singleArgs := map[string]any{
		"question": "Pick one.",
		"options": []any{
			map[string]any{"label": "A", "value": "a"},
			map[string]any{"label": "B", "value": "b"},
		},
		"explanation":   "A.",
		"correctAnswer": "a",
	}
	askArgs := map[string]any{
		"question": "Which option?",
		"options": []any{
			map[string]any{"label": "X", "value": "x"},
			map[string]any{"label": "Y", "value": "y"},
		},
	}
	rec := h.load("sess_grade")
	rec.Messages = []domain.LhMessage{
		{ID: "u1", Role: domain.RoleUser, Content: rawTestString(t, "Start"), Timestamp: now},
		assistantCallMessage(t, "a1", "toolUse", []seedCall{
			{ID: "call_multi", Name: "probe", Args: multiArgs},
			{ID: "call_multi2", Name: "probe", Args: multiTwoArgs},
			{ID: "call_single", Name: "probe", Args: singleArgs},
			{ID: "call_ask", Name: "ask_user_question", Args: askArgs},
		}),
	}
	h.save(rec)
	h.provider.push(scriptedResponse{Text: "All answers received."})

	// Validation failures do not persist.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_single", SelectedValues: []string{"a"}, Confidence: new(-1)}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("bad confidence code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_single", SelectedValues: []string{"a", "b"}}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("single-select multiple code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_single", SelectedValues: []string{"a"}, DontKnow: true}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("dontKnow+selection code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_ask", SelectedValues: []string{"zzz"}}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("ask unknown value code = %q", appError(t, err).Code)
	}

	// Exact-set multi-select: subset is wrong; reordered full set is right.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_multi", SelectedValues: []string{"a"}}); err != nil {
		t.Fatalf("answer subset: %v", err)
	}
	rec = h.load("sess_grade")
	subset := toolResultFor(rec, "call_multi")
	if subset == nil || detailsMap(t, *subset)["correct"] != false {
		t.Fatalf("subset grading = %+v", subset)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_multi2", SelectedValues: []string{"b", "a"}}); err != nil {
		t.Fatalf("answer exact set: %v", err)
	}
	rec = h.load("sess_grade")
	exact := toolResultFor(rec, "call_multi2")
	if exact == nil || detailsMap(t, *exact)["correct"] != true {
		t.Fatalf("exact set grading = %+v", exact)
	}

	// "I don't know": correct=false in record, confidence dropped, compact model
	// JSON omits correct/confidence.
	idkConfidence := 50
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_grade", ToolCallID: "call_single", DontKnow: true, Confidence: &idkConfidence}); err != nil {
		t.Fatalf("answer dontKnow: %v", err)
	}
	rec = h.load("sess_grade")
	idk := toolResultFor(rec, "call_single")
	if idk == nil {
		t.Fatalf("idk result missing")
	}
	idkDetails := detailsMap(t, *idk)
	if idkDetails["dontKnow"] != true || idkDetails["correct"] != false {
		t.Fatalf("idk details = %+v", idkDetails)
	}
	if _, hasConfidence := idkDetails["confidence"]; hasConfidence {
		t.Fatalf("idk details must not carry confidence: %+v", idkDetails)
	}
	idkCompact := compactAnswerJSON(t, *idk)
	if idkCompact["dontKnow"] != true {
		t.Fatalf("idk compact = %+v", idkCompact)
	}
	if _, has := idkCompact["correct"]; has {
		t.Fatalf("idk compact must omit correct: %+v", idkCompact)
	}
	if _, has := idkCompact["confidence"]; has {
		t.Fatalf("idk compact must omit confidence: %+v", idkCompact)
	}

	// Last sibling: ask is ungraded; answering it starts the continuation Turn.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:      "sess_grade",
		ToolCallID:     "call_ask",
		SelectedValues: []string{"x"},
		Other:          "custom note",
		Text:           "more detail",
		Thinking:       "reasoning",
	}); err != nil {
		t.Fatalf("answer ask: %v", err)
	}
	h.eng.Wait("sess_grade")
	rec = h.load("sess_grade")
	ask := toolResultFor(rec, "call_ask")
	if ask == nil {
		t.Fatalf("ask result missing")
	}
	askDetails := detailsMap(t, *ask)
	if askDetails["kind"] != "ask" || askDetails["other"] != "custom note" || askDetails["text"] != "more detail" {
		t.Fatalf("ask details = %+v", askDetails)
	}
	if _, hasCorrect := askDetails["correct"]; hasCorrect {
		t.Fatalf("ask details must be ungraded: %+v", askDetails)
	}
	askCompact := compactAnswerJSON(t, *ask)
	if askCompact["kind"] != "ask" || askCompact["other"] != "custom note" || askCompact["text"] != "more detail" {
		t.Fatalf("ask compact = %+v", askCompact)
	}
	if _, hasCorrect := askCompact["correct"]; hasCorrect {
		t.Fatalf("ask compact must be ungraded: %+v", askCompact)
	}
	if len(h.provider.requests()) != 1 {
		t.Fatalf("provider requests = %d, want 1 continuation", len(h.provider.requests()))
	}
}

func TestPlanInitPersistsTreeImmediatelyAndRewritesEmitOneBlock(t *testing.T) {
	t.Parallel()
	seedTeacherReady := func(t *testing.T, h *harness, id string) {
		t.Helper()
		h.createSession(id, domain.KindTeach)
		rec := h.load(id)
		now := h.clock.Now().UnixMilli()
		assessment, _ := json.Marshal(map[string]any{
			"assessment": map[string]any{"strands": []any{map[string]any{"strand": "s", "assessment": "a"}}},
		})
		rec.Messages = []domain.LhMessage{
			{ID: "u1", Role: domain.RoleUser, Content: rawTestString(t, "probe me"), Timestamp: now},
			assistantCallMessage(t, "a1", "toolUse", []seedCall{{ID: "call_done", Name: "probe_done", Args: string(assessment)}}),
			{
				ID: "r1", Role: domain.RoleToolResult, ToolCallID: "call_done", ToolName: "probe_done",
				Content: rawTestString(t, agent.PROBE_DONE_ACK_TEXT),
				Details: rawJSONTest(t, map[string]any{"ok": true}), Timestamp: now + 1,
			},
		}
		h.save(rec)
	}

	t.Run("tree persisted even when later turn fails", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, harnessOpts{})
		seedTeacherReady(t, h, "sess_plan_fail")
		planJSON, _ := json.Marshal(map[string]any{"mermaid": "graph TD\n  a[Alpha] --> b[Beta]"})
		h.provider.push(
			scriptedResponse{Calls: []scriptedCall{{ID: "call_plan", Name: "plan_init", Arguments: string(planJSON)}}},
			scriptedResponse{Status: 500, Body: `{"error":{"message":"later failure"}}`},
		)
		if err := h.eng.StartTurn("sess_plan_fail", "Plan this", nil); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		h.eng.Wait("sess_plan_fail")
		rec := h.load("sess_plan_fail")
		if rec.Tree == nil || rec.Tree.Version != 1 || len(rec.Tree.Nodes) != 2 {
			t.Fatalf("tree not persisted before failure: %+v", rec.Tree)
		}
		if res := toolResultFor(rec, "call_plan"); res == nil || res.IsError {
			t.Fatalf("plan_init result = %+v", res)
		}
		planBlocks := findAllCustom(rec, domain.MarkerPlanBlock)
		if len(planBlocks) != 1 || detailsMap(t, planBlocks[0])["planCallId"] != "call_plan" {
			t.Fatalf("plan-block markers = %+v", planBlocks)
		}
		assistants := assistantMessages(rec)
		last := assistants[len(assistants)-1]
		if last.StopReason != "error" {
			t.Fatalf("later provider failure not persisted: %+v", last)
		}
	})

	t.Run("rewrite increments version and emits only the last block", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, harnessOpts{})
		seedTeacherReady(t, h, "sess_plan_v2")
		plan1, _ := json.Marshal(map[string]any{"mermaid": "graph TD\n  a[Alpha] --> b[Beta]"})
		plan2, _ := json.Marshal(map[string]any{"mermaid": "graph TD\n  x[X] --> y[Y] --> z[Z]"})
		h.provider.push(
			scriptedResponse{Calls: []scriptedCall{{ID: "call_plan1", Name: "plan_init", Arguments: string(plan1)}}},
			scriptedResponse{Calls: []scriptedCall{{ID: "call_plan2", Name: "plan_init", Arguments: string(plan2)}}},
			scriptedResponse{Text: "Plan ready."},
		)
		if err := h.eng.StartTurn("sess_plan_v2", "Plan this", nil); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		h.eng.Wait("sess_plan_v2")
		rec := h.load("sess_plan_v2")
		if rec.Tree == nil || rec.Tree.Version != 2 || len(rec.Tree.Nodes) != 3 {
			t.Fatalf("rewritten tree = %+v", rec.Tree)
		}
		planBlocks := findAllCustom(rec, domain.MarkerPlanBlock)
		if len(planBlocks) != 1 || detailsMap(t, planBlocks[0])["planCallId"] != "call_plan2" {
			t.Fatalf("plan-block markers = %+v, want only call_plan2", planBlocks)
		}
		for _, id := range []string{"call_plan1", "call_plan2"} {
			if res := toolResultFor(rec, id); res == nil || res.IsError {
				t.Fatalf("%s result = %+v", id, res)
			}
		}
		assertContiguousRevisions(t, h.events.snapshot())
	})
}

func TestModelConcludeAcceptsDismissedShape(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_dismiss", domain.KindPractice)
	now := h.clock.Now().UnixMilli()
	problemArgs := map[string]any{
		"statement":     "Prove it.",
		"mode":          "composition",
		"modelSolution": "Proof.",
	}
	rec := h.load("sess_dismiss")
	rec.Messages = []domain.LhMessage{
		{ID: "u1", Role: domain.RoleUser, Content: rawTestString(t, "start"), Timestamp: now},
		assistantCallMessage(t, "a1", "toolUse", []seedCall{{ID: "call_prob", Name: "problem", Args: problemArgs}}),
		{
			ID: "r1", Role: domain.RoleToolResult, ToolCallID: "call_prob", ToolName: "problem",
			Content:   rawJSONTest(t, []any{map[string]any{"type": "text", "text": agent.ProblemPosedText}}),
			Timestamp: now + 1,
		},
	}
	h.save(rec)
	h.provider.push(scriptedResponse{Calls: []scriptedCall{{ID: "call_conclude", Name: "conclude", Arguments: `{"outcome":"dismissed"}`}}})
	if err := h.eng.SubmitPracticeThinking("sess_dismiss", "I give up", "call_prob"); err != nil {
		t.Fatalf("SubmitPracticeThinking: %v", err)
	}
	h.eng.Wait("sess_dismiss")
	rec = h.load("sess_dismiss")
	result := toolResultFor(rec, "call_conclude")
	if result == nil || result.IsError {
		t.Fatalf("dismissed conclude result = %+v", result)
	}
	if contentText(*result) != agent.CONCLUDE_ACK_TEXT {
		t.Fatalf("conclude content = %q", contentText(*result))
	}
	if agent.ActiveProblemOf(rec.Messages) != nil || !agent.PracticePaused(rec.Messages) {
		t.Fatalf("dismissed conclude did not pause practice")
	}
}

func TestDontKnowAnswerRejectedOnExplainAndAsk(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_idk_kinds", domain.KindTeach)
	now := h.clock.Now().UnixMilli()
	rec := h.load("sess_idk_kinds")
	rec.Messages = []domain.LhMessage{
		{ID: "u1", Role: domain.RoleUser, Content: rawTestString(t, "start"), Timestamp: now},
		assistantCallMessage(t, "a1", "toolUse", []seedCall{
			{ID: "call_explain", Name: "recall", Args: map[string]any{"question": "Explain", "correctAnswer": "Answer"}},
			{ID: "call_ask", Name: "ask_user_question", Args: map[string]any{"question": "Tell me"}},
		}),
	}
	h.save(rec)
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_idk_kinds", ToolCallID: "call_explain", DontKnow: true, Text: "x"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("explain dontKnow code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_idk_kinds", ToolCallID: "call_ask", DontKnow: true, Text: "x"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("ask dontKnow code = %q", appError(t, err).Code)
	}
	if len(h.provider.requests()) != 0 {
		t.Fatalf("invalid answers called provider")
	}
	// Free-form ask requires text/other.
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_idk_kinds", ToolCallID: "call_ask"}); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("empty ask code = %q", appError(t, err).Code)
	}
	// Ensure no partial result was persisted by rejected answers.
	rec = h.load("sess_idk_kinds")
	if toolResultFor(rec, "call_explain") != nil || toolResultFor(rec, "call_ask") != nil {
		t.Fatalf("rejected answers were persisted")
	}
}

func TestEngineStreamsAnthropicMessagesProtocol(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_anthropic", domain.KindTeach)
	h.resolve = func(*domain.ChatRecord) (providers.Config, domain.Readiness) {
		return providers.Config{
			Kind:    providers.KindAnthropic,
			BaseURL: h.provider.server.URL,
			APIKey:  testAPIKey,
			ModelID: "claude-test",
		}, domain.Readiness{
			Ready:    true,
			Provider: string(providers.KindAnthropic),
			ModelID:  "claude-test",
		}
	}
	const sse = "" +
		"event: message_start\n" +
		"data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-test\",\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n" +
		"event: content_block_start\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi from \"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Anthropic\"}}\n\n" +
		"event: content_block_stop\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":5}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"
	h.provider.push(scriptedResponse{PreSSE: sse})

	if err := h.eng.StartTurn("sess_anthropic", "Hello Claude", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_anthropic")
	rec := h.load("sess_anthropic")
	assistants := assistantMessages(rec)
	if len(assistants) != 1 {
		t.Fatalf("assistants = %d, want 1", len(assistants))
	}
	assistant := assistants[0]
	if contentText(assistant) != "Hi from Anthropic" || assistant.StopReason != "stop" {
		t.Fatalf("assistant = %+v content=%q", assistant, contentText(assistant))
	}
	if assistant.Provider != "anthropic" || assistant.API != "anthropic-messages" || assistant.Model != "claude-test" {
		t.Fatalf("assistant stamps = provider %q api %q model %q", assistant.Provider, assistant.API, assistant.Model)
	}
	reqs := h.provider.requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/messages" {
		t.Fatalf("anthropic request path = %+v", reqs)
	}
	if reqs[0].system() == "" {
		t.Fatalf("anthropic request missing system prompt")
	}
	seat := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.SessionID == "sess_anthropic" && ev.Type == domain.EventAssistantText
	})
	if seat.Text != "Hi from Anthropic" && seat.Text != "Hi from " {
		t.Fatalf("last assistant_text = %q", seat.Text)
	}
	assertContiguousRevisions(t, h.events.snapshot())
}
