package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestPracticeFlowProblemThinkingConcludeNextLearnerConclude(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_practice", domain.KindPractice)

	problem1, _ := json.Marshal(map[string]any{
		"statement":     "Integrate $x$.",
		"mode":          "recall",
		"modelSolution": "$x^2/2 + C$",
	})
	problem2, _ := json.Marshal(map[string]any{
		"statement":     "Differentiate $x^2$.",
		"mode":          "recall",
		"modelSolution": "$2x$",
	})
	conclude, _ := json.Marshal(map[string]any{
		"outcome":   "solved",
		"verdict":   "Correct integral.",
		"rung":      "R0",
		"missClass": nil,
		"retest":    false,
	})
	badProblemWhilePaused, _ := json.Marshal(map[string]any{
		"statement":     "Premature next problem.",
		"mode":          "recall",
		"modelSolution": "nope",
	})
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{{ID: "call_problem1", Name: "problem", Arguments: string(problem1)}}},
		scriptedResponse{Text: "Show your steps."},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_conclude", Name: "conclude", Arguments: string(conclude)}}},
		scriptedResponse{Text: "Well done."},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_problem2", Name: "problem", Arguments: string(problem2)}}},
		// Paused rejection test turn: model tries to pose while paused, gets an
		// error result, then closes with text.
		scriptedResponse{Calls: []scriptedCall{{ID: "call_problem_paused", Name: "problem", Arguments: string(badProblemWhilePaused)}}},
		scriptedResponse{Text: "Let's discuss the concluded problem."},
	)

	// 1. Pose first problem.
	if err := h.eng.StartTurn("sess_practice", "Give me a calculus problem.", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_practice")
	rec := h.load("sess_practice")
	problemResult := toolResultFor(rec, "call_problem1")
	if problemResult == nil || problemResult.IsError {
		t.Fatalf("problem result = %+v", problemResult)
	}
	if text := contentText(*problemResult); text != agent.ProblemPosedText {
		t.Fatalf("problem content = %q, want %q", text, agent.ProblemPosedText)
	}
	if !isNullDetails(problemResult.Details) {
		t.Fatalf("problem result details = %s, want null", string(problemResult.Details))
	}
	active := agent.ActiveProblemOf(rec.Messages)
	if active == nil || active.ToolCallID != "call_problem1" {
		t.Fatalf("active problem = %+v", active)
	}
	if agent.PracticePaused(rec.Messages) {
		t.Fatal("practice paused right after pose")
	}
	if h.platform.ForegroundStarts != 1 || h.platform.ForegroundStops != 1 {
		t.Fatalf("foreground = %d/%d, want 1/1", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	if hasTool(h.provider.requests()[0].toolNames(), "quiz") || hasTool(h.provider.requests()[0].toolNames(), "plan_init") {
		t.Fatalf("practice exposed non-practice tools: %v", h.provider.requests()[0].toolNames())
	}
	if !hasTool(h.provider.requests()[0].toolNames(), "problem") || !hasTool(h.provider.requests()[0].toolNames(), "conclude") {
		t.Fatalf("practice tools = %v", h.provider.requests()[0].toolNames())
	}

	// While a problem is active, text StartTurn is rejected in favour of Practice Thinking.
	if err := h.eng.StartTurn("sess_practice", "typed message", nil); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("StartTurn while active problem code = %q", appError(t, err).Code)
	}

	// Validation: thinking requires active problem/text; wrong problemCallID rejected.
	if err := h.eng.SubmitPracticeThinking("sess_practice", "thought", "call_wrong"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("wrong problem id code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitPracticeThinking("sess_practice", "   ", "call_problem1"); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("empty thinking code = %q", appError(t, err).Code)
	}

	// 2. Practice thinking marker starts a Turn and persists write-ahead.
	if err := h.eng.SubmitPracticeThinking("sess_practice", "I think it is x^2/2", "call_problem1"); err != nil {
		t.Fatalf("SubmitPracticeThinking: %v", err)
	}
	h.eng.Wait("sess_practice")
	rec = h.load("sess_practice")
	thinking := findCustom(rec, domain.MarkerPracticeThinking)
	if thinking == nil {
		t.Fatalf("missing practice-thinking marker")
	}
	if contentText(*thinking) != "Your thinking:\nI think it is x^2/2" {
		t.Fatalf("thinking content = %q", contentText(*thinking))
	}
	thinkingDetails := detailsMap(t, *thinking)
	if thinkingDetails["problemCallId"] != "call_problem1" || thinkingDetails["text"] != "I think it is x^2/2" {
		t.Fatalf("thinking details = %+v", thinkingDetails)
	}
	if agent.ActiveProblemOf(rec.Messages) == nil {
		t.Fatalf("thinking must not conclude the problem")
	}
	assertContiguousRevisions(t, h.events.snapshot())

	// 3. Model concludes the problem; same Turn continues to prose then stops.
	if err := h.eng.SubmitPracticeThinking("sess_practice", "x^2/2 + C", "call_problem1"); err != nil {
		t.Fatalf("SubmitPracticeThinking 2: %v", err)
	}
	h.eng.Wait("sess_practice")
	rec = h.load("sess_practice")
	concludeResult := toolResultFor(rec, "call_conclude")
	if concludeResult == nil || concludeResult.IsError {
		t.Fatalf("conclude result = %+v", concludeResult)
	}
	if contentText(*concludeResult) != agent.CONCLUDE_ACK_TEXT {
		t.Fatalf("conclude content = %q", contentText(*concludeResult))
	}
	if !isNullDetails(concludeResult.Details) {
		t.Fatalf("conclude details = %s, want null", string(concludeResult.Details))
	}
	if agent.ActiveProblemOf(rec.Messages) != nil {
		t.Fatalf("active problem after conclude should be nil")
	}
	if !agent.PracticePaused(rec.Messages) {
		t.Fatalf("practice should be paused after conclude")
	}
	assistants := assistantMessages(rec)
	lastAssistant := assistants[len(assistants)-1]
	if contentText(lastAssistant) != "Well done." || lastAssistant.StopReason != "stop" {
		t.Fatalf("closing prose assistant = %+v", lastAssistant)
	}
	// The model's conclude call carries the committed solution hidden in args.
	var concludeArgs map[string]any
	for _, m := range rec.Messages {
		if m.Role != domain.RoleAssistant {
			continue
		}
		for _, call := range agent.ToolCallsOfMessage(m) {
			if call.Name == "problem" {
				concludeArgs = call.Arguments
			}
		}
	}
	if concludeArgs["modelSolution"] != "$x^2/2 + C$" {
		t.Fatalf("problem call args = %+v", concludeArgs)
	}
	if len(h.provider.requests()) != 4 {
		t.Fatalf("provider requests = %d, want 4", len(h.provider.requests()))
	}

	// RequestNext before ... is valid only when paused. Next is rejected while active;
	// here paused, so Next starts the next Turn and poses problem 2.
	if err := h.eng.RequestNextPracticeProblem("sess_practice"); err != nil {
		t.Fatalf("RequestNextPracticeProblem: %v", err)
	}
	h.eng.Wait("sess_practice")
	rec = h.load("sess_practice")
	nextMarker := findCustom(rec, domain.MarkerPracticeNext)
	if nextMarker == nil || contentText(*nextMarker) != agent.NEXT_PROBLEM_TEXT {
		t.Fatalf("next marker = %+v", nextMarker)
	}
	problem2Result := toolResultFor(rec, "call_problem2")
	if problem2Result == nil || problem2Result.IsError {
		t.Fatalf("problem2 result = %+v", problem2Result)
	}
	if active := agent.ActiveProblemOf(rec.Messages); active == nil || active.ToolCallID != "call_problem2" {
		t.Fatalf("active after next = %+v", active)
	}
	// Next while active is rejected.
	if err := h.eng.RequestNextPracticeProblem("sess_practice"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("next while active code = %q", appError(t, err).Code)
	}

	// 4. Learner-initiated conclude synthesizes a clean conclude pair and runs
	// no inference / starts no foreground service.
	requestsBefore := len(h.provider.requests())
	startsBefore := h.platform.ForegroundStarts
	if err := h.eng.ConcludePracticeProblem("sess_practice", "movedOn"); err != nil {
		t.Fatalf("ConcludePracticeProblem: %v", err)
	}
	if len(h.provider.requests()) != requestsBefore {
		t.Fatalf("learner conclude ran inference")
	}
	if h.platform.ForegroundStarts != startsBefore {
		t.Fatalf("learner conclude started foreground service")
	}
	rec = h.load("sess_practice")
	if agent.ActiveProblemOf(rec.Messages) != nil || !agent.PracticePaused(rec.Messages) {
		t.Fatalf("learner conclude did not pause practice")
	}
	synthetic := toolResultFor(rec, agent.DismissalConcludeCallID("call_problem2"))
	if synthetic == nil || synthetic.IsError {
		t.Fatalf("synthetic learner conclude result = %+v", synthetic)
	}
	synDetails := detailsMap(t, *synthetic)
	if synDetails["outcome"] != "movedOn" || synDetails["problemCallId"] != "call_problem2" {
		t.Fatalf("synthetic conclude details = %+v", synDetails)
	}
	// Invalid learner outcome and no-active-problem are rejected.
	if err := h.eng.ConcludePracticeProblem("sess_practice", "bogus"); appError(t, err).Code != domain.CodeInvalidInput {
		t.Fatalf("bad outcome code = %q", appError(t, err).Code)
	}
	if err := h.eng.ConcludePracticeProblem("sess_practice", "solved"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("conclude no active code = %q", appError(t, err).Code)
	}
	if err := h.eng.SubmitPracticeThinking("sess_practice", "more", ""); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("thinking paused code = %q", appError(t, err).Code)
	}

	// 5. Model trying to pose a problem while paused gets an error result and
	// the Turn continues to closing prose; no new active problem appears.
	if err := h.eng.StartTurn("sess_practice", "Let's discuss the last problem.", nil); err != nil {
		t.Fatalf("StartTurn paused discussion: %v", err)
	}
	h.eng.Wait("sess_practice")
	rec = h.load("sess_practice")
	pausedResult := toolResultFor(rec, "call_problem_paused")
	if pausedResult == nil || !pausedResult.IsError {
		t.Fatalf("paused problem result = %+v, want isError", pausedResult)
	}
	if !strings.Contains(contentText(*pausedResult), "last problem is concluded") {
		t.Fatalf("paused rejection content = %q", contentText(*pausedResult))
	}
	if agent.ActiveProblemOf(rec.Messages) != nil {
		t.Fatalf("paused problem rejection must not activate a problem")
	}
	if h.platform.ForegroundStarts != h.platform.ForegroundStops {
		t.Fatalf("foreground starts=%d stops=%d", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func TestPracticeRejectsModelProblemWhileActiveAndConcludeWithoutActive(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_practice_2", domain.KindPractice)
	problem, _ := json.Marshal(map[string]any{
		"statement":     "First?",
		"mode":          "recall",
		"modelSolution": "Solution",
	})
	second, _ := json.Marshal(map[string]any{
		"statement":     "Second?",
		"mode":          "recall",
		"modelSolution": "Solution 2",
	})
	concludeBad, _ := json.Marshal(map[string]any{
		"outcome":   "solved",
		"verdict":   "ok",
		"rung":      nil,
		"missClass": nil,
		"retest":    false,
	})
	// A single assistant message with problem -> conclude -> problem:
	// problem poses and terminates immediately; later calls must be skipped.
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_p1", Name: "problem", Arguments: string(problem)},
			{ID: "call_c_skipped", Name: "conclude", Arguments: string(concludeBad)},
			{ID: "call_p_skipped", Name: "problem", Arguments: string(second)},
		}},
	)
	if err := h.eng.StartTurn("sess_practice_2", "Start", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_practice_2")
	rec := h.load("sess_practice_2")
	if toolResultFor(rec, "call_p1") == nil {
		t.Fatalf("missing first problem result")
	}
	if toolResultFor(rec, "call_c_skipped") != nil || toolResultFor(rec, "call_p_skipped") != nil {
		t.Fatalf("calls after terminating problem must not execute")
	}
	if active := agent.ActiveProblemOf(rec.Messages); active == nil || active.ToolCallID != "call_p1" {
		t.Fatalf("active = %+v", active)
	}

	// A second problem proposed while the first is still active is rejected by
	// the turn-scoped practice gate; the Turn continues to closing prose.
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{{ID: "call_p2_bad", Name: "problem", Arguments: string(second)}}},
		scriptedResponse{Text: "Staying on the current problem."},
	)
	if err := h.eng.SubmitPracticeThinking("sess_practice_2", "still working", "call_p1"); err != nil {
		t.Fatalf("SubmitPracticeThinking: %v", err)
	}
	h.eng.Wait("sess_practice_2")
	rec = h.load("sess_practice_2")
	bad := toolResultFor(rec, "call_p2_bad")
	if bad == nil || !bad.IsError || !strings.Contains(contentText(*bad), "already active") {
		t.Fatalf("active problem rejection = %+v", bad)
	}
	if active := agent.ActiveProblemOf(rec.Messages); active == nil || active.ToolCallID != "call_p1" {
		t.Fatalf("active problem changed after rejected pose: %+v", active)
	}
}

func TestPracticeConcludeWithoutActiveAndNextConstraints(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_practice_3", domain.KindPractice)
	// Next before any problem is concluded.
	if err := h.eng.RequestNextPracticeProblem("sess_practice_3"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("next before problem code = %q", appError(t, err).Code)
	}
	// Conclude with no active problem.
	if err := h.eng.ConcludePracticeProblem("sess_practice_3", "solved"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("conclude no active code = %q", appError(t, err).Code)
	}
	// Thinking with no active problem.
	if err := h.eng.SubmitPracticeThinking("sess_practice_3", "x", ""); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("thinking no active code = %q", appError(t, err).Code)
	}
	// Practice-only methods refuse a Teaching Session.
	h.createSession("sess_teach_x", domain.KindTeach)
	if err := h.eng.RequestNextPracticeProblem("sess_teach_x"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("next teach code = %q", appError(t, err).Code)
	}
	if err := h.eng.ConcludePracticeProblem("sess_teach_x", "solved"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("conclude teach code = %q", appError(t, err).Code)
	}
}
