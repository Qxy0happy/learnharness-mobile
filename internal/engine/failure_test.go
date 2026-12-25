package engine_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

const outputLimitTestMessage = "The model hit an output limit before this response produced a reply. Lower the thinking level if supported. If Retry isn't available, send a new message to continue."

func TestProviderErrorPersistsFailureAndRetryOmitsFailedAttempt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_err", domain.KindTeach)
	h.provider.push(
		scriptedResponse{Status: 500, Body: `{"error":{"message":"upstream boom ` + testAPIKey + `"}}`},
		scriptedResponse{Text: "Recovered after retry."},
	)
	if err := h.eng.StartTurn("sess_err", "Hello, tutor.", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_err")
	rec := h.load("sess_err")
	if len(rec.Messages) != 2 {
		t.Fatalf("messages = %d, want user + failed assistant", len(rec.Messages))
	}
	failed := rec.Messages[1]
	if failed.Role != domain.RoleAssistant || failed.StopReason != "error" {
		t.Fatalf("failed assistant = %+v", failed)
	}
	if failed.ErrorMessage == "" || strings.Contains(failed.ErrorMessage, testAPIKey) {
		t.Fatalf("failed errorMessage = %q (must be non-empty and never contain the API key)", failed.ErrorMessage)
	}
	if !context.CanRetry(rec.Messages) {
		t.Fatalf("failed turn is not retryable: %+v", rec.Messages)
	}
	settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.SessionID == "sess_err" && ev.Type == domain.EventTurnSettled
	})
	if settled.Status != "failed" || settled.Error == nil || settled.Error.Code != domain.CodeProviderError {
		t.Fatalf("settled = %+v", settled)
	}
	if strings.Contains(settled.Error.Message, testAPIKey) {
		t.Fatalf("event error leaked API key: %q", settled.Error.Message)
	}
	if h.platform.ForegroundStarts != 1 || h.platform.ForegroundStops != 1 {
		t.Fatalf("foreground = %d/%d, want 1/1", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}

	if err := h.eng.RetryTurn("sess_err"); err != nil {
		t.Fatalf("RetryTurn: %v", err)
	}
	h.eng.Wait("sess_err")
	rec = h.load("sess_err")
	if len(rec.Messages) != 3 {
		t.Fatalf("messages after retry = %d, want user, failed attempt, new assistant", len(rec.Messages))
	}
	if rec.Messages[1].StopReason != "error" || rec.Messages[1].ErrorMessage == "" {
		t.Fatalf("failed attempt was not preserved on disk: %+v", rec.Messages[1])
	}
	newAssistant := rec.Messages[2]
	if newAssistant.Role != domain.RoleAssistant || newAssistant.StopReason != "stop" || contentText(newAssistant) != "Recovered after retry." {
		t.Fatalf("retry assistant = %+v", newAssistant)
	}
	if context.CanRetry(rec.Messages) {
		t.Fatalf("successful retry must clear retryability")
	}
	reqs := h.provider.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	for _, m := range reqs[1].messages() {
		if m["role"] == "assistant" {
			t.Fatalf("retry provider context included failed assistant: %+v", m)
		}
	}
	if h.platform.ForegroundStarts != 2 || h.platform.ForegroundStops != 2 {
		t.Fatalf("foreground after retry = %d/%d, want 2/2", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	assertContiguousRevisions(t, h.events.snapshot())

	// Retrying a clean record is rejected without side effects.
	if err := h.eng.RetryTurn("sess_err"); appError(t, err).Code != domain.CodeInvalidState {
		t.Fatalf("retry clean code = %q", appError(t, err).Code)
	}
}

func TestEmptyOutputLimitFailsAndTruncatedLengthSucceeds(t *testing.T) {
	t.Parallel()
	t.Run("empty length is a retryable failure", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, harnessOpts{})
		h.createSession("sess_len_empty", domain.KindTeach)
		h.provider.push(
			scriptedResponse{Finish: "length"},
			scriptedResponse{Text: "Recovered."},
		)
		if err := h.eng.StartTurn("sess_len_empty", "Question", nil); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		h.eng.Wait("sess_len_empty")
		rec := h.load("sess_len_empty")
		last := rec.Messages[len(rec.Messages)-1]
		if last.Role != domain.RoleAssistant || last.StopReason != "error" || last.ErrorMessage != outputLimitTestMessage {
			t.Fatalf("empty length assistant = %+v", last)
		}
		settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
			return ev.SessionID == "sess_len_empty" && ev.Type == domain.EventTurnSettled
		})
		if settled.Status != "failed" || settled.Error == nil || settled.Error.Message != outputLimitTestMessage || settled.Error.Code != domain.CodeProviderError {
			t.Fatalf("settled = %+v", settled)
		}
		if !context.CanRetry(rec.Messages) {
			t.Fatalf("empty length failure must be retryable")
		}
		if err := h.eng.RetryTurn("sess_len_empty"); err != nil {
			t.Fatalf("RetryTurn: %v", err)
		}
		h.eng.Wait("sess_len_empty")
		rec = h.load("sess_len_empty")
		if contentText(rec.Messages[len(rec.Messages)-1]) != "Recovered." {
			t.Fatalf("retry after output limit failed")
		}
	})

	t.Run("non-empty length persists truncated success", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, harnessOpts{})
		h.createSession("sess_len_partial", domain.KindTeach)
		h.provider.push(scriptedResponse{Text: "partial answer", Finish: "length"})
		if err := h.eng.StartTurn("sess_len_partial", "Question", nil); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		h.eng.Wait("sess_len_partial")
		rec := h.load("sess_len_partial")
		last := rec.Messages[len(rec.Messages)-1]
		if last.StopReason != "length" || contentText(last) != "partial answer" {
			t.Fatalf("truncated assistant = %+v", last)
		}
		settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
			return ev.SessionID == "sess_len_partial" && ev.Type == domain.EventTurnSettled
		})
		if settled.Status != "completed" || settled.Error != nil {
			t.Fatalf("settled = %+v", settled)
		}
		if context.CanRetry(rec.Messages) {
			t.Fatalf("truncated success must not be retryable")
		}
	})
}

func TestProviderTimeoutFailsWithProviderTimeoutCode(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{clientTimeout: 60 * time.Millisecond})
	h.createSession("sess_timeout", domain.KindTeach)
	h.provider.push(
		scriptedResponse{Delay: 250 * time.Millisecond, Text: "too late"},
		scriptedResponse{Text: "After timeout retry."},
	)
	if err := h.eng.StartTurn("sess_timeout", "Hello", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_timeout")
	rec := h.load("sess_timeout")
	last := rec.Messages[len(rec.Messages)-1]
	if last.Role != domain.RoleAssistant || last.StopReason != "error" {
		t.Fatalf("timeout assistant = %+v", last)
	}
	if !strings.Contains(strings.ToLower(last.ErrorMessage), "timed out") {
		t.Fatalf("timeout errorMessage = %q", last.ErrorMessage)
	}
	settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.SessionID == "sess_timeout" && ev.Type == domain.EventTurnSettled
	})
	if settled.Status != "failed" || settled.Error == nil || settled.Error.Code != domain.CodeProviderTimeout {
		t.Fatalf("timeout settled = %+v", settled)
	}
	if err := h.eng.RetryTurn("sess_timeout"); err != nil {
		t.Fatalf("RetryTurn after timeout: %v", err)
	}
	h.eng.Wait("sess_timeout")
	rec = h.load("sess_timeout")
	if contentText(rec.Messages[len(rec.Messages)-1]) != "After timeout retry." {
		t.Fatalf("timeout retry did not complete")
	}
	if h.platform.ForegroundStarts != h.platform.ForegroundStops {
		t.Fatalf("foreground unbalanced: %d/%d", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
}

func TestStopCancelsPartialOutputAndRetryWorks(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_stop", domain.KindTeach)
	hold := make(chan struct{})
	arrived := make(chan struct{}, 1)
	h.provider.push(
		scriptedResponse{
			Arrived: arrived,
			Hold:    hold,
			PreSSE:  textSSE("partial thought "),
			PostSSE: finishSSE("stop"),
		},
		scriptedResponse{Text: "Full retried answer."},
	)
	if err := h.eng.StartTurn("sess_stop", "Think hard", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.Type == domain.EventAssistantText && strings.Contains(ev.Text, "partial thought ")
	})
	view := h.eng.ActiveTurn("sess_stop")
	if view == nil || view.Status != "running" || !strings.Contains(view.StreamingText, "partial thought") || view.TurnID == "" {
		t.Fatalf("ActiveTurn = %+v", view)
	}
	if !h.eng.IsBusy() {
		t.Fatalf("IsBusy = false during active turn")
	}
	if err := h.eng.StartTurn("sess_stop", "while busy", nil); appError(t, err).Code != domain.CodeBusy {
		t.Fatalf("StartTurn while busy code = %q", appError(t, err).Code)
	}
	if len(h.provider.requests()) != 1 {
		t.Fatalf("busy rejection reached provider")
	}
	stopped, err := h.eng.StopActiveTurn()
	if err != nil || !stopped {
		t.Fatalf("StopActiveTurn = %v, %v; want true,nil", stopped, err)
	}
	close(hold)
	h.eng.Wait("sess_stop")
	if h.eng.ActiveTurn("sess_stop") != nil {
		t.Fatalf("ActiveTurn not cleared after stop")
	}
	rec := h.load("sess_stop")
	if len(rec.Messages) != 2 {
		t.Fatalf("messages after cancel = %d, want user + aborted assistant", len(rec.Messages))
	}
	aborted := rec.Messages[1]
	if aborted.Role != domain.RoleAssistant || aborted.StopReason != "aborted" || !strings.Contains(contentText(aborted), "partial thought") {
		t.Fatalf("aborted assistant = %+v content=%q", aborted, contentText(aborted))
	}
	settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.SessionID == "sess_stop" && ev.Type == domain.EventTurnSettled
	})
	if settled.Status != "cancelled" || settled.Error != nil {
		t.Fatalf("cancel settled = %+v", settled)
	}
	if h.platform.ForegroundStarts != 1 || h.platform.ForegroundStops != 1 {
		t.Fatalf("foreground = %d/%d, want 1/1", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	if !context.CanRetry(rec.Messages) {
		t.Fatalf("cancelled turn must be retryable")
	}
	if stopped, err := h.eng.StopActiveTurn(); err != nil || stopped {
		t.Fatalf("StopActiveTurn when idle = %v,%v; want false,nil", stopped, err)
	}

	if err := h.eng.RetryTurn("sess_stop"); err != nil {
		t.Fatalf("RetryTurn after cancel: %v", err)
	}
	h.eng.Wait("sess_stop")
	rec = h.load("sess_stop")
	if len(rec.Messages) != 3 {
		t.Fatalf("messages after retry = %d, want 3", len(rec.Messages))
	}
	if rec.Messages[1].StopReason != "aborted" {
		t.Fatalf("aborted attempt was not preserved")
	}
	if contentText(rec.Messages[2]) != "Full retried answer." || rec.Messages[2].StopReason != "stop" {
		t.Fatalf("retry assistant = %+v", rec.Messages[2])
	}
	reqs := h.provider.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	for _, m := range reqs[1].messages() {
		if m["role"] == "assistant" {
			t.Fatalf("retry context included aborted assistant: %+v", m)
		}
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func TestCrashJournalRecoveryMarksInterruptedNoAutoResume(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	h := newHarness(t, harnessOpts{root: root})
	now := h.clock.Now()
	h.createSession("sess_crash", domain.KindTeach)
	rec := h.load("sess_crash")
	rec.Messages = []domain.LhMessage{{ID: "msg_user", Role: domain.RoleUser, Content: rawTestString(t, "My question"), Timestamp: now.UnixMilli()}}
	partial := domain.LhMessage{
		ID:         "msg_partial",
		Role:       domain.RoleAssistant,
		Content:    rawBlockText(t, "half answer"),
		Timestamp:  now.UnixMilli() + 5,
		API:        "openai-completions",
		Provider:   "openai-compatible",
		Model:      "test-model",
		StopReason: "pending",
	}
	rec.ActiveTurn = &domain.ActiveTurnJournal{
		TurnID:           "turn_crash",
		StartedAt:        domain.FormatTimestamp(now),
		PartialAssistant: &partial,
	}
	rec.UpdatedAt = domain.FormatTimestamp(now)
	h.save(rec)

	// A second Session with a pending question and no active journal must be
	// untouched by recovery and remain answerable.
	h.createSession("sess_pending", domain.KindTeach)
	rec2 := h.load("sess_pending")
	probeJSON, _ := json.Marshal(map[string]any{
		"question":      "Still answerable?",
		"options":       []any{map[string]any{"label": "Yes", "value": "yes"}, map[string]any{"label": "No", "value": "no"}},
		"explanation":   "E",
		"correctAnswer": "yes",
	})
	rec2.Messages = []domain.LhMessage{
		{ID: "msg_u2", Role: domain.RoleUser, Content: rawTestString(t, "probe me"), Timestamp: now.UnixMilli()},
		{
			ID: "msg_q", Role: domain.RoleAssistant, Timestamp: now.UnixMilli() + 1, StopReason: "toolUse",
			Content: rawJSONTest(t, []any{map[string]any{"type": "toolCall", "id": "call_pending", "name": "probe", "arguments": json.RawMessage(probeJSON)}}),
		},
	}
	rec2.UpdatedAt = domain.FormatTimestamp(now)
	h.save(rec2)

	// Fresh Engine over the same store (simulating relaunch) with no responses queued;
	// recovery must never call the provider or start FGS.
	if err := h.eng.RecoverInterrupted(); err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if len(h.provider.requests()) != 0 {
		t.Fatalf("recovery called provider %d times", len(h.provider.requests()))
	}
	if h.platform.ForegroundStarts != 0 || h.platform.ForegroundStops != 0 {
		t.Fatalf("recovery touched foreground service: %d/%d", h.platform.ForegroundStarts, h.platform.ForegroundStops)
	}
	rec = h.load("sess_crash")
	if rec.ActiveTurn != nil {
		t.Fatalf("activeTurn journal not cleared: %+v", rec.ActiveTurn)
	}
	if len(rec.Messages) != 2 {
		t.Fatalf("recovered messages = %d, want user + interrupted assistant", len(rec.Messages))
	}
	recovered := rec.Messages[1]
	if recovered.Role != domain.RoleAssistant || recovered.StopReason != "interrupted" || recovered.ErrorMessage != "The app was closed before the Turn finished." {
		t.Fatalf("recovered assistant = %+v", recovered)
	}
	if contentText(recovered) != "half answer" {
		t.Fatalf("partial text lost: %q", contentText(recovered))
	}
	if !context.CanRetry(rec.Messages) {
		t.Fatalf("recovered interrupted turn must be retryable")
	}
	if h.eng.ActiveTurn("sess_crash") != nil || h.eng.IsBusy() {
		t.Fatalf("recovery must not leave a running turn")
	}
	// Pending question survives recovery and remains answerable.
	rec2 = h.load("sess_pending")
	if _, ok := agent.MatchPendingQuestion(rec2.Messages, "call_pending"); !ok {
		t.Fatalf("pending question no longer answerable after recovery")
	}

	// Answering the pending question runs its continuation.
	h.provider.push(scriptedResponse{Text: "Pending answered."})
	if err := h.eng.SubmitQuestionAnswer(domain.QuestionAnswerRequest{SessionID: "sess_pending", ToolCallID: "call_pending", SelectedValues: []string{"yes"}}); err != nil {
		t.Fatalf("SubmitQuestionAnswer after recovery: %v", err)
	}
	h.eng.Wait("sess_pending")
	rec2 = h.load("sess_pending")
	if res := toolResultFor(rec2, "call_pending"); res == nil || detailsMap(t, *res)["correct"] != true {
		t.Fatalf("pending answer after recovery = %+v", res)
	}

	// Retrying the interrupted Session omits the failed assistant from provider context.
	h.provider.push(scriptedResponse{Text: "Recovered after crash."})
	if err := h.eng.RetryTurn("sess_crash"); err != nil {
		t.Fatalf("RetryTurn after recovery: %v", err)
	}
	h.eng.Wait("sess_crash")
	rec = h.load("sess_crash")
	if len(rec.Messages) != 3 || contentText(rec.Messages[2]) != "Recovered after crash." {
		t.Fatalf("retry after recovery record = %+v", rec.Messages)
	}
	reqs := h.provider.requests()
	lastReq := reqs[len(reqs)-1]
	for _, m := range lastReq.messages() {
		if m["role"] == "assistant" {
			t.Fatalf("retry context included interrupted assistant: %+v", m)
		}
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func TestRetryRefusedBehindCompactionBoundary(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_retry_compact", domain.KindTeach)
	now := h.clock.Now()
	rec := h.load("sess_retry_compact")
	rec.Messages = []domain.LhMessage{
		{ID: "u1", Role: domain.RoleUser, Content: rawTestString(t, "old message"), Timestamp: now.UnixMilli()},
		{ID: "a1", Role: domain.RoleAssistant, Content: rawBlockText(t, "partial"), StopReason: "error", ErrorMessage: "boom", Timestamp: now.UnixMilli() + 1},
		{
			ID:         "m1",
			Role:       domain.RoleCustom,
			CustomType: domain.MarkerCompaction,
			Content:    rawTestString(t, "compacted"),
			Details:    rawJSONTest(t, map[string]any{"firstKeptMessageId": "u1", "tokensBefore": 100, "at": domain.FormatTimestamp(now)}),
			Timestamp:  now.UnixMilli() + 2,
		},
	}
	h.save(rec)
	err := h.eng.RetryTurn("sess_retry_compact")
	appErr := appError(t, err)
	if appErr.Code != domain.CodeInvalidState {
		t.Fatalf("code = %q, want invalid_state", appErr.Code)
	}
	if !strings.Contains(appErr.Message, "cannot be retried after compaction") {
		t.Fatalf("message = %q, want clear compaction refusal", appErr.Message)
	}
	if len(h.provider.requests()) != 0 || h.platform.ForegroundStarts != 0 {
		t.Fatalf("refused retry had side effects")
	}
}

func TestMalformedToolArgumentsBecomeErrorResultAndTurnContinues(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_badargs", domain.KindTeach)
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{{ID: "call_bad", Name: "read", Arguments: `{"path":`}}},
		scriptedResponse{Text: "Recovered after malformed arguments."},
	)
	if err := h.eng.StartTurn("sess_badargs", "Inspect this.", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_badargs")
	rec := h.load("sess_badargs")
	calls := agent.ToolCallsOfMessage(rec.Messages[1])
	if len(calls) != 1 || !calls[0].ArgumentsError {
		t.Fatalf("persisted malformed tool call = %+v", calls)
	}
	result := toolResultFor(rec, "call_bad")
	if result == nil || !result.IsError || !strings.Contains(contentText(*result), "arguments could not be parsed") {
		t.Fatalf("malformed tool result = %+v", result)
	}
	assistants := assistantMessages(rec)
	if len(assistants) != 2 || contentText(assistants[1]) != "Recovered after malformed arguments." {
		t.Fatalf("assistants = %+v", assistants)
	}
	settled := h.events.waitFor(t, func(ev domain.SessionEvent) bool {
		return ev.SessionID == "sess_badargs" && ev.Type == domain.EventTurnSettled
	})
	if settled.Status != "completed" {
		t.Fatalf("settled = %+v, want completed", settled)
	}
	reqs := h.provider.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	foundErrorResult := false
	for _, m := range reqs[1].messages() {
		if m["role"] == "tool" {
			if text, ok := m["content"].(string); ok && strings.Contains(text, "arguments could not be parsed") {
				foundErrorResult = true
			}
		}
	}
	if !foundErrorResult {
		t.Fatalf("second provider request missed the error tool result: %+v", reqs[1].messages())
	}
}

func TestFailedQuestionDoesNotBlockNewTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_failedq", domain.KindTeach)
	rec := h.load("sess_failedq")
	rec.Messages = append(rec.Messages, domain.LhMessage{
		ID:           "m_failed_q",
		Role:         domain.RoleAssistant,
		StopReason:   "error",
		ErrorMessage: "provider failed mid-question",
		Content: rawJSONTest(t, []any{map[string]any{
			"type": "toolCall", "id": "call_failed_q", "name": "quiz",
			"arguments": map[string]any{
				"type": "check", "question": "Q?", "correctAnswer": "A",
				"options": []any{map[string]any{"label": "A", "value": "A"}, map[string]any{"label": "B", "value": "B"}},
			},
		}}),
		Timestamp: 1,
	})
	h.save(rec)
	h.provider.push(scriptedResponse{Text: "New turn works."})
	if err := h.eng.StartTurn("sess_failedq", "Let's continue.", nil); err != nil {
		t.Fatalf("StartTurn blocked by failed question: %v", err)
	}
	h.eng.Wait("sess_failedq")
	rec = h.load("sess_failedq")
	assistants := assistantMessages(rec)
	if len(assistants) < 2 || contentText(assistants[len(assistants)-1]) != "New turn works." {
		t.Fatalf("assistants after failed-question continuation = %+v", assistants)
	}
}

func rawBlockText(t *testing.T, text string) json.RawMessage {
	t.Helper()
	return rawJSONTest(t, []any{map[string]any{"type": "text", "text": text}})
}

func rawJSONTest(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
