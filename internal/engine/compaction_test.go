package engine_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/compaction"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func seedBigHistory(t *testing.T, h *harness, id string, count, chars int) *domain.ChatRecord {
	t.Helper()
	h.createSession(id, domain.KindTeach)
	rec := h.load(id)
	now := h.clock.Now().UnixMilli()
	body := strings.Repeat("word ", chars/5)
	for i := range count {
		role := domain.RoleUser
		content := rawTestString(t, body)
		if i%2 == 1 {
			role = domain.RoleAssistant
			content = rawTestBlocks(t, body)
		}
		rec.Messages = append(rec.Messages, domain.LhMessage{
			ID:        "msg_big_" + strconv.Itoa(i),
			Role:      role,
			Content:   content,
			Timestamp: now + int64(i),
		})
	}
	h.save(rec)
	return rec
}

func rawTestBlocks(t *testing.T, text string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal([]any{map[string]any{"type": "text", "text": text}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rawTestString(t *testing.T, s string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCompactionPreTurnSummaryMarksRecordAndEmitsState(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{compactionThreshold: 500})
	original := seedBigHistory(t, h, "sess_compact", 32, 4000)
	summary := "## The learner's understanding\nKnows words.\n## The current moment\nContinue."
	hold := make(chan struct{})
	arrived := make(chan struct{}, 1)
	h.provider.push(
		scriptedResponse{
			Arrived: arrived,
			Hold:    hold,
			PostSSE: textSSE(summary) + finishSSE("stop"),
		},
		scriptedResponse{Text: "After compaction."},
	)

	if err := h.eng.StartTurn("sess_compact", "new question", nil); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatalf("summarizer request never arrived")
	}
	if !h.eng.Compacting("sess_compact") {
		t.Fatalf("Compacting = false during summarizer")
	}
	close(hold)
	h.eng.Wait("sess_compact")
	if h.eng.Compacting("sess_compact") {
		t.Fatalf("Compacting = true after summarizer")
	}

	reqs := h.provider.requests()
	if len(reqs) != 2 {
		t.Fatalf("provider requests = %d, want 2 (summarizer + turn)", len(reqs))
	}
	if reqs[0].system() != compaction.SummarizerSystemPrompt {
		t.Fatalf("summarizer system prompt mismatch")
	}
	if len(reqs[0].toolNames()) != 0 {
		t.Fatalf("summarizer exposed tools: %v", reqs[0].toolNames())
	}
	summaryMsgs := reqs[0].messages()
	var userPrompt string
	for _, m := range summaryMsgs {
		if m["role"] == "user" {
			userPrompt, _ = m["content"].(string)
		}
	}
	if userPrompt == "" {
		t.Fatalf("summarizer messages missing user prompt: %+v", summaryMsgs)
	}
	if !strings.Contains(userPrompt, "TRANSCRIPT TO SUMMARIZE") || !strings.Contains(userPrompt, "word word") {
		t.Fatalf("summarizer prompt missing transcript span")
	}

	rec := h.load("sess_compact")
	if len(rec.Messages) != len(original.Messages)+3 {
		t.Fatalf("record messages = %d, want %d (marker + new input + assistant)", len(rec.Messages), len(original.Messages)+3)
	}
	marker := rec.Messages[len(original.Messages)]
	if marker.Role != domain.RoleCustom || marker.CustomType != domain.MarkerCompaction {
		t.Fatalf("marker message = %+v", marker)
	}
	if !strings.HasPrefix(contentText(marker), compaction.CompactedHistoryHeader) || !strings.Contains(contentText(marker), "Knows words.") {
		t.Fatalf("marker content = %q", contentText(marker))
	}
	markerDetails := detailsMap(t, marker)
	if markerDetails["tokensBefore"].(float64) <= 500 {
		t.Fatalf("tokensBefore = %v, want > threshold", markerDetails["tokensBefore"])
	}
	if markerDetails["model"] != "test-model" {
		t.Fatalf("marker model = %v", markerDetails["model"])
	}
	firstKept, _ := markerDetails["firstKeptMessageId"].(string)
	foundKept := false
	for _, m := range original.Messages {
		if m.ID == firstKept {
			foundKept = true
		}
	}
	if !foundKept {
		t.Fatalf("firstKeptMessageId %q not in original record", firstKept)
	}
	newInput := rec.Messages[len(original.Messages)+1]
	if newInput.Role != domain.RoleUser || contentText(newInput) != "new question" {
		t.Fatalf("new input not immediately after marker: %+v", newInput)
	}
	assistants := assistantMessages(rec)
	if len(assistants) == 0 || contentText(assistants[len(assistants)-1]) != "After compaction." {
		t.Fatalf("final assistant missing")
	}

	// The actual turn request is the compressed projection: summary head, kept
	// tail, and the new learner input.
	turnMsgs := reqs[1].messages()
	if len(turnMsgs) == 0 {
		t.Fatalf("turn request has no messages")
	}
	headText := ""
	for _, m := range turnMsgs {
		if m["role"] != "user" {
			continue
		}
		text, _ := m["content"].(string)
		if strings.Contains(text, compaction.CompactedHistoryHeader) {
			headText = text
			break
		}
	}
	if !strings.Contains(headText, "Knows words.") {
		t.Fatalf("compressed head missing summary: %q", headText)
	}
	if len(turnMsgs) >= len(original.Messages) {
		t.Fatalf("compressed request still has %d messages (original %d)", len(turnMsgs), len(original.Messages))
	}
	if !hasEvent(h.events.snapshot(), domain.EventStateChanged) {
		t.Fatalf("compaction did not emit state_changed")
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func TestCompactionFailuresLeaveRecordUntouchedAndTurnProceeds(t *testing.T) {
	cases := []struct {
		name              string
		summarizer        scriptedResponse
		wantMarker        bool
		seedNoProgress    bool
		thresholdOverride int
	}{
		{name: "provider error", summarizer: scriptedResponse{Status: 500, Body: `{"error":{"message":"boom"}}`}},
		{name: "output limit", summarizer: scriptedResponse{Text: "partial summary", Finish: "length"}},
		{name: "empty summary", summarizer: scriptedResponse{Text: "", Finish: "stop"}},
		{name: "no progress cut", summarizer: scriptedResponse{Text: "unused"}, seedNoProgress: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, harnessOpts{compactionThreshold: 500})
			if tc.seedNoProgress {
				h.createSession("sess_cf", domain.KindTeach)
				rec := h.load("sess_cf")
				rec.Messages = []domain.LhMessage{{
					ID:        "msg_huge",
					Role:      domain.RoleUser,
					Content:   rawTestString(t, strings.Repeat("word ", 80_000)),
					Timestamp: h.clock.Now().UnixMilli(),
				}}
				h.save(rec)
				h.provider.push(scriptedResponse{Text: "Turn proceeded."})
			} else {
				seedBigHistory(t, h, "sess_cf", 32, 4000)
				h.provider.push(tc.summarizer, scriptedResponse{Text: "Turn proceeded."})
			}
			if err := h.eng.StartTurn("sess_cf", "question", nil); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			h.eng.Wait("sess_cf")
			rec := h.load("sess_cf")
			for _, m := range rec.Messages {
				if m.CustomType == domain.MarkerCompaction {
					t.Fatalf("compaction marker persisted for failing summarizer: %+v", m)
				}
			}
			assistants := assistantMessages(rec)
			if len(assistants) == 0 || contentText(assistants[len(assistants)-1]) != "Turn proceeded." {
				t.Fatalf("turn did not proceed after compaction failure: %+v", assistants)
			}
			reqs := h.provider.requests()
			wantReqs := 2
			if tc.seedNoProgress {
				wantReqs = 1
				if reqs[0].system() == compaction.SummarizerSystemPrompt {
					t.Fatalf("no-progress cut still invoked summarizer")
				}
			}
			if len(reqs) != wantReqs {
				t.Fatalf("provider requests = %d, want %d", len(reqs), wantReqs)
			}
			if !tc.seedNoProgress {
				if reqs[0].system() != compaction.SummarizerSystemPrompt {
					t.Fatalf("first request is not the summarizer")
				}
				// The turn request carries the full uncompressed history.
				turnMsgs := reqs[1].messages()
				if len(turnMsgs) < 30 {
					t.Fatalf("turn request messages = %d, want full old history", len(turnMsgs))
				}
			}
			assertContiguousRevisions(t, h.events.snapshot())
		})
	}
}
