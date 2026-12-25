package integration_test

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/compaction"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func seedCompactionHistory(t *testing.T, h *harness, sessionID string) []domain.LhMessage {
	t.Helper()
	record := h.loadRecord(t, sessionID)
	now := h.clock.Now().UnixMilli()
	body := strings.Repeat("word ", 800)
	messages := make([]domain.LhMessage, 0, 32)
	for i := range 32 {
		role := domain.RoleUser
		content := rawJSON(t, fmt.Sprintf("seed-%02d %s", i, body))
		if i%2 == 1 {
			role = domain.RoleAssistant
			content = rawJSON(t, []any{map[string]any{"type": "text", "text": fmt.Sprintf("seed-%02d %s", i, body)}})
		}
		message := domain.LhMessage{
			ID:        fmt.Sprintf("msg_seed_%02d", i),
			Role:      role,
			Content:   content,
			Timestamp: now + int64(i),
		}
		if i == 31 {
			message.Usage = rawJSON(t, map[string]any{
				"input": 150000, "output": 50000, "cacheRead": 0, "cacheWrite": 0,
				"totalTokens": 200000,
				"cost":        map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0},
			})
		}
		messages = append(messages, message)
	}
	record.Messages = messages
	h.saveRecord(t, record)
	return messages
}

func TestIntegrationCompactionPreTurnSummaryAndCompressedContext(t *testing.T) {
	h := newHarness(t)
	configureOpenAI(t, h, "sk-compaction-integration-123456", "gpt-compact")
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.Session.ID
	original := seedCompactionHistory(t, h, sessionID)

	summary := "## The learner's understanding\nKnows the power rule.\n## The current moment\nContinue with derivatives."
	h.provider.push(
		scriptedResponse{Text: summary},
		scriptedResponse{Text: "After compaction."},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "new question"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	final := waitIdle(t, h, sessionID)
	if settled.TurnID == "" || h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("compaction turn settled=%+v foreground=%d/%d", settled, h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2 (summarizer + turn)", len(reqs))
	}
	summarizer := reqs[0]
	if summarizer.system() != compaction.SummarizerSystemPrompt {
		t.Fatalf("summarizer system prompt mismatch: %q", summarizer.system())
	}
	if len(summarizer.toolNames()) != 0 {
		t.Fatalf("summarizer exposed tools: %v", summarizer.toolNames())
	}
	if model, _ := summarizer.Parsed["model"].(string); model != "gpt-compact" {
		t.Fatalf("summarizer model = %q", model)
	}
	summarizerMsgs := summarizer.messages()
	var prompt string
	userMessages := 0
	for _, message := range summarizerMsgs {
		if message["role"] != "user" {
			continue
		}
		userMessages++
		prompt, _ = message["content"].(string)
	}
	if userMessages != 1 || prompt == "" {
		t.Fatalf("summarizer messages = %+v, want one user prompt", summarizerMsgs)
	}
	for _, want := range []string{
		"You are compacting the earlier part of a tutoring session",
		"## The learner's understanding",
		"## The teaching arc",
		"## The plan dependency tree",
		"## The current moment",
		"No plan tree exists in this session (nothing was persisted).",
		"TRANSCRIPT TO SUMMARIZE:",
		"[LEARNER] seed-00 ",
		"[TUTOR] seed-01 ",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("summarizer prompt missing %q", want)
		}
	}
	if strings.Contains(prompt, "seed-31") || strings.Contains(prompt, "new question") {
		t.Fatalf("summarizer prompt included kept tail or new input")
	}

	record := h.loadRecord(t, sessionID)
	if len(record.Messages) != len(original)+3 {
		t.Fatalf("record messages = %d, want %d (original + marker + user + assistant)", len(record.Messages), len(original)+3)
	}
	for i, originalMessage := range original {
		if record.Messages[i].ID != originalMessage.ID {
			t.Fatalf("full record not intact at %d: %q vs %q", i, record.Messages[i].ID, originalMessage.ID)
		}
	}
	marker := record.Messages[len(original)]
	if marker.Role != domain.RoleCustom || marker.CustomType != domain.MarkerCompaction {
		t.Fatalf("compaction marker = %+v", marker)
	}
	markerContent := contentText(t, marker)
	if !strings.HasPrefix(markerContent, compaction.CompactedHistoryHeader) || !strings.Contains(markerContent, summary) {
		t.Fatalf("compaction marker content = %q", markerContent)
	}
	markerDetails := detailsMap(t, marker)
	firstKeptID, _ := markerDetails["firstKeptMessageId"].(string)
	keptIndex := -1
	for i, message := range record.Messages {
		if message.ID == firstKeptID {
			keptIndex = i
			break
		}
	}
	if keptIndex <= 0 || keptIndex >= len(original) {
		t.Fatalf("firstKeptMessageId %q resolves to index %d, want an interior original message", firstKeptID, keptIndex)
	}
	lastSummarized := keptIndex - 1
	lastSummarizedLabel := "[LEARNER]"
	if lastSummarized%2 == 1 {
		lastSummarizedLabel = "[TUTOR]"
	}
	lastSummarizedPrefix := fmt.Sprintf("%s seed-%02d ", lastSummarizedLabel, lastSummarized)
	if !strings.Contains(prompt, lastSummarizedPrefix) {
		t.Fatalf("summarizer prompt missing last summarized message %q", lastSummarizedPrefix)
	}
	if strings.Contains(prompt, fmt.Sprintf("seed-%02d", keptIndex)) {
		t.Fatalf("summarizer prompt included first kept message seed-%02d", keptIndex)
	}
	if markerDetails["tokensBefore"].(float64) <= 150000 || markerDetails["model"] != "gpt-compact" {
		t.Fatalf("compaction marker details = %+v", markerDetails)
	}
	newInput := record.Messages[len(original)+1]
	if newInput.Role != domain.RoleUser || contentText(t, newInput) != "new question" {
		t.Fatalf("new input after marker = %+v", newInput)
	}
	if last := record.Messages[len(record.Messages)-1]; contentText(t, last) != "After compaction." {
		t.Fatalf("turn assistant after compaction = %+v", last)
	}

	// The turn request is the compressed projection: summary head plus kept
	// tail plus the new learner input.
	turnReq := reqs[1]
	turnText := turnReq.messageText()
	if !strings.Contains(turnText, compaction.CompactedHistoryHeader) || !strings.Contains(turnText, "Knows the power rule.") {
		t.Fatalf("compressed turn request missing summary head: %s", turnText)
	}
	if !strings.Contains(turnText, "seed-31") || !strings.Contains(turnText, "new question") {
		t.Fatalf("compressed turn request missing kept tail or new input")
	}
	if strings.Contains(turnText, "seed-00") || strings.Contains(turnText, fmt.Sprintf("seed-%02d", lastSummarized)) {
		t.Fatalf("compressed turn request still carries summarized messages")
	}
	turnMessages := turnReq.messages()
	if len(turnMessages) >= len(original)+2 {
		t.Fatalf("compressed turn messages = %d, want fewer than %d", len(turnMessages), len(original)+2)
	}

	// Transcript keeps full history, shows the compaction notice at the cut.
	notices := findTranscriptKind(final, "compaction")
	if len(notices) != 1 || notices[0].Compaction == nil {
		t.Fatalf("compaction transcript notices = %+v", notices)
	}
	noticeEntry := final.Transcript[keptIndex]
	if noticeEntry.Kind != "compaction" || noticeEntry.Compaction == nil {
		t.Fatalf("notice not injected at kept index %d: %+v (kinds=%v)", keptIndex, noticeEntry, transcriptKinds(final))
	}
	if noticeEntry.Compaction.Summary != summary || noticeEntry.Compaction.TokensBefore <= 150000 || noticeEntry.Compaction.At == "" {
		t.Fatalf("compaction notice = %+v", noticeEntry.Compaction)
	}
	if final.Session.MessageCount != len(record.Messages) {
		t.Fatalf("snapshot message count = %d, want %d", final.Session.MessageCount, len(record.Messages))
	}
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if final.Revision != last[sessionID] || final.Revision == 0 {
		t.Fatalf("compaction final revision = %d, want %d", final.Revision, last[sessionID])
	}
	stateEvents := 0
	for _, event := range h.emitter.snapshot() {
		if event.SessionID == sessionID && event.Type == domain.EventStateChanged {
			stateEvents++
		}
	}
	if stateEvents < 2 {
		t.Fatalf("compaction did not emit state_changed: %d", stateEvents)
	}
}

func transcriptKinds(snapshot domain.SessionSnapshot) []string {
	out := make([]string, 0, len(snapshot.Transcript))
	for _, entry := range snapshot.Transcript {
		out = append(out, entry.Kind)
	}
	return out
}

func TestIntegrationCompactionFailuresFallbackAndNoProgress(t *testing.T) {
	cases := []struct {
		name           string
		summarizer     *scriptedResponse
		seedSingleHuge bool
		wantReqs       int
		wantSummaryReq bool
	}{
		{
			name:           "provider error falls back to full history",
			summarizer:     &scriptedResponse{Status: http.StatusInternalServerError, Body: `{"error":{"message":"summarizer boom"}}`},
			wantReqs:       2,
			wantSummaryReq: true,
		},
		{
			name:           "summary output limit does not checkpoint partial",
			summarizer:     &scriptedResponse{Text: "partial summary must not persist", Finish: "length"},
			wantReqs:       2,
			wantSummaryReq: true,
		},
		{
			name:           "empty summary does not checkpoint",
			summarizer:     &scriptedResponse{Text: "", Finish: "stop"},
			wantReqs:       2,
			wantSummaryReq: true,
		},
		{
			name:           "no progress cut skips summarizer",
			summarizer:     nil,
			seedSingleHuge: true,
			wantReqs:       1,
			wantSummaryReq: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			configureOpenAI(t, h, "sk-compaction-failure-123456", "gpt-compact")
			created, err := h.service.CreateSession(domain.KindTeach)
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			sessionID := created.Session.ID
			var original []domain.LhMessage
			if tc.seedSingleHuge {
				record := h.loadRecord(t, sessionID)
				original = []domain.LhMessage{{
					ID:        "msg_huge",
					Role:      domain.RoleUser,
					Content:   rawJSON(t, strings.Repeat("word ", 140000)),
					Timestamp: h.clock.Now().UnixMilli(),
				}}
				record.Messages = original
				h.saveRecord(t, record)
				h.provider.push(scriptedResponse{Text: "Turn proceeded."})
			} else {
				original = seedCompactionHistory(t, h, sessionID)
				h.provider.push(*tc.summarizer, scriptedResponse{Text: "Turn proceeded."})
			}
			if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "question after failure"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
				return event.SessionID == sessionID && event.Type == domain.EventTurnSettled
			})
			if settled.Status != "completed" || settled.Error != nil {
				t.Fatalf("turn did not proceed after compaction failure: %+v", settled)
			}
			final := waitIdle(t, h, sessionID)
			reqs := h.provider.requestsSnapshot()
			if len(reqs) != tc.wantReqs {
				t.Fatalf("provider requests = %d, want %d", len(reqs), tc.wantReqs)
			}
			if tc.wantSummaryReq {
				if reqs[0].system() != compaction.SummarizerSystemPrompt {
					t.Fatalf("first request was not the summarizer")
				}
				turnReq := reqs[1]
				if strings.Contains(turnReq.messageText(), "partial summary must not persist") {
					t.Fatalf("failed summary leaked into turn context")
				}
				if len(turnReq.messages()) < len(original)+1 {
					t.Fatalf("fallback turn context messages = %d, want full history >= %d", len(turnReq.messages()), len(original)+1)
				}
				if !strings.Contains(turnReq.messageText(), "seed-00") || !strings.Contains(turnReq.messageText(), "seed-31") {
					t.Fatalf("fallback turn context missing full history")
				}
			} else {
				if reqs[0].system() == compaction.SummarizerSystemPrompt {
					t.Fatalf("no-progress cut still invoked summarizer")
				}
				if len(reqs[0].messages()) < len(original)+1 {
					t.Fatalf("no-progress turn context messages = %d, want full history", len(reqs[0].messages()))
				}
			}
			record := h.loadRecord(t, sessionID)
			if markers := findCustom(record, domain.MarkerCompaction); len(markers) != 0 {
				t.Fatalf("compaction marker persisted after failure: %+v", markers)
			}
			if len(findTranscriptKind(final, "compaction")) != 0 {
				t.Fatalf("compaction notice shown after failure")
			}
			assistants := assistantMessages(record)
			if len(assistants) == 0 || contentText(t, assistants[len(assistants)-1]) != "Turn proceeded." {
				t.Fatalf("turn assistant missing after compaction failure")
			}
			if len(record.Messages) != len(original)+2 {
				t.Fatalf("record messages = %d, want %d (original + user + assistant)", len(record.Messages), len(original)+2)
			}
			last := assertContiguousRevisions(t, h.emitter.snapshot())
			if final.Revision != last[sessionID] {
				t.Fatalf("failure final revision = %d, want %d", final.Revision, last[sessionID])
			}
			if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
				t.Fatalf("foreground = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
			}
		})
	}

	t.Run("unresolved cutoff falls back to full history", func(t *testing.T) {
		h := newHarness(t)
		configureOpenAI(t, h, "sk-unresolved-cutoff-123456", "gpt-unresolved")
		created, err := h.service.CreateSession(domain.KindTeach)
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		sessionID := created.Session.ID
		record := h.loadRecord(t, sessionID)
		record.Messages = []domain.LhMessage{
			{ID: "old_user", Role: domain.RoleUser, Content: rawJSON(t, "first before context"), Timestamp: 1},
			{ID: "old_assistant", Role: domain.RoleAssistant, Content: rawJSON(t, []any{map[string]any{"type": "text", "text": "first reply"}}), Timestamp: 2},
			{ID: "old_kept", Role: domain.RoleUser, Content: rawJSON(t, "kept after context"), Timestamp: 3},
			{
				ID:         "orphan_marker",
				Role:       domain.RoleCustom,
				CustomType: domain.MarkerCompaction,
				Content:    rawJSON(t, compaction.CompactedHistoryHeader+"\n\norphan summary body"),
				Details: rawJSON(t, map[string]any{
					"firstKeptMessageId": "missing-id",
					"tokensBefore":       99999,
					"at":                 domain.FormatTimestamp(h.clock.Now()),
				}),
				Timestamp: 4,
			},
		}
		h.saveRecord(t, record)
		h.provider.push(scriptedResponse{Text: "Full history answered."})

		if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "after orphan marker"}); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
			return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "completed"
		})
		final := waitIdle(t, h, sessionID)
		reqs := h.provider.requestsSnapshot()
		if len(reqs) != 1 {
			t.Fatalf("provider requests = %d, want 1", len(reqs))
		}
		raw := string(reqs[0].Raw)
		for _, want := range []string{"first before context", "first reply", "kept after context", "orphan summary body", "after orphan marker"} {
			if !strings.Contains(raw, want) {
				t.Fatalf("unresolved cutoff fallback request missing %q: %s", want, raw)
			}
		}
		messages := reqs[0].messages()
		if len(messages) != 6 { // system + 3 original + flattened marker + new user
			t.Fatalf("fallback request messages = %d, want 6: %+v", len(messages), messages)
		}
		notices := findTranscriptKind(final, "compaction")
		if len(notices) != 1 || notices[0].Compaction == nil || notices[0].Compaction.Summary != "orphan summary body" {
			t.Fatalf("orphan compaction notice = %+v", notices)
		}
		if notices[0].Compaction.TokensBefore != 99999 {
			t.Fatalf("orphan compaction tokensBefore = %d", notices[0].Compaction.TokensBefore)
		}
		last := assertContiguousRevisions(t, h.emitter.snapshot())
		if final.Revision != last[sessionID] {
			t.Fatalf("orphan final revision = %d, want %d", final.Revision, last[sessionID])
		}
	})
}

func TestIntegrationLifecycleCrashRecoveryPendingQuestionAndRetry(t *testing.T) {
	h := newHarness(t)
	configureOpenAI(t, h, "sk-lifecycle-integration-123456", "gpt-lifecycle")

	// A Session with a pending question must survive restart and stay answerable.
	pendingCreated, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession pending: %v", err)
	}
	pendingID := pendingCreated.Session.ID
	probeArgs := map[string]any{
		"question": "Still answerable after restart?",
		"options": []any{
			map[string]any{"label": "Yes", "value": "yes"},
			map[string]any{"label": "No", "value": "no"},
		},
		"explanation":   "It survived persistence.",
		"correctAnswer": "yes",
	}
	h.provider.push(scriptedResponse{Calls: []scriptedCall{{
		ID:        "call_pending",
		Name:      "probe",
		Arguments: string(rawJSON(t, probeArgs)),
	}}})
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: pendingID, Text: "Probe me"}); err != nil {
		t.Fatalf("StartTurn pending: %v", err)
	}
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == pendingID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	pendingBefore, err := h.service.GetSessionSnapshot(pendingID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pendingBefore.PendingQuestions) != 1 || pendingBefore.PendingQuestions[0].ToolCallID != "call_pending" {
		t.Fatalf("pending before restart = %+v", pendingBefore.PendingQuestions)
	}

	// Capture a real mid-stream journal snapshot for a second Session.
	killCreated, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession kill: %v", err)
	}
	killID := killCreated.Session.ID
	hold := make(chan struct{})
	var closeHold sync.Once
	closeHoldFn := func() { closeHold.Do(func() { close(hold) }) }
	defer closeHoldFn()
	h.provider.push(scriptedResponse{
		Hold:       hold,
		PreChunks:  []string{"partial before kill "},
		PostChunks: []string{"after release"},
		Finish:     "stop",
	})
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: killID, Text: "Long answer"}); err != nil {
		t.Fatalf("StartTurn kill: %v", err)
	}
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == killID && event.Type == domain.EventAssistantText && strings.Contains(event.Text, "partial before kill")
	})
	var journalRaw string
	waitUntil(t, func() bool {
		raw, err := os.ReadFile(h.sessionPath(killID))
		if err != nil {
			return false
		}
		text := string(raw)
		if strings.Contains(text, `"activeTurn"`) && strings.Contains(text, "partial before kill") {
			journalRaw = text
			return true
		}
		return false
	}, "mid-stream activeTurn journal was not persisted")

	// Stop the live engine and restore the captured crash journal, simulating
	// process death at the captured mid-stream instant.
	if stopped, err := h.service.StopActiveTurn(); err != nil || !stopped {
		t.Fatalf("StopActiveTurn capture = %v, %v", stopped, err)
	}
	closeHoldFn()
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == killID && event.Type == domain.EventTurnSettled
	})
	waitIdle(t, h, killID)
	writeTestFile(t, h.sessionPath(killID), journalRaw)

	requestsBeforeRestart := h.provider.requestCount()
	startsBeforeRestart := h.fake.ForegroundStarts
	stopsBeforeRestart := h.fake.ForegroundStops
	if requestsBeforeRestart != 2 || startsBeforeRestart != 2 || stopsBeforeRestart != 2 {
		t.Fatalf("pre-restart counters requests=%d fg=%d/%d, want 2/2/2", requestsBeforeRestart, startsBeforeRestart, stopsBeforeRestart)
	}

	// New Service on the same root recovers the journal without resuming or
	// calling the provider.
	restarted := h.restart()
	if h.provider.requestCount() != requestsBeforeRestart {
		t.Fatalf("startup recovery called provider: %d -> %d", requestsBeforeRestart, h.provider.requestCount())
	}
	if h.fake.ForegroundStarts != startsBeforeRestart || h.fake.ForegroundStops != stopsBeforeRestart {
		t.Fatalf("startup recovery touched foreground service: %d/%d -> %d/%d",
			startsBeforeRestart, stopsBeforeRestart, h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	recoveryEvents := h.emitter.snapshot()
	if len(recoveryEvents) != 1 || recoveryEvents[0].SessionID != killID ||
		recoveryEvents[0].Type != domain.EventStateChanged || recoveryEvents[0].Revision != 1 {
		t.Fatalf("recovery events = %+v", recoveryEvents)
	}

	recovered, err := restarted.GetSessionSnapshot(killID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot recovered: %v", err)
	}
	if recovered.Revision != 1 || recovered.Session.Busy || recovered.ActiveTurn != nil || !recovered.CanRetry {
		t.Fatalf("recovered snapshot = %+v active=%+v canRetry=%v", recovered.Session, recovered.ActiveTurn, recovered.CanRetry)
	}
	if recovered.Session.MessageCount != 2 {
		t.Fatalf("recovered message count = %d, want 2", recovered.Session.MessageCount)
	}
	assistantEntries := findTranscriptKind(recovered, "assistant_text")
	if len(assistantEntries) != 1 || assistantEntries[0].Text != "partial before kill " ||
		assistantEntries[0].Status != "interrupted" || assistantEntries[0].Error == nil ||
		!strings.Contains(assistantEntries[0].Error.Message, "closed before the Turn finished") {
		t.Fatalf("recovered transcript entries = %+v", assistantEntries)
	}
	record := h.loadRecord(t, killID)
	if len(record.Messages) != 2 || record.ActiveTurn != nil {
		t.Fatalf("recovered record = %+v activeTurn=%+v", record.Messages, record.ActiveTurn)
	}
	interrupted := record.Messages[1]
	if interrupted.Role != domain.RoleAssistant || interrupted.StopReason != "interrupted" ||
		interrupted.ErrorMessage != "The app was closed before the Turn finished." ||
		contentText(t, interrupted) != "partial before kill " {
		t.Fatalf("interrupted assistant = %+v content=%q", interrupted, contentText(t, interrupted))
	}

	pendingAfter, err := restarted.GetSessionSnapshot(pendingID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot pending after restart: %v", err)
	}
	if len(pendingAfter.PendingQuestions) != 1 || pendingAfter.PendingQuestions[0].ToolCallID != "call_pending" ||
		pendingAfter.PendingQuestions[0].Pending != true {
		t.Fatalf("pending questions after restart = %+v", pendingAfter.PendingQuestions)
	}

	// Retry the interrupted turn: the partial attempt stays in the record but is
	// omitted from the temporary provider context.
	h.provider.push(scriptedResponse{Text: "Recovered after crash."})
	if _, err := restarted.RetryTurn(killID); err != nil {
		t.Fatalf("RetryTurn interrupted: %v", err)
	}
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == killID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	afterRetry := waitIdle(t, h, killID)
	record = h.loadRecord(t, killID)
	if len(record.Messages) != 3 {
		t.Fatalf("messages after crash retry = %d, want 3", len(record.Messages))
	}
	if record.Messages[1].ErrorMessage != "The app was closed before the Turn finished." ||
		contentText(t, record.Messages[2]) != "Recovered after crash." {
		t.Fatalf("crash retry record = %+v", record.Messages)
	}
	if afterRetry.CanRetry || afterRetry.Session.Busy {
		t.Fatalf("after crash retry snapshot = %+v canRetry=%v", afterRetry.Session, afterRetry.CanRetry)
	}
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 3 {
		t.Fatalf("provider requests after crash retry = %d, want 3", len(reqs))
	}
	if strings.Contains(string(reqs[2].Raw), "partial before kill") {
		t.Fatalf("crash retry request included interrupted partial output: %s", string(reqs[2].Raw))
	}
	for _, message := range reqs[2].messages() {
		if message["role"] == "assistant" {
			t.Fatalf("crash retry request included interrupted assistant: %+v", message)
		}
	}
	if h.fake.ForegroundStarts != 3 || h.fake.ForegroundStops != 3 {
		t.Fatalf("foreground after crash retry = %d/%d, want 3/3", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	// Answer the pending question from the other Session after restart.
	h.provider.push(scriptedResponse{Text: "Pending answered after restart."})
	if _, err := restarted.SubmitQuestionAnswer(domain.QuestionAnswerRequest{
		SessionID:      pendingID,
		ToolCallID:     "call_pending",
		SelectedValues: []string{"yes"},
	}); err != nil {
		t.Fatalf("SubmitQuestionAnswer pending after restart: %v", err)
	}
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == pendingID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	afterPending := waitIdle(t, h, pendingID)
	if len(afterPending.PendingQuestions) != 0 {
		t.Fatalf("pending question not cleared after answer: %+v", afterPending.PendingQuestions)
	}
	pendingRecord := h.loadRecord(t, pendingID)
	answerResult := toolResultFor(pendingRecord, "call_pending")
	if answerResult == nil || answerResult.IsError {
		t.Fatalf("pending answer result = %+v", answerResult)
	}
	if details := detailsMap(t, *answerResult); details["correct"] != true {
		t.Fatalf("pending answer details = %+v", details)
	}
	if len(h.provider.requestsSnapshot()) != 4 {
		t.Fatalf("provider requests after pending answer = %d, want 4", len(h.provider.requestsSnapshot()))
	}
	for _, message := range assistantMessages(pendingRecord) {
		if contentText(t, message) == "Pending answered after restart." {
			goto foundClosing
		}
	}
	t.Fatalf("pending continuation assistant missing")
foundClosing:
	if h.fake.ForegroundStarts != 4 || h.fake.ForegroundStops != 4 {
		t.Fatalf("foreground after pending answer = %d/%d, want 4/4", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	// Revisions remain contiguous per Session and match each final snapshot.
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	finalKill, err := restarted.GetSessionSnapshot(killID)
	if err != nil {
		t.Fatal(err)
	}
	finalPending, err := restarted.GetSessionSnapshot(pendingID)
	if err != nil {
		t.Fatal(err)
	}
	if finalKill.Revision != last[killID] || finalPending.Revision != last[pendingID] {
		t.Fatalf("final revisions kill=%d/%d pending=%d/%d",
			finalKill.Revision, last[killID], finalPending.Revision, last[pendingID])
	}
}
