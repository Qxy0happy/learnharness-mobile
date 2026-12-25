package integration_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
)

func optionValues(card domain.QuestionCard) []string {
	out := make([]string, 0, len(card.Options))
	for _, option := range card.Options {
		out = append(out, option.Value)
	}
	return out
}

func pendingByCallID(t *testing.T, snapshot domain.SessionSnapshot, callID string) domain.QuestionCard {
	t.Helper()
	for _, card := range snapshot.PendingQuestions {
		if card.ToolCallID == callID {
			return card
		}
	}
	t.Fatalf("pending question %q not found in %+v", callID, snapshot.PendingQuestions)
	return domain.QuestionCard{}
}

func TestIntegrationTeachingFullFlowSiblingsHandoffPlanQuizExplain(t *testing.T) {
	h := newHarness(t)
	const secret = "sk-teaching-integration-123456"
	configureOpenAI(t, h, secret, "gpt-teach")

	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.Session.ID

	probeSingle := map[string]any{
		"question": "What is the derivative of x^2?",
		"options": []any{
			map[string]any{"label": "2x", "value": "2x"},
			map[string]any{"label": "x", "value": "x"},
		},
		"explanation":   "Power rule gives 2x.",
		"correctAnswer": "2x",
	}
	probeMulti := map[string]any{
		"question": "Which are even?",
		"options": []any{
			map[string]any{"label": "Two", "value": "two"},
			map[string]any{"label": "Three", "value": "three"},
			map[string]any{"label": "Four", "value": "four"},
		},
		"multiSelect":   true,
		"explanation":   "Two and four are both even.",
		"correctAnswer": []any{"two", "four"},
	}
	probeIDK := map[string]any{
		"question": "What is the derivative of sin(x)?",
		"options": []any{
			map[string]any{"label": "cos(x)", "value": "cos"},
			map[string]any{"label": "sin(x)", "value": "sin"},
		},
		"explanation":   "The derivative of sine is cosine.",
		"correctAnswer": "cos",
	}
	recall := map[string]any{
		"question":      "Explain the derivative in your own words.",
		"correctAnswer": "The instantaneous rate of change of a function.",
	}
	ask := map[string]any{
		"question": "Which notation should we use?",
		"options": []any{
			map[string]any{"label": "Leibniz", "value": "leibniz", "description": "dy/dx notation"},
			map[string]any{"label": "Lagrange", "value": "lagrange"},
		},
	}
	healedOptions := string(rawJSON(t, []any{
		map[string]any{"label": "Yes", "value": "yes"},
		map[string]any{"label": "No", "value": "no"},
	}))
	healedProbe := map[string]any{
		"question":      "Are you ready for practice?",
		"options":       healedOptions,
		"explanation":   "Healed encoded options.",
		"correctAnswer": "yes",
	}
	badProbe := map[string]any{
		"question":      "Broken?",
		"options":       []any{map[string]any{"label": "Yes", "value": "yes"}},
		"explanation":   "Broken.",
		"correctAnswer": "missing",
	}
	probeDone := map[string]any{
		"assessment": map[string]any{
			"strands": []any{map[string]any{"strand": "derivatives", "assessment": "knows power rule"}},
			"summary": "ready for the teaching arc",
		},
	}
	plan1 := map[string]any{"mermaid": "graph TD\n  intro[Intro] --> limits[Limits]"}
	plan2 := map[string]any{"mermaid": "graph TD\n  limits[Limits] --> derivatives[Derivatives]\n  derivatives --> chain[Chain Rule]"}
	quizTeacher := map[string]any{
		"type":     "check",
		"nodeId":   "limits",
		"question": "Limits describe which kind of value?",
		"options": []any{
			map[string]any{"label": "A value approached", "value": "approach"},
			map[string]any{"label": "A random number", "value": "random"},
		},
		"explanation":   "Limits describe values approached by a function.",
		"correctAnswer": "approach",
	}
	explainTeacher := map[string]any{
		"type":          "check",
		"nodeId":        "derivatives",
		"question":      "Explain the derivative in your own words.",
		"correctAnswer": "An instantaneous rate of change.",
	}

	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_bogus", Name: "delete_everything", Arguments: `{}`},
			{ID: "call_bad_probe", Name: "probe", Arguments: string(rawJSON(t, badProbe))},
			{ID: "call_probe_single", Name: "probe", Arguments: string(rawJSON(t, probeSingle))},
			{ID: "call_probe_multi", Name: "probe", Arguments: string(rawJSON(t, probeMulti))},
			{ID: "call_probe_idk", Name: "probe", Arguments: string(rawJSON(t, probeIDK))},
			{ID: "call_recall", Name: "recall", Arguments: string(rawJSON(t, recall))},
			{ID: "call_ask", Name: "ask_user_question", Arguments: string(rawJSON(t, ask))},
			{ID: "call_healed", Name: "probe", Arguments: string(rawJSON(t, healedProbe))},
		}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_done", Name: "probe_done", Arguments: string(rawJSON(t, probeDone))}}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_plan", Name: "plan_init", Arguments: string(rawJSON(t, plan1))}}},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_plan", Name: "plan_init", Arguments: string(rawJSON(t, plan2))}}},
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_quiz_teacher", Name: "quiz", Arguments: string(rawJSON(t, quizTeacher))},
			{ID: "call_explain_teacher", Name: "explain", Arguments: string(rawJSON(t, explainTeacher))},
		}},
		scriptedResponse{Text: "Both checks complete. Great work."},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Teach me derivatives."}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	first := waitIdle(t, h, sessionID)
	if first.Session.PendingQuestion != true || first.Session.Phase != "probe" || len(first.PendingQuestions) != 6 {
		t.Fatalf("after probe turn: session=%+v pending=%d", first.Session, len(first.PendingQuestions))
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground after first turn = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	record := h.loadRecord(t, sessionID)
	for _, callID := range []string{"call_bogus", "call_bad_probe"} {
		result := toolResultFor(record, callID)
		if result == nil || !result.IsError {
			t.Fatalf("%s result = %+v, want error result", callID, result)
		}
		details := detailsMap(t, *result)
		if _, ok := details["problems"]; !ok {
			t.Fatalf("%s missing validation problems: %+v", callID, details)
		}
	}
	if toolResultFor(record, "call_probe_single") != nil {
		t.Fatal("pending probe placeholder must not be persisted")
	}

	// Pending cards expose no hidden answers, explanations or commitments.
	pendingJSON := mustJSON(t, first.PendingQuestions)
	for _, hidden := range []string{
		"Power rule gives 2x.",
		"Two and four are both even.",
		"The derivative of sine is cosine.",
		"The instantaneous rate of change of a function.",
		"Healed encoded options.",
	} {
		if strings.Contains(pendingJSON, hidden) {
			t.Fatalf("pending cards leaked hidden text %q: %s", hidden, pendingJSON)
		}
	}
	for _, card := range first.PendingQuestions {
		if !card.Pending || card.Answer != nil || card.Explanation != "" || card.CommittedAnswer != "" || len(card.CorrectValues) > 0 {
			t.Fatalf("pending card exposes hidden state: %+v", card)
		}
	}
	singleCard := pendingByCallID(t, first, "call_probe_single")
	if singleCard.Tool != "probe" || singleCard.Kind != agent.KindQuiz || singleCard.Mode != agent.ModeSingleSelect || singleCard.Pending != true {
		t.Fatalf("single card = %+v", singleCard)
	}
	multiCard := pendingByCallID(t, first, "call_probe_multi")
	if multiCard.Kind != agent.KindQuiz || multiCard.Mode != agent.ModeMultiSelect || !multiCard.MultiSelect {
		t.Fatalf("multi card = %+v", multiCard)
	}
	idkCard := pendingByCallID(t, first, "call_probe_idk")
	if idkCard.Kind != agent.KindQuiz || !slices.Equal(optionValues(idkCard), []string{"cos", "sin"}) {
		t.Fatalf("idk card = %+v", idkCard)
	}
	recallCard := pendingByCallID(t, first, "call_recall")
	if recallCard.Tool != "recall" || recallCard.Kind != agent.KindExplain || recallCard.Mode != agent.ModeText {
		t.Fatalf("recall card = %+v", recallCard)
	}
	askCard := pendingByCallID(t, first, "call_ask")
	if askCard.Tool != "ask_user_question" || askCard.Kind != agent.KindAsk || askCard.Mode != agent.ModeSingleSelect {
		t.Fatalf("ask card = %+v", askCard)
	}
	healedCard := pendingByCallID(t, first, "call_healed")
	if healedCard.Tool != "probe" || healedCard.Kind != agent.KindQuiz || !slices.Equal(optionValues(healedCard), []string{"yes", "no"}) {
		t.Fatalf("healed card = %+v", healedCard)
	}

	// Sibling answers may arrive in any order; only the last starts continuation.
	confidence90 := 90
	confidence30 := 30
	confidence50 := 50
	submit := func(req domain.QuestionAnswerRequest) domain.SessionSnapshot {
		t.Helper()
		if req.SessionID == "" {
			req.SessionID = sessionID
		}
		snapshot, err := h.service.SubmitQuestionAnswer(req)
		if err != nil {
			t.Fatalf("SubmitQuestionAnswer(%s): %v", req.ToolCallID, err)
		}
		return snapshot
	}

	requestsBefore := h.provider.requestCount()
	snapshot := submit(domain.QuestionAnswerRequest{
		ToolCallID:     "call_probe_multi",
		SelectedValues: []string{"four", "two"},
		Confidence:     &confidence50,
	})
	if len(snapshot.PendingQuestions) != 5 || snapshot.Session.Busy {
		t.Fatalf("after non-final sibling answer: pending=%d busy=%v", len(snapshot.PendingQuestions), snapshot.Session.Busy)
	}
	if h.provider.requestCount() != requestsBefore {
		t.Fatalf("non-final sibling answer started inference")
	}
	record = h.loadRecord(t, sessionID)
	multiResult := toolResultFor(record, "call_probe_multi")
	if multiResult == nil || multiResult.IsError {
		t.Fatalf("multi result = %+v", multiResult)
	}
	multiDetails := detailsMap(t, *multiResult)
	if multiDetails["correct"] != true || multiDetails["confidence"] != float64(50) || multiDetails["kind"] != "quiz" {
		t.Fatalf("multi answer details = %+v", multiDetails)
	}

	snapshot = submit(domain.QuestionAnswerRequest{
		ToolCallID: "call_probe_idk",
		DontKnow:   true,
		Confidence: &confidence50,
	})
	if len(snapshot.PendingQuestions) != 4 {
		t.Fatalf("after idk answer pending = %d", len(snapshot.PendingQuestions))
	}
	record = h.loadRecord(t, sessionID)
	idkResult := toolResultFor(record, "call_probe_idk")
	if idkResult == nil || idkResult.IsError {
		t.Fatalf("idk result = %+v", idkResult)
	}
	idkDetails := detailsMap(t, *idkResult)
	if idkDetails["dontKnow"] != true || idkDetails["correct"] != false {
		t.Fatalf("idk details = %+v", idkDetails)
	}
	if _, hasConfidence := idkDetails["confidence"]; hasConfidence {
		t.Fatalf("I don't know must drop confidence: %+v", idkDetails)
	}

	snapshot = submit(domain.QuestionAnswerRequest{
		ToolCallID: "call_recall",
		Text:       "It measures how fast a function changes.",
		Thinking:   "Recall from class.",
	})
	if len(snapshot.PendingQuestions) != 3 {
		t.Fatalf("after recall answer pending = %d", len(snapshot.PendingQuestions))
	}
	record = h.loadRecord(t, sessionID)
	recallResult := toolResultFor(record, "call_recall")
	if recallResult == nil || recallResult.IsError {
		t.Fatalf("recall result = %+v", recallResult)
	}
	recallDetails := detailsMap(t, *recallResult)
	if recallDetails["committed"] != "The instantaneous rate of change of a function." ||
		recallDetails["text"] != "It measures how fast a function changes." ||
		recallDetails["thinking"] != "Recall from class." {
		t.Fatalf("recall details = %+v", recallDetails)
	}
	if _, hasCorrect := recallDetails["correct"]; hasCorrect {
		t.Fatalf("explain/recall must not be client-graded: %+v", recallDetails)
	}
	for _, entry := range snapshot.Transcript {
		if entry.Kind == "question" && entry.Question != nil && entry.Question.ToolCallID == "call_recall" {
			if entry.Question.Answer == nil || entry.Question.CommittedAnswer != "The instantaneous rate of change of a function." {
				t.Fatalf("answered recall card = %+v", entry.Question)
			}
		}
	}

	snapshot = submit(domain.QuestionAnswerRequest{
		ToolCallID:     "call_ask",
		SelectedValues: []string{"leibniz"},
		Other:          "Also plain text",
		Text:           "Use Leibniz notation please.",
		Thinking:       "I prefer dy/dx.",
	})
	if len(snapshot.PendingQuestions) != 2 {
		t.Fatalf("after ask answer pending = %d", len(snapshot.PendingQuestions))
	}
	record = h.loadRecord(t, sessionID)
	askResult := toolResultFor(record, "call_ask")
	if askResult == nil || askResult.IsError {
		t.Fatalf("ask result = %+v", askResult)
	}
	askDetails := detailsMap(t, *askResult)
	if askDetails["kind"] != "ask" || askDetails["other"] != "Also plain text" ||
		askDetails["text"] != "Use Leibniz notation please." || askDetails["thinking"] != "I prefer dy/dx." {
		t.Fatalf("ask details = %+v", askDetails)
	}
	if _, hasCorrect := askDetails["correct"]; hasCorrect {
		t.Fatalf("ungraded ask must not carry correctness: %+v", askDetails)
	}

	snapshot = submit(domain.QuestionAnswerRequest{
		ToolCallID:     "call_healed",
		SelectedValues: []string{"yes"},
	})
	if len(snapshot.PendingQuestions) != 1 {
		t.Fatalf("after healed answer pending = %d", len(snapshot.PendingQuestions))
	}
	record = h.loadRecord(t, sessionID)
	healedResult := toolResultFor(record, "call_healed")
	if healedResult == nil || healedResult.IsError || detailsMap(t, *healedResult)["correct"] != true {
		t.Fatalf("healed answer = %+v", healedResult)
	}

	// Last sibling answer starts the continuation: probe_done -> automatic
	// Teacher handoff -> plan_init rewrite -> tagged quiz + explain.
	lastSnapshot := submit(domain.QuestionAnswerRequest{
		ToolCallID:     "call_probe_single",
		SelectedValues: []string{"2x"},
		Confidence:     &confidence90,
		Thinking:       "Because the power rule.",
	})
	if len(lastSnapshot.PendingQuestions) != 0 {
		t.Fatalf("last answer snapshot still pending: %+v", lastSnapshot.PendingQuestions)
	}
	afterTeaching := waitIdle(t, h, sessionID)
	if len(afterTeaching.PendingQuestions) != 2 {
		t.Fatalf("teacher pending questions = %d: %+v", len(afterTeaching.PendingQuestions), afterTeaching.PendingQuestions)
	}
	if afterTeaching.Session.Phase != "teach" || afterTeaching.Session.PendingQuestion != true {
		t.Fatalf("teacher snapshot session = %+v", afterTeaching.Session)
	}
	if h.fake.ForegroundStarts != 3 || h.fake.ForegroundStops != 3 {
		t.Fatalf("foreground after probe+handoff = %d/%d, want 3/3", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	record = h.loadRecord(t, sessionID)
	singleResult := toolResultFor(record, "call_probe_single")
	if singleResult == nil || singleResult.IsError {
		t.Fatalf("single result = %+v", singleResult)
	}
	singleDetails := detailsMap(t, *singleResult)
	if singleDetails["correct"] != true || singleDetails["confidence"] != float64(90) ||
		singleDetails["thinking"] != "Because the power rule." ||
		singleDetails["explanation"] != "Power rule gives 2x." || singleDetails["tool"] != "probe" {
		t.Fatalf("single answer details = %+v", singleDetails)
	}

	doneResult := toolResultFor(record, "call_done")
	if doneResult == nil || doneResult.IsError || detailsMap(t, *doneResult)["ok"] != true {
		t.Fatalf("probe_done result = %+v", doneResult)
	}
	handoffs := findCustom(record, domain.MarkerProbeHandoff)
	if len(handoffs) != 1 || handoffs[0].ID != "steer_probe_"+sessionID || contentText(t, handoffs[0]) != agent.HANDOFF_TEXT {
		t.Fatalf("probe handoff markers = %+v", handoffs)
	}
	if record.Tree == nil || record.Tree.Version != 2 || len(record.Tree.Nodes) != 3 {
		t.Fatalf("persisted plan tree = %+v", record.Tree)
	}
	nodeIDs := make([]string, 0, len(record.Tree.Nodes))
	for _, node := range record.Tree.Nodes {
		nodeIDs = append(nodeIDs, node.ID)
	}
	for _, want := range []string{"limits", "derivatives", "chain"} {
		if !slices.Contains(nodeIDs, want) {
			t.Fatalf("plan node ids = %v, missing %q", nodeIDs, want)
		}
	}
	planBlocks := findCustom(record, domain.MarkerPlanBlock)
	if len(planBlocks) != 1 || detailsMap(t, planBlocks[0])["planCallId"] != "call_plan~2" {
		t.Fatalf("plan blocks = %+v", planBlocks)
	}
	if toolResultFor(record, "call_plan") == nil || toolResultFor(record, "call_plan~2") == nil {
		t.Fatalf("plan_init results missing for uniquified ids")
	}

	quizCard := pendingByCallID(t, afterTeaching, "call_quiz_teacher")
	explainCard := pendingByCallID(t, afterTeaching, "call_explain_teacher")
	if quizCard.Kind != agent.KindQuiz || quizCard.NodeID != "limits" || !quizCard.RevealRequired || quizCard.Phase != "teach" {
		t.Fatalf("teacher quiz card = %+v", quizCard)
	}
	if explainCard.Kind != agent.KindExplain || explainCard.Mode != agent.ModeText || explainCard.NodeID != "derivatives" || !explainCard.RevealRequired || explainCard.Phase != "teach" {
		t.Fatalf("teacher explain card = %+v", explainCard)
	}
	teacherPendingJSON := mustJSON(t, afterTeaching.PendingQuestions)
	for _, hidden := range []string{"Limits describe values approached by a function.", "An instantaneous rate of change."} {
		if strings.Contains(teacherPendingJSON, hidden) {
			t.Fatalf("teacher pending cards leaked hidden text %q: %s", hidden, teacherPendingJSON)
		}
	}

	// The plan entry in the transcript is the rewritten v2 plan only.
	planEntries := findTranscriptKind(afterTeaching, "plan")
	if len(planEntries) != 1 || planEntries[0].Plan == nil || planEntries[0].Plan.Version != 2 {
		t.Fatalf("inline plan entries = %+v", planEntries)
	}

	// Answer the explain sibling first: committed reference appears after
	// submit, reading Thinking is projected, and no continuation starts yet.
	requestsBeforeTeacher := h.provider.requestCount()
	afterExplain := submit(domain.QuestionAnswerRequest{
		ToolCallID:      "call_explain_teacher",
		Text:            "A limit is a value a function approaches; a derivative is a rate of change.",
		ReadingThinking: "reading the derivative as a limit",
	})
	if len(afterExplain.PendingQuestions) != 1 || h.provider.requestCount() != requestsBeforeTeacher {
		t.Fatalf("after explain answer pending=%d requests=%d", len(afterExplain.PendingQuestions), h.provider.requestCount())
	}
	record = h.loadRecord(t, sessionID)
	explainResult := toolResultFor(record, "call_explain_teacher")
	if explainResult == nil || explainResult.IsError {
		t.Fatalf("explain answer result = %+v", explainResult)
	}
	explainDetails := detailsMap(t, *explainResult)
	if explainDetails["committed"] != "An instantaneous rate of change." ||
		explainDetails["text"] != "A limit is a value a function approaches; a derivative is a rate of change." ||
		explainDetails["readingThinking"] != "reading the derivative as a limit" {
		t.Fatalf("explain answer details = %+v", explainDetails)
	}
	if _, hasCorrect := explainDetails["correct"]; hasCorrect {
		t.Fatalf("explain must not be client-graded: %+v", explainDetails)
	}
	readingEntries := findTranscriptKind(afterExplain, "reading_thinking")
	if len(readingEntries) != 1 || readingEntries[0].Text != "reading the derivative as a limit" {
		t.Fatalf("reading thinking entries = %+v", readingEntries)
	}
	var answeredExplain *domain.QuestionCard
	for _, entry := range afterExplain.Transcript {
		if entry.Kind == "question" && entry.Question != nil && entry.Question.ToolCallID == "call_explain_teacher" {
			answeredExplain = entry.Question
		}
	}
	if answeredExplain == nil || answeredExplain.Pending || answeredExplain.Answer == nil ||
		answeredExplain.CommittedAnswer != "An instantaneous rate of change." {
		t.Fatalf("answered explain card = %+v", answeredExplain)
	}

	// Answer the quiz sibling last with a wrong option: Why/explanation and
	// correct values appear, and continuation settles the transcript.
	lastTeacher := submit(domain.QuestionAnswerRequest{
		ToolCallID:      "call_quiz_teacher",
		SelectedValues:  []string{"random"},
		Confidence:      &confidence30,
		Thinking:        "I guessed the random option.",
		ReadingThinking: "limits are about approaching",
	})
	if len(lastTeacher.PendingQuestions) != 0 {
		t.Fatalf("last teacher answer still pending: %+v", lastTeacher.PendingQuestions)
	}
	final := waitIdle(t, h, sessionID)
	if final.Session.Busy || final.ActiveTurn != nil || final.CanRetry || final.Session.PendingQuestion {
		t.Fatalf("final session state = %+v active=%+v canRetry=%v", final.Session, final.ActiveTurn, final.CanRetry)
	}
	if h.fake.ForegroundStarts != 4 || h.fake.ForegroundStops != 4 {
		t.Fatalf("foreground final = %d/%d, want 4/4", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	record = h.loadRecord(t, sessionID)
	quizResult := toolResultFor(record, "call_quiz_teacher")
	if quizResult == nil || quizResult.IsError {
		t.Fatalf("quiz answer result = %+v", quizResult)
	}
	quizDetails := detailsMap(t, *quizResult)
	if quizDetails["correct"] != false || quizDetails["confidence"] != float64(30) ||
		quizDetails["thinking"] != "I guessed the random option." ||
		quizDetails["readingThinking"] != "limits are about approaching" ||
		quizDetails["explanation"] != "Limits describe values approached by a function." {
		t.Fatalf("quiz answer details = %+v", quizDetails)
	}
	var answeredQuiz *domain.QuestionCard
	for _, entry := range final.Transcript {
		if entry.Kind == "question" && entry.Question != nil && entry.Question.ToolCallID == "call_quiz_teacher" {
			answeredQuiz = entry.Question
		}
	}
	if answeredQuiz == nil || answeredQuiz.Pending || answeredQuiz.Answer == nil {
		t.Fatalf("answered quiz card = %+v", answeredQuiz)
	}
	if answeredQuiz.Explanation != "Limits describe values approached by a function." ||
		!slices.Equal(answeredQuiz.CorrectValues, []string{"approach"}) ||
		answeredQuiz.Answer.Correct == nil || *answeredQuiz.Answer.Correct != false {
		t.Fatalf("answered quiz hidden state = %+v", answeredQuiz)
	}
	foundClosing := false
	for _, entry := range findTranscriptKind(final, "assistant_text") {
		if entry.Text == "Both checks complete. Great work." && entry.Status == "complete" {
			foundClosing = true
		}
	}
	if !foundClosing {
		t.Fatalf("closing assistant entry missing: %+v", final.Transcript)
	}

	// Every provider tool call ID is unique across the record and paired with
	// exactly one tool result.
	allIDs := map[string]bool{}
	for _, message := range record.Messages {
		if message.Role != domain.RoleAssistant {
			continue
		}
		for _, call := range agent.ToolCallsOfMessage(message) {
			if call.ID == "" {
				t.Fatalf("tool call %q has empty id", call.Name)
			}
			if allIDs[call.ID] {
				t.Fatalf("duplicate tool call id %q", call.ID)
			}
			allIDs[call.ID] = true
			if results := toolResultsFor(record, call.ID); len(results) != 1 {
				t.Fatalf("tool call %s has %d results, want 1", call.ID, len(results))
			}
		}
	}
	if allIDs["call_plan"] == false || allIDs["call_plan~2"] == false {
		t.Fatalf("plan_init ids = %v", allIDs)
	}

	// Provider requests: role prompts, tool registries and the verbatim Teacher handoff.
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 6 {
		t.Fatalf("provider requests = %d, want 6", len(reqs))
	}
	if reqs[0].Path != "/v1/chat/completions" || reqs[0].header("Authorization") != "Bearer "+secret {
		t.Fatalf("first provider request = %+v", reqs[0])
	}
	if model, _ := reqs[0].Parsed["model"].(string); model != "gpt-teach" {
		t.Fatalf("request model = %q", model)
	}
	proberSystem := prompts.Compose(prompts.AgentProber)
	teacherSystem := prompts.Compose(prompts.AgentTeacher)
	if reqs[0].system() != proberSystem {
		t.Fatalf("prober system prompt mismatch")
	}
	for _, name := range []string{"probe", "recall", "ask_user_question", "probe_done", "read", "ls", "find", "grep"} {
		if !slices.Contains(reqs[0].toolNames(), name) {
			t.Fatalf("prober tools %v missing %q", reqs[0].toolNames(), name)
		}
	}
	for _, forbidden := range []string{"quiz", "explain", "plan_init", "problem"} {
		if slices.Contains(reqs[0].toolNames(), forbidden) {
			t.Fatalf("prober tools %v include %q", reqs[0].toolNames(), forbidden)
		}
	}
	if reqs[1].system() != proberSystem {
		t.Fatalf("probe_done continuation used wrong system prompt")
	}
	if raw := string(reqs[1].Raw); !strings.Contains(raw, "call_probe_single") || !strings.Contains(raw, "call_bad_probe") {
		t.Fatalf("probe continuation missing sibling answer results: %s", raw)
	}
	if reqs[2].system() != teacherSystem {
		t.Fatalf("teacher system prompt mismatch")
	}
	for _, name := range []string{"plan_init", "quiz", "explain", "ask_user_question", "read", "ls", "find", "grep"} {
		if !slices.Contains(reqs[2].toolNames(), name) {
			t.Fatalf("teacher tools %v missing %q", reqs[2].toolNames(), name)
		}
	}
	if slices.Contains(reqs[2].toolNames(), "probe_done") || slices.Contains(reqs[2].toolNames(), "probe") {
		t.Fatalf("teacher tools %v include prober tools", reqs[2].toolNames())
	}
	if !strings.Contains(reqs[2].messageText(), agent.HANDOFF_TEXT) {
		t.Fatalf("teacher request missing handoff text: %s", reqs[2].messageText())
	}
	if raw := string(reqs[3].Raw); !strings.Contains(raw, `"name":"plan_init"`) {
		t.Fatalf("second teacher request missing first plan_init context: %s", raw)
	}
	if raw := string(reqs[4].Raw); !strings.Contains(raw, "call_plan~2") {
		t.Fatalf("second plan request missing uniquified plan call: %s", raw)
	}

	// Revisions are contiguous per session and match the final snapshot.
	lastBySession := assertContiguousRevisions(t, h.emitter.snapshot())
	if final.Revision != lastBySession[sessionID] {
		t.Fatalf("final snapshot revision = %d, want %d", final.Revision, lastBySession[sessionID])
	}
	if final.Revision == 0 {
		t.Fatal("teaching flow emitted no events")
	}
}
