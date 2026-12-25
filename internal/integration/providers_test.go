package integration_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
)

func TestIntegrationAnthropicStreamingToolCallsTextAccumulationAndUsage(t *testing.T) {
	h := newHarness(t)
	const secret = "sk-ant-integration-secret-123456"
	configureAnthropic(t, h, secret, "claude-integration")

	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.Session.ID

	probeArgs := map[string]any{
		"question": "What is the derivative of x^3?",
		"options": []any{
			map[string]any{"label": "3x^2", "value": "3x2"},
			map[string]any{"label": "x^2", "value": "x2"},
		},
		"explanation":   "Power rule multiplies by the exponent.",
		"correctAnswer": "3x2",
	}
	h.provider.push(
		scriptedResponse{
			Chunks:           []string{"Hello ", "from Claude"},
			PromptTokens:     12,
			CompletionTokens: 4,
			CacheReadTokens:  2,
			CacheWriteTokens: 1,
			ReasoningTokens:  3,
		},
		scriptedResponse{
			Text: "Let's check ",
			Calls: []scriptedCall{{
				ID:        "toolu_probe_1",
				Name:      "probe",
				Arguments: string(rawJSON(t, probeArgs)),
			}},
			PromptTokens:     20,
			CompletionTokens: 8,
		},
		scriptedResponse{Text: "Correct!", PromptTokens: 30, CompletionTokens: 6},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Hello Claude"}); err != nil {
		t.Fatalf("StartTurn text: %v", err)
	}
	waitIdle(t, h, sessionID)
	record := h.loadRecord(t, sessionID)
	assistants := assistantMessages(record)
	if len(assistants) != 1 {
		t.Fatalf("assistants after anthropic text = %d, want 1", len(assistants))
	}
	firstAssistant := assistants[0]
	if contentText(t, firstAssistant) != "Hello from Claude" || firstAssistant.StopReason != "stop" ||
		firstAssistant.Provider != "anthropic" || firstAssistant.API != "anthropic-messages" || firstAssistant.Model != "claude-integration" {
		t.Fatalf("anthropic assistant = %+v content=%q", firstAssistant, contentText(t, firstAssistant))
	}
	var usage map[string]any
	if err := json.Unmarshal(firstAssistant.Usage, &usage); err != nil {
		t.Fatalf("assistant usage invalid: %v (%s)", err, string(firstAssistant.Usage))
	}
	if usage["input"] != float64(12) || usage["output"] != float64(4) ||
		usage["cacheRead"] != float64(2) || usage["cacheWrite"] != float64(1) ||
		usage["reasoning"] != float64(3) || usage["totalTokens"] != float64(19) {
		t.Fatalf("anthropic usage = %+v", usage)
	}
	// Accumulated assistant_text events replace the streaming slot with the
	// cumulative text, not delta fragments.
	var streamed []string
	for _, event := range h.emitter.snapshot() {
		if event.SessionID == sessionID && event.Type == domain.EventAssistantText {
			streamed = append(streamed, event.Text)
		}
	}
	if strings.Join(streamed, "|") != "Hello |Hello from Claude" {
		t.Fatalf("anthropic assistant_text events = %q, want cumulative [Hello , Hello from Claude]", streamed)
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground after anthropic text = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	// Anthropic request headers, path, prompt and model.
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 1 {
		t.Fatalf("provider requests after first = %d, want 1", len(reqs))
	}
	req0 := reqs[0]
	if req0.Method != http.MethodPost || req0.Path != "/v1/messages" {
		t.Fatalf("anthropic request = %s %s", req0.Method, req0.Path)
	}
	if req0.header("x-api-key") != secret || req0.header("anthropic-version") != "2023-06-01" || req0.header("Authorization") != "" {
		t.Fatalf("anthropic headers x-api-key=%q version=%q auth=%q",
			req0.header("x-api-key"), req0.header("anthropic-version"), req0.header("Authorization"))
	}
	if model, _ := req0.Parsed["model"].(string); model != "claude-integration" {
		t.Fatalf("anthropic request model = %q", model)
	}
	if req0.system() != prompts.Compose(prompts.AgentProber) {
		t.Fatalf("anthropic request system prompt mismatch")
	}
	if stream, _ := req0.Parsed["stream"].(bool); !stream {
		t.Fatalf("anthropic request not streaming: %+v", req0.Parsed)
	}

	// Second turn streams text plus a tool call whose arguments are split
	// across input_json_delta events.
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Check me"}); err != nil {
		t.Fatalf("StartTurn tool call: %v", err)
	}
	second := waitIdle(t, h, sessionID)
	if second.Session.PendingQuestion != true || len(second.PendingQuestions) != 1 {
		t.Fatalf("after anthropic tool call pending=%+v", second.PendingQuestions)
	}
	card := second.PendingQuestions[0]
	if card.ToolCallID != "toolu_probe_1" || card.Tool != "probe" || card.Kind != agent.KindQuiz ||
		card.Question != "What is the derivative of x^3?" ||
		!slices.Equal(optionValues(card), []string{"3x2", "x2"}) {
		t.Fatalf("anthropic streamed tool call card = %+v", card)
	}
	record = h.loadRecord(t, sessionID)
	assistants = assistantMessages(record)
	if len(assistants) != 2 {
		t.Fatalf("assistants after tool call = %d, want 2", len(assistants))
	}
	toolAssistant := assistants[1]
	if contentText(t, toolAssistant) != "Let's check " || toolAssistant.StopReason != "toolUse" {
		t.Fatalf("anthropic tool assistant = %+v content=%q", toolAssistant, contentText(t, toolAssistant))
	}
	calls := agent.ToolCallsOfMessage(toolAssistant)
	if len(calls) != 1 || calls[0].ID != "toolu_probe_1" || calls[0].Name != "probe" {
		t.Fatalf("streamed anthropic tool calls = %+v", calls)
	}
	callArgs := calls[0].Arguments
	if callArgs["question"] != "What is the derivative of x^3?" || callArgs["correctAnswer"] != "3x2" {
		t.Fatalf("streamed tool call args = %+v", callArgs)
	}
	reqs = h.provider.requestsSnapshot()
	if len(reqs) != 2 {
		t.Fatalf("provider requests after tool call = %d, want 2", len(reqs))
	}
	if !strings.Contains(string(reqs[1].Raw), "Hello from Claude") || !strings.Contains(string(reqs[1].Raw), "Check me") {
		t.Fatalf("second anthropic request missing conversation history: %s", string(reqs[1].Raw))
	}

	// Answer the streamed tool call: the third Anthropic request carries a
	// valid tool_use block and a paired tool_result block.
	if _, err := h.service.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:      sessionID,
		ToolCallID:     "toolu_probe_1",
		SelectedValues: []string{"3x2"},
		Thinking:       "Power rule.",
	}); err != nil {
		t.Fatalf("SubmitQuestionAnswer anthropic: %v", err)
	}
	answeredSnapshot := waitIdle(t, h, sessionID)
	record = h.loadRecord(t, sessionID)
	answerResult := toolResultFor(record, "toolu_probe_1")
	if answerResult == nil || answerResult.IsError {
		t.Fatalf("anthropic answer result = %+v", answerResult)
	}
	answerDetails := detailsMap(t, *answerResult)
	if answerDetails["correct"] != true || answerDetails["thinking"] != "Power rule." {
		t.Fatalf("anthropic answer details = %+v", answerDetails)
	}
	reqs = h.provider.requestsSnapshot()
	if len(reqs) != 3 {
		t.Fatalf("provider requests after answer = %d, want 3", len(reqs))
	}
	third := reqs[2]
	sawToolUse := false
	sawToolResult := false
	for _, message := range third.messages() {
		blocks, _ := message["content"].([]any)
		for _, item := range blocks {
			block, _ := item.(map[string]any)
			switch block["type"] {
			case "tool_use":
				if block["id"] == "toolu_probe_1" && block["name"] == "probe" {
					sawToolUse = true
				}
			case "tool_result":
				if block["tool_use_id"] == "toolu_probe_1" {
					content, _ := block["content"].(string)
					if !strings.Contains(content, "3x2") && !strings.Contains(content, "correct") {
						t.Fatalf("tool_result content = %q, want compact answer", content)
					}
					sawToolResult = true
				}
			}
		}
	}
	if !sawToolUse || !sawToolResult {
		t.Fatalf("third anthropic request tool pairing use=%v result=%v raw=%s", sawToolUse, sawToolResult, string(third.Raw))
	}
	if h.fake.ForegroundStarts != 3 || h.fake.ForegroundStops != 3 {
		t.Fatalf("foreground after anthropic answer = %d/%d, want 3/3", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	if len(answeredSnapshot.PendingQuestions) != 0 {
		t.Fatalf("anthropic answer still pending: %+v", answeredSnapshot.PendingQuestions)
	}

	// The API key stays out of persisted files, snapshots and events.
	for _, content := range []string{
		h.readFile(t, h.sessionPath(sessionID)),
		h.readFile(t, filepath.Join(h.root, "settings.json")),
		mustJSON(t, answeredSnapshot),
		mustJSON(t, h.emitter.snapshot()),
	} {
		if strings.Contains(content, secret) {
			t.Fatalf("anthropic flow leaked API key: %s", content)
		}
	}
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if answeredSnapshot.Revision != last[sessionID] || answeredSnapshot.Revision == 0 {
		t.Fatalf("anthropic final revision = %d, want %d", answeredSnapshot.Revision, last[sessionID])
	}
}

func TestIntegrationOpenAIStopCancellationPartialRetryAndForeground(t *testing.T) {
	h := newHarness(t)
	configureOpenAI(t, h, "sk-cancel-integration-123456", "gpt-cancel")
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.Session.ID

	hold := make(chan struct{})
	defer close(hold)
	h.provider.push(
		scriptedResponse{
			Hold:       hold,
			PreChunks:  []string{"partial thought "},
			PostChunks: []string{"should never be persisted"},
			Finish:     "stop",
		},
		scriptedResponse{Text: "Full retried answer."},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Think hard"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	partialEvent := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventAssistantText && strings.Contains(event.Text, "partial thought")
	})
	if partialEvent.TurnID == "" || partialEvent.Text != "partial thought " {
		t.Fatalf("partial assistant_text event = %+v", partialEvent)
	}
	// The snapshot restores the streaming partial output from the active turn.
	activeSnapshot, err := h.service.GetSessionSnapshot(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if activeSnapshot.ActiveTurn == nil || activeSnapshot.ActiveTurn.Status != "running" ||
		!strings.Contains(activeSnapshot.ActiveTurn.StreamingText, "partial thought") ||
		!activeSnapshot.Session.Busy {
		t.Fatalf("active snapshot = %+v active=%+v", activeSnapshot.Session, activeSnapshot.ActiveTurn)
	}
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "while busy"}); err == nil {
		t.Fatal("StartTurn while busy succeeded")
	} else {
		assertAppError(t, err, domain.CodeBusy)
	}
	if h.provider.requestCount() != 1 {
		t.Fatalf("busy rejection reached provider: %d", h.provider.requestCount())
	}

	stopped, err := h.service.StopActiveTurn()
	if err != nil || !stopped {
		t.Fatalf("StopActiveTurn = %v, %v; want true, nil", stopped, err)
	}
	settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventTurnSettled
	})
	if settled.Status != "cancelled" || settled.Error != nil || settled.TurnID == "" {
		t.Fatalf("cancel settled = %+v", settled)
	}
	cancelled := waitIdle(t, h, sessionID)
	if cancelled.ActiveTurn != nil || cancelled.Session.Busy || !cancelled.CanRetry {
		t.Fatalf("cancelled snapshot = %+v active=%+v canRetry=%v", cancelled.Session, cancelled.ActiveTurn, cancelled.CanRetry)
	}
	record := h.loadRecord(t, sessionID)
	if len(record.Messages) != 2 {
		t.Fatalf("messages after cancel = %d, want user + aborted assistant", len(record.Messages))
	}
	aborted := record.Messages[1]
	if aborted.Role != domain.RoleAssistant || aborted.StopReason != "aborted" ||
		!strings.Contains(contentText(t, aborted), "partial thought ") ||
		strings.Contains(contentText(t, aborted), "should never be persisted") {
		t.Fatalf("aborted assistant = %+v content=%q", aborted, contentText(t, aborted))
	}
	assistantEntries := findTranscriptKind(cancelled, "assistant_text")
	if len(assistantEntries) != 1 || assistantEntries[0].Status != "cancelled" || assistantEntries[0].Text != "partial thought " {
		t.Fatalf("cancelled transcript = %+v", assistantEntries)
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground after cancel = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	if stopped, err := h.service.StopActiveTurn(); err != nil || stopped {
		t.Fatalf("idle StopActiveTurn = %v, %v; want false, nil", stopped, err)
	}

	// Retry omits the aborted attempt from the temporary provider context but
	// the record retains it.
	if _, err := h.service.RetryTurn(sessionID); err != nil {
		t.Fatalf("RetryTurn after cancel: %v", err)
	}
	retried := waitIdle(t, h, sessionID)
	record = h.loadRecord(t, sessionID)
	if len(record.Messages) != 3 {
		t.Fatalf("messages after retry = %d, want 3", len(record.Messages))
	}
	if record.Messages[1].StopReason != "aborted" {
		t.Fatalf("aborted attempt not retained: %+v", record.Messages[1])
	}
	if contentText(t, record.Messages[2]) != "Full retried answer." || record.Messages[2].StopReason != "stop" {
		t.Fatalf("retry assistant = %+v", record.Messages[2])
	}
	if retried.CanRetry {
		t.Fatalf("retried snapshot still retryable")
	}
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(reqs))
	}
	for _, message := range reqs[1].messages() {
		if message["role"] == "assistant" {
			t.Fatalf("retry context included aborted assistant: %+v", message)
		}
	}
	if strings.Contains(string(reqs[1].Raw), "partial thought") || strings.Contains(string(reqs[1].Raw), "should never be persisted") {
		t.Fatalf("retry request carried aborted partial output: %s", string(reqs[1].Raw))
	}
	if h.fake.ForegroundStarts != 2 || h.fake.ForegroundStops != 2 {
		t.Fatalf("foreground after retry = %d/%d, want 2/2", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if retried.Revision != last[sessionID] {
		t.Fatalf("retried revision = %d, want %d", retried.Revision, last[sessionID])
	}
}

func TestIntegrationOpenAIFailuresTimeoutOutputLimitAndRetry(t *testing.T) {
	const secret = "sk-failure-integration-1234567890"
	cases := []struct {
		name         string
		failure      scriptedResponse
		wantCode     string
		wantMessage  string
		wantPartial  string
		retryText    string
		retryContent string
		checkUsage   bool
	}{
		{
			name:         "provider status failure",
			failure:      scriptedResponse{Status: http.StatusInternalServerError, Body: `{"error":{"message":"upstream boom ` + secret + `"}}`},
			wantCode:     domain.CodeProviderError,
			wantMessage:  "upstream boom",
			retryText:    "Recovered after provider error.",
			retryContent: "Recovered after provider error.",
		},
		{
			name:         "partial stream then provider error",
			failure:      scriptedResponse{Chunks: []string{"partial before error "}, Malformed: true},
			wantCode:     domain.CodeProviderError,
			wantPartial:  "partial before error ",
			retryText:    "Recovered after partial error.",
			retryContent: "Recovered after partial error.",
		},
		{
			name:         "provider timeout",
			failure:      scriptedResponse{Status: http.StatusGatewayTimeout, Body: "provider request timed out"},
			wantCode:     domain.CodeProviderTimeout,
			wantMessage:  "timed out",
			retryText:    "Recovered after timeout.",
			retryContent: "Recovered after timeout.",
		},
		{
			name:         "empty output limit",
			failure:      scriptedResponse{Finish: "length"},
			wantCode:     domain.CodeProviderError,
			wantMessage:  "output limit",
			retryText:    "Recovered after limit.",
			retryContent: "Recovered after limit.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			configureOpenAI(t, h, secret, "gpt-failure")
			created, err := h.service.CreateSession(domain.KindTeach)
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			sessionID := created.Session.ID
			h.provider.push(tc.failure, scriptedResponse{Text: tc.retryText})

			if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Original message"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			failedEvent := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
				return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "failed"
			})
			if failedEvent.Error == nil || failedEvent.Error.Code != tc.wantCode || failedEvent.Error.Message == "" {
				t.Fatalf("failed event = %+v error=%+v", failedEvent, failedEvent.Error)
			}
			if strings.Contains(mustJSON(t, failedEvent), secret) {
				t.Fatalf("failed event leaked API key: %s", mustJSON(t, failedEvent))
			}
			if tc.wantMessage != "" && !strings.Contains(strings.ToLower(failedEvent.Error.Message), strings.ToLower(tc.wantMessage)) {
				t.Fatalf("failed message = %q, want %q", failedEvent.Error.Message, tc.wantMessage)
			}
			failedSnapshot := waitIdle(t, h, sessionID)
			if !failedSnapshot.CanRetry {
				t.Fatalf("failed snapshot not retryable: %+v", failedSnapshot)
			}
			record := h.loadRecord(t, sessionID)
			if len(record.Messages) != 2 {
				t.Fatalf("messages after failure = %d, want user + failed assistant", len(record.Messages))
			}
			failed := record.Messages[1]
			if failed.Role != domain.RoleAssistant || failed.StopReason != "error" || failed.ErrorMessage == "" {
				t.Fatalf("failed assistant = %+v", failed)
			}
			if strings.Contains(failed.ErrorMessage, secret) {
				t.Fatalf("failed assistant errorMessage leaked API key: %q", failed.ErrorMessage)
			}
			if tc.wantPartial != "" && contentText(t, failed) != tc.wantPartial {
				t.Fatalf("failed partial content = %q, want %q", contentText(t, failed), tc.wantPartial)
			}
			if tc.wantPartial != "" {
				entries := findTranscriptKind(failedSnapshot, "assistant_text")
				if len(entries) != 1 || entries[0].Status != "failed" || entries[0].Text != tc.wantPartial || entries[0].Error == nil {
					t.Fatalf("failed transcript entries = %+v", entries)
				}
			}
			if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
				t.Fatalf("foreground after failure = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
			}

			if _, err := h.service.RetryTurn(sessionID); err != nil {
				t.Fatalf("RetryTurn: %v", err)
			}
			h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
				return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "completed"
			})
			recovered := waitIdle(t, h, sessionID)
			if recovered.CanRetry || recovered.Session.Busy {
				t.Fatalf("recovered snapshot = %+v canRetry=%v", recovered.Session, recovered.CanRetry)
			}
			record = h.loadRecord(t, sessionID)
			if len(record.Messages) != 3 {
				t.Fatalf("messages after retry = %d, want 3", len(record.Messages))
			}
			if record.Messages[1].StopReason != "error" || record.Messages[1].ErrorMessage == "" {
				t.Fatalf("failed attempt not retained: %+v", record.Messages[1])
			}
			if contentText(t, record.Messages[2]) != tc.retryContent || record.Messages[2].StopReason != "stop" {
				t.Fatalf("recovered assistant = %+v", record.Messages[2])
			}
			reqs := h.provider.requestsSnapshot()
			if len(reqs) != 2 {
				t.Fatalf("provider requests = %d, want 2", len(reqs))
			}
			for _, message := range reqs[1].messages() {
				if message["role"] == "assistant" {
					t.Fatalf("retry context included failed assistant: %+v", message)
				}
			}
			if tc.wantPartial != "" && strings.Contains(string(reqs[1].Raw), tc.wantPartial) {
				t.Fatalf("retry request carried failed partial output: %s", string(reqs[1].Raw))
			}
			if h.fake.ForegroundStarts != 2 || h.fake.ForegroundStops != 2 {
				t.Fatalf("foreground after retry = %d/%d, want 2/2", h.fake.ForegroundStarts, h.fake.ForegroundStops)
			}
			for _, content := range []string{
				h.readFile(t, h.sessionPath(sessionID)),
				h.readFile(t, filepath.Join(h.root, "settings.json")),
				mustJSON(t, recovered),
				mustJSON(t, h.emitter.snapshot()),
			} {
				if strings.Contains(content, secret) {
					t.Fatalf("failure flow leaked API key: %s", content)
				}
			}
			last := assertContiguousRevisions(t, h.emitter.snapshot())
			if recovered.Revision != last[sessionID] {
				t.Fatalf("recovered revision = %d, want %d", recovered.Revision, last[sessionID])
			}
		})
	}

	t.Run("non-empty length response succeeds", func(t *testing.T) {
		h := newHarness(t)
		configureOpenAI(t, h, secret, "gpt-length")
		created, err := h.service.CreateSession(domain.KindTeach)
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		h.provider.push(scriptedResponse{Text: "partial but useful answer", Finish: "length"})
		if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: created.Session.ID, Text: "Write long"}); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
			return event.SessionID == created.Session.ID && event.Type == domain.EventTurnSettled
		})
		if settled.Status != "completed" || settled.Error != nil {
			t.Fatalf("length settled = %+v", settled)
		}
		final := waitIdle(t, h, created.Session.ID)
		if final.CanRetry {
			t.Fatalf("non-empty length response marked retryable")
		}
		record := h.loadRecord(t, created.Session.ID)
		last := record.Messages[len(record.Messages)-1]
		if last.StopReason != "length" || contentText(t, last) != "partial but useful answer" {
			t.Fatalf("length assistant = %+v content=%q", last, contentText(t, last))
		}
		if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
			t.Fatalf("foreground = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
		}
	})
}
