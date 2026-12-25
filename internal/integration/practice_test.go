package integration_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
)

func practiceCards(snapshot domain.SessionSnapshot) []domain.PracticeCard {
	var out []domain.PracticeCard
	for _, entry := range snapshot.Transcript {
		if entry.Kind == "practice_problem" && entry.Practice != nil {
			out = append(out, *entry.Practice)
		}
	}
	return out
}

func TestIntegrationPracticeModelAndLearnerConcludeFlow(t *testing.T) {
	h := newHarness(t)
	configureOpenAI(t, h, "sk-practice-integration-654321", "gpt-practice")

	created, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession practice: %v", err)
	}
	sessionID := created.Session.ID

	problem1 := map[string]any{
		"statement":     "Integrate $x$.",
		"mode":          "recall",
		"modelSolution": "$x^2/2 + C$",
	}
	problem2 := map[string]any{
		"statement":     "Differentiate $x^2$.",
		"mode":          "recall",
		"modelSolution": "$2x$",
	}
	concludeModel := map[string]any{
		"outcome":   "solved",
		"verdict":   "Correct integral.",
		"rung":      "R0",
		"missClass": nil,
		"retest":    false,
	}
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{{ID: "call_problem1", Name: "problem", Arguments: string(rawJSON(t, problem1))}}},
		scriptedResponse{Text: "Keep working, no conclusion yet."},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_conclude_model", Name: "conclude", Arguments: string(rawJSON(t, concludeModel))}}},
		scriptedResponse{Text: "Well done."},
		scriptedResponse{Calls: []scriptedCall{{ID: "call_problem2", Name: "problem", Arguments: string(rawJSON(t, problem2))}}},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Give me a calculus problem."}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	posed := waitIdle(t, h, sessionID)
	if posed.Practice == nil || posed.Practice.ActiveProblemCallID != "call_problem1" || posed.Practice.Paused {
		t.Fatalf("posed practice = %+v", posed.Practice)
	}
	if strings.Contains(mustJSON(t, posed), "$x^2/2 + C$") {
		t.Fatalf("posed snapshot leaks model solution")
	}

	// Text StartTurn and Next are refused while a problem is active, and
	// thinking input is validated before persistence.
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "typed text while active"}); err == nil {
		t.Fatal("StartTurn while practice problem active succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.RequestNextPracticeProblem(sessionID); err == nil {
		t.Fatal("RequestNext while practice problem active succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: sessionID, Text: "thought", ProblemCallID: "wrong_problem"}); err == nil {
		t.Fatal("wrong problem call id accepted")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: sessionID, Text: "   ", ProblemCallID: "call_problem1"}); err == nil {
		t.Fatal("empty practice thinking accepted")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: "sess_missing", Text: "thought"}); err == nil {
		t.Fatal("thinking on missing session succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if h.provider.requestCount() != 1 || h.fake.ForegroundStarts != 1 {
		t.Fatalf("rejected practice calls had side effects: requests=%d starts=%d", h.provider.requestCount(), h.fake.ForegroundStarts)
	}

	// 2. First thinking submission is recorded but does not conclude.
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: sessionID, Text: "first thought", ProblemCallID: "call_problem1"}); err != nil {
		t.Fatalf("SubmitPracticeThinking first: %v", err)
	}
	afterFirstThinking := waitIdle(t, h, sessionID)
	record := h.loadRecord(t, sessionID)
	thinkingMarkers := findCustom(record, domain.MarkerPracticeThinking)
	if len(thinkingMarkers) != 1 || !strings.Contains(contentText(t, thinkingMarkers[0]), "first thought") {
		t.Fatalf("thinking markers = %+v", thinkingMarkers)
	}
	if active := agent.ActiveProblemOf(record.Messages); active == nil || active.ToolCallID != "call_problem1" {
		t.Fatalf("thinking must not conclude active problem: %+v", active)
	}
	if agent.PracticePaused(record.Messages) || afterFirstThinking.NextPracticeAvailable {
		t.Fatalf("thinking unexpectedly paused practice")
	}
	if cards := practiceCards(afterFirstThinking); len(cards) != 1 || cards[0].Concluded {
		t.Fatalf("cards after first thinking = %+v", cards)
	}
	for _, entry := range afterFirstThinking.Transcript {
		if entry.Kind == "practice_thinking" && entry.Text != "first thought" {
			t.Fatalf("practice thinking entry = %+v", entry)
		}
	}
	if h.fake.ForegroundStarts != 2 || h.fake.ForegroundStops != 2 {
		t.Fatalf("foreground after first thinking = %d/%d, want 2/2", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	// 3. Second thinking submission lets the Practitioner model conclude; the
	// turn then closes with prose and practice pauses with the solution revealed.
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: sessionID, Text: "$x^2/2 + C$", ProblemCallID: "call_problem1"}); err != nil {
		t.Fatalf("SubmitPracticeThinking second: %v", err)
	}
	afterModelConclude := waitIdle(t, h, sessionID)
	record = h.loadRecord(t, sessionID)
	if markers := findCustom(record, domain.MarkerPracticeThinking); len(markers) != 2 {
		t.Fatalf("thinking markers after second = %d, want 2", len(markers))
	}
	concludeResult := toolResultFor(record, "call_conclude_model")
	if concludeResult == nil || concludeResult.IsError {
		t.Fatalf("model conclude result = %+v", concludeResult)
	}
	if got := contentText(t, *concludeResult); got != agent.CONCLUDE_ACK_TEXT {
		t.Fatalf("model conclude result content = %q, want %q", got, agent.CONCLUDE_ACK_TEXT)
	}
	if trimmed := strings.TrimSpace(string(concludeResult.Details)); trimmed != "" && trimmed != "null" {
		t.Fatalf("model conclude result details = %q, want null", trimmed)
	}
	if active := agent.ActiveProblemOf(record.Messages); active != nil || !agent.PracticePaused(record.Messages) {
		t.Fatalf("after model conclude active=%+v paused=%v", active, agent.PracticePaused(record.Messages))
	}
	if afterModelConclude.Practice == nil || afterModelConclude.Practice.ActiveProblemCallID != "" || !afterModelConclude.Practice.Paused || !afterModelConclude.NextPracticeAvailable {
		t.Fatalf("practice view after model conclude = %+v next=%v", afterModelConclude.Practice, afterModelConclude.NextPracticeAvailable)
	}
	cards := practiceCards(afterModelConclude)
	if len(cards) != 1 || !cards[0].Concluded || cards[0].Outcome != "solved" || cards[0].ModelSolution != "$x^2/2 + C$" {
		t.Fatalf("concluded practice card = %+v", cards)
	}
	if !strings.Contains(mustJSON(t, afterModelConclude), "$x^2/2 + C$") {
		t.Fatalf("concluded snapshot missing revealed model solution")
	}
	thinkingEntries := findTranscriptKind(afterModelConclude, "practice_thinking")
	if len(thinkingEntries) != 2 || thinkingEntries[0].Text != "first thought" || thinkingEntries[1].Text != "$x^2/2 + C$" {
		t.Fatalf("practice thinking transcript = %+v", thinkingEntries)
	}
	if h.fake.ForegroundStarts != 3 || h.fake.ForegroundStops != 3 {
		t.Fatalf("foreground after model conclude = %d/%d, want 3/3", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 4 {
		t.Fatalf("provider requests after model conclude = %d, want 4", len(reqs))
	}
	if reqs[0].system() != prompts.Compose(prompts.AgentPractice) {
		t.Fatal("practice system prompt mismatch")
	}
	for _, forbidden := range []string{"quiz", "probe", "plan_init", "explain"} {
		if slices.Contains(reqs[0].toolNames(), forbidden) {
			t.Fatalf("practice tools %v include %q", reqs[0].toolNames(), forbidden)
		}
	}
	if !strings.Contains(reqs[2].messageText(), "first thought") || !strings.Contains(reqs[2].messageText(), "Your thinking") {
		t.Fatalf("model conclude request missing thinking markers: %s", reqs[2].messageText())
	}
	lastAssistant := assistantMessages(record)
	if len(lastAssistant) == 0 || contentText(t, lastAssistant[len(lastAssistant)-1]) != "Well done." {
		t.Fatalf("closing prose assistant missing")
	}

	// 4. Next is explicit: RequestNext starts a turn and poses problem 2.
	if _, err := h.service.RequestNextPracticeProblem(sessionID); err != nil {
		t.Fatalf("RequestNextPracticeProblem: %v", err)
	}
	afterNext := waitIdle(t, h, sessionID)
	record = h.loadRecord(t, sessionID)
	if markers := findCustom(record, domain.MarkerPracticeNext); len(markers) != 1 || contentText(t, markers[0]) != agent.NEXT_PROBLEM_TEXT {
		t.Fatalf("practice-next markers = %+v", markers)
	}
	if active := agent.ActiveProblemOf(record.Messages); active == nil || active.ToolCallID != "call_problem2" {
		t.Fatalf("active after Next = %+v", active)
	}
	if afterNext.Practice == nil || afterNext.Practice.ActiveProblemCallID != "call_problem2" || afterNext.Practice.Paused || afterNext.NextPracticeAvailable {
		t.Fatalf("practice view after next = %+v next=%v", afterNext.Practice, afterNext.NextPracticeAvailable)
	}
	cards = practiceCards(afterNext)
	if len(cards) != 2 || cards[0].ModelSolution != "$x^2/2 + C$" || cards[1].ProblemCallID != "call_problem2" ||
		cards[1].Concluded || cards[1].ModelSolution != "" {
		t.Fatalf("cards after next = %+v", cards)
	}
	if strings.Contains(mustJSON(t, afterNext), "$2x$") {
		t.Fatalf("active second problem leaked model solution: %s", mustJSON(t, afterNext))
	}
	if h.fake.ForegroundStarts != 4 || h.fake.ForegroundStops != 4 {
		t.Fatalf("foreground after Next = %d/%d, want 4/4", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	reqs = h.provider.requestsSnapshot()
	if len(reqs) != 5 || !strings.Contains(reqs[4].messageText(), agent.NEXT_PROBLEM_TEXT) {
		t.Fatalf("next provider request count=%d text=%q", len(reqs), reqs[len(reqs)-1].messageText())
	}

	// Next while a problem is active is refused.
	if _, err := h.service.RequestNextPracticeProblem(sessionID); err == nil {
		t.Fatal("RequestNext while active succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}

	// 5. Learner-initiated conclude synthesizes a clean pair with no inference
	// or foreground service activity.
	requestsBeforeLearner := h.provider.requestCount()
	startsBeforeLearner := h.fake.ForegroundStarts
	stopsBeforeLearner := h.fake.ForegroundStops
	afterLearner, err := h.service.ConcludePracticeProblem(domain.ConcludePracticeRequest{SessionID: sessionID, Outcome: "solvedWithHints"})
	if err != nil {
		t.Fatalf("ConcludePracticeProblem learner: %v", err)
	}
	if h.provider.requestCount() != requestsBeforeLearner || h.fake.ForegroundStarts != startsBeforeLearner || h.fake.ForegroundStops != stopsBeforeLearner {
		t.Fatalf("learner conclude performed inference or touched foreground service")
	}
	if afterLearner.Practice == nil || afterLearner.Practice.ActiveProblemCallID != "" || !afterLearner.Practice.Paused || !afterLearner.NextPracticeAvailable {
		t.Fatalf("practice view after learner conclude = %+v next=%v", afterLearner.Practice, afterLearner.NextPracticeAvailable)
	}
	record = h.loadRecord(t, sessionID)
	syntheticID := agent.DismissalConcludeCallID("call_problem2")
	syntheticResult := toolResultFor(record, syntheticID)
	if syntheticResult == nil || syntheticResult.IsError {
		t.Fatalf("synthetic conclude result = %+v", syntheticResult)
	}
	syntheticDetails := detailsMap(t, *syntheticResult)
	if syntheticDetails["outcome"] != "solvedWithHints" || syntheticDetails["problemCallId"] != "call_problem2" {
		t.Fatalf("synthetic conclude details = %+v", syntheticDetails)
	}
	cards = practiceCards(afterLearner)
	if len(cards) != 2 || !cards[1].Concluded || cards[1].Outcome != "solvedWithHints" || cards[1].ModelSolution != "$2x$" {
		t.Fatalf("cards after learner conclude = %+v", cards)
	}
	if !strings.Contains(mustJSON(t, afterLearner), "$2x$") {
		t.Fatalf("learner concluded snapshot missing revealed solution")
	}

	// Invalid and no-active learner concludes are rejected.
	if _, err := h.service.ConcludePracticeProblem(domain.ConcludePracticeRequest{SessionID: sessionID, Outcome: "bogus"}); err == nil {
		t.Fatal("invalid conclude outcome succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := h.service.ConcludePracticeProblem(domain.ConcludePracticeRequest{SessionID: sessionID, Outcome: "solved"}); err == nil {
		t.Fatal("conclude with no active problem succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: sessionID, Text: "more"}); err == nil {
		t.Fatal("thinking with no active problem succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}

	// Practice-only methods refuse Teaching Sessions.
	teach, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession teach: %v", err)
	}
	teachID := teach.Session.ID
	if _, err := h.service.RequestNextPracticeProblem(teachID); err == nil {
		t.Fatal("RequestNext on teach session succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.ConcludePracticeProblem(domain.ConcludePracticeRequest{SessionID: teachID, Outcome: "solved"}); err == nil {
		t.Fatal("learner conclude on teach session succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}
	if _, err := h.service.SubmitPracticeThinking(domain.PracticeThinkingRequest{SessionID: teachID, Text: "thought"}); err == nil {
		t.Fatal("practice thinking on teach session succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidState)
	}

	// Revisions stay contiguous and match the final snapshot revision.
	final, err := h.service.GetSessionSnapshot(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if final.Revision != last[sessionID] || final.Revision == 0 {
		t.Fatalf("final snapshot revision = %d, want %d", final.Revision, last[sessionID])
	}
}
