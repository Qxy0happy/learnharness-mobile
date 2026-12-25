package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

type capturedProviderRequest struct {
	Method string
	Path   string
	Auth   string
	Model  string
	Body   map[string]any
}

type appFakeProvider struct {
	t      *testing.T
	server *httptest.Server

	mu             sync.Mutex
	requests       []capturedProviderRequest
	chatStatus     int
	chatFailBody   string
	chatText       string
	modelsStatus   int
	modelsBody     string
	modelsFailBody string
}

func newAppFakeProvider(t *testing.T) *appFakeProvider {
	t.Helper()
	p := &appFakeProvider{
		t:        t,
		chatText: "Hello from provider.",
	}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.server.Close)
	return p
}

func (p *appFakeProvider) baseURL() string {
	return p.server.URL + "/v1"
}

func (p *appFakeProvider) setChatFailure(status int, body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chatStatus = status
	p.chatFailBody = body
}

func (p *appFakeProvider) setModelsResponse(status int, body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.modelsStatus = status
	p.modelsBody = body
	p.modelsFailBody = body
}

func (p *appFakeProvider) requestsSnapshot() []capturedProviderRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

func (p *appFakeProvider) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	model, _ := body["model"].(string)

	p.mu.Lock()
	p.requests = append(p.requests, capturedProviderRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Auth:   r.Header.Get("Authorization"),
		Model:  model,
		Body:   body,
	})
	chatStatus := p.chatStatus
	chatFailBody := p.chatFailBody
	chatText := p.chatText
	modelsStatus := p.modelsStatus
	modelsBody := p.modelsBody
	modelsFailBody := p.modelsFailBody
	p.mu.Unlock()

	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
		if chatStatus != 0 {
			w.WriteHeader(chatStatus)
			_, _ = io.WriteString(w, chatFailBody)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		writeSSE(w, map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": chatText}}},
		})
		writeSSE(w, map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
		if modelsStatus != 0 {
			w.WriteHeader(modelsStatus)
			_, _ = io.WriteString(w, modelsFailBody)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, modelsBody)
	default:
		http.NotFound(w, r)
	}
}

func writeSSE(w http.ResponseWriter, value any) {
	encoded, _ := json.Marshal(value)
	_, _ = io.WriteString(w, "data: "+string(encoded)+"\n\n")
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func waitForIdle(t *testing.T, h *harness, sessionID string) domain.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		snapshot, err := h.service.GetSessionSnapshot(sessionID)
		if err != nil {
			t.Fatalf("GetSessionSnapshot while waiting idle: %v", err)
		}
		if !snapshot.Session.Busy && snapshot.ActiveTurn == nil {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not become idle: %+v", sessionID, snapshot)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func assertContiguousEvents(t *testing.T, events []domain.SessionEvent, sessionID string) int64 {
	t.Helper()
	var last int64
	for i, event := range events {
		if event.SessionID != sessionID {
			continue
		}
		if event.Revision != last+1 {
			t.Fatalf("event %d (%s) revision = %d, want %d; events=%+v", i, event.Type, event.Revision, last+1, events)
		}
		last = event.Revision
	}
	return last
}

func TestServiceEngineTurnWiringAndOverride(t *testing.T) {
	h := newHarness(t)
	provider := newAppFakeProvider(t)
	const secret = "sk-turn-secret-987654321"
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: provider.baseURL()}); err != nil {
		t.Fatalf("SaveProviderConfig: %v", err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-default"}); err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	id := created.Session.ID

	if stopped, err := h.service.StopActiveTurn(); err != nil || stopped {
		t.Fatalf("StopActiveTurn idle = %v, %v", stopped, err)
	}

	updated, err := h.service.ChangeSessionModel(id, domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-override"})
	if err != nil {
		t.Fatalf("ChangeSessionModel: %v", err)
	}
	if !updated.Readiness.Ready {
		t.Fatalf("overridden session readiness = %+v", updated.Readiness)
	}

	started, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: id, Text: "Explain derivatives."})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if started.Revision <= updated.Revision {
		t.Fatalf("StartTurn snapshot revision = %d, want > %d", started.Revision, updated.Revision)
	}

	settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	if settled.TurnID == "" {
		t.Fatalf("turn_settled event missing turnId: %+v", settled)
	}
	final := waitForIdle(t, h, id)
	events := h.emitter.snapshot()
	lastRevision := assertContiguousEvents(t, events, id)
	if final.Revision != lastRevision {
		t.Fatalf("final snapshot revision = %d, want last event revision %d", final.Revision, lastRevision)
	}
	if final.Session.MessageCount != 2 {
		t.Fatalf("message count after turn = %d, want 2", final.Session.MessageCount)
	}
	foundAssistant := false
	for _, entry := range final.Transcript {
		if entry.Kind == "assistant_text" && entry.Text == "Hello from provider." && entry.Status == "complete" {
			foundAssistant = true
		}
	}
	if !foundAssistant {
		t.Fatalf("assistant transcript entry missing: %+v", final.Transcript)
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground counts = starts %d stops %d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	requests := provider.requestsSnapshot()
	if len(requests) != 1 {
		t.Fatalf("provider requests = %+v, want 1", requests)
	}
	req := requests[0]
	if req.Method != http.MethodPost || req.Path != "/v1/chat/completions" {
		t.Fatalf("provider request = %s %s", req.Method, req.Path)
	}
	if req.Auth != "Bearer "+secret {
		t.Fatalf("provider authorization = %q", req.Auth)
	}
	if req.Model != "gpt-override" {
		t.Fatalf("provider model = %q, want session override gpt-override", req.Model)
	}

	// The API key never appears in persisted files, snapshots, or events.
	sessionRaw := h.readFile(t, h.sessionPath(id))
	settingsRaw := h.readFile(t, filepath.Join(h.root, "settings.json"))
	for name, content := range map[string]string{
		"settings.json": settingsRaw,
		"session file":  sessionRaw,
		"snapshot":      mustJSON(t, final),
		"events":        mustJSON(t, events),
	} {
		if strings.Contains(content, secret) {
			t.Fatalf("%s leaks API key: %s", name, content)
		}
	}

	// A provider failure settles with an actionable error that never leaks the key.
	provider.setChatFailure(http.StatusUnauthorized, `{"error":{"message":"Incorrect API key provided: `+secret+`"}}`)
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: id, Text: "Second question."}); err != nil {
		t.Fatalf("second StartTurn: %v", err)
	}
	failed := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.Type == domain.EventTurnSettled && event.Status == "failed"
	})
	if failed.Error == nil {
		t.Fatalf("failed turn_settled missing error: %+v", failed)
	}
	if strings.Contains(failed.Error.Message, secret) || strings.Contains(mustJSON(t, failed), secret) {
		t.Fatalf("provider failure leaked API key: %+v", failed)
	}
	afterFailure := waitForIdle(t, h, id)
	if afterFailure.CanRetry != true {
		t.Fatalf("CanRetry after failed turn = %v, want true", afterFailure.CanRetry)
	}
	if strings.Contains(mustJSON(t, afterFailure), secret) {
		t.Fatal("failure snapshot leaks API key")
	}
	if h.fake.ForegroundStarts != 2 || h.fake.ForegroundStops != 2 {
		t.Fatalf("foreground counts after failure = starts %d stops %d, want 2/2", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
}

func TestServiceStartTurnNotReadyDoesNotPersistOrStartForeground(t *testing.T) {
	h := newHarness(t)
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	id := created.Session.ID

	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: id, Text: "Hello"}); err == nil {
		t.Fatal("StartTurn without model succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeNotReady)
		if !strings.Contains(strings.ToLower(appErr.Message), "model") {
			t.Fatalf("not_ready message not actionable: %q", appErr.Message)
		}
	}
	snapshot, err := h.service.GetSessionSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Session.MessageCount != 0 || len(snapshot.Transcript) != 0 {
		t.Fatalf("unready StartTurn persisted messages: %+v", snapshot.Session)
	}
	if h.fake.ForegroundStarts != 0 {
		t.Fatalf("unready StartTurn started foreground %d times", h.fake.ForegroundStarts)
	}

	// Missing key blocks inference even when the model is configured.
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"}); err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: id, Text: "Hello"}); err == nil {
		t.Fatal("StartTurn without key succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeNotReady)
		if !strings.Contains(appErr.Message, "API key") {
			t.Fatalf("missing-key message not actionable: %q", appErr.Message)
		}
	}

	// A hand-edited invalid base URL also blocks inference before persistence.
	const secret = "sk-notready-secret-444"
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	settingsPath := filepath.Join(h.root, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"providers":[{"provider":"openai-compatible","baseUrl":"ftp://bad"}],"defaultModel":{"provider":"openai-compatible","modelId":"gpt-4o"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: id, Text: "Hello"}); err == nil {
		t.Fatal("StartTurn with invalid base URL succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeNotReady)
		if !strings.Contains(strings.ToLower(appErr.Message), "base url") || strings.Contains(appErr.Message, secret) {
			t.Fatalf("base_url_invalid message = %q", appErr.Message)
		}
	}
	if h.fake.ForegroundStarts != 0 {
		t.Fatalf("unready StartTurn started foreground %d times", h.fake.ForegroundStarts)
	}
}

func TestServiceFetchModelsSuccessAndFailure(t *testing.T) {
	h := newHarness(t)
	provider := newAppFakeProvider(t)
	const secret = "sk-models-secret-556677"
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: provider.baseURL()}); err != nil {
		t.Fatalf("SaveProviderConfig: %v", err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	provider.setModelsResponse(http.StatusOK, `{"data":[{"id":"z-model","name":"Zed"},{"id":"a-model"}]}`)
	models, err := h.service.FetchModels(domain.ProviderOpenAICompatible)
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if len(models) != 2 || models[0].ID != "a-model" || models[0].Name != "a-model" || models[1].ID != "z-model" || models[1].Name != "Zed" {
		t.Fatalf("models = %+v", models)
	}
	requests := provider.requestsSnapshot()
	if len(requests) != 1 || requests[0].Method != http.MethodGet || requests[0].Path != "/v1/models" || requests[0].Auth != "Bearer "+secret {
		t.Fatalf("model list request = %+v", requests)
	}

	if _, err := h.service.FetchModels("bogus"); err == nil {
		t.Fatal("FetchModels bogus provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}

	// Provider auth failure maps to a safe actionable error without the key.
	provider.setModelsResponse(http.StatusUnauthorized, `{"error":{"message":"Invalid API key `+secret+`"}}`)
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels 401 succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodePermissionDenied)
		if strings.Contains(appErr.Message, secret) || !strings.Contains(strings.ToLower(appErr.Message), "api key") {
			t.Fatalf("401 error = %q", appErr.Message)
		}
		if strings.Contains(mustJSON(t, appErr), secret) {
			t.Fatal("401 error JSON leaks API key")
		}
	}

	// Server errors map to provider_error and keep manual entry possible.
	provider.setModelsResponse(http.StatusInternalServerError, `{"error":{"message":"upstream exploded"}}`)
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels 500 succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeProviderError)
		if !strings.Contains(appErr.Message, "upstream exploded") || strings.Contains(appErr.Message, secret) {
			t.Fatalf("500 error = %q", appErr.Message)
		}
	}

	// A hand-edited invalid base URL fails without any network request.
	before := len(provider.requestsSnapshot())
	if err := os.WriteFile(filepath.Join(h.root, "settings.json"), []byte(`{"providers":[{"provider":"openai-compatible","baseUrl":"ftp://bad"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels invalid base URL succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if after := len(provider.requestsSnapshot()); after != before {
		t.Fatalf("invalid base URL performed network request: %d -> %d", before, after)
	}
}

func writeSourceFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServicePickAttachmentsPerSourceCancelAndCleanup(t *testing.T) {
	h := newHarness(t)
	srcDir := t.TempDir()
	goodA := writeSourceFile(t, srcDir, "notes.txt", "hello attachment")
	goodB := writeSourceFile(t, srcDir, "guide.md", "# Guide\nbody")
	onlyB := writeSourceFile(t, srcDir, "later.txt", "later body")
	missing := filepath.Join(srcDir, "missing.pdf")

	sessionA, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	idA := sessionA.Session.ID
	h.fake.Files = []string{goodA, missing, goodB}
	result, err := h.service.PickAttachments(idA)
	if err != nil {
		t.Fatalf("PickAttachments: %v", err)
	}
	if len(result.Groups) != 3 {
		t.Fatalf("groups = %+v, want 3", result.Groups)
	}
	if result.Groups[0].Source != filepath.Base(goodA) || len(result.Groups[0].Files) != 1 || result.Groups[0].Error != "" {
		t.Fatalf("good group A = %+v", result.Groups[0])
	}
	if result.Groups[1].Source != filepath.Base(missing) || result.Groups[1].Error == "" || !strings.Contains(result.Groups[1].Error, "missing.pdf") {
		t.Fatalf("failed group = %+v", result.Groups[1])
	}
	if result.Groups[2].Source != filepath.Base(goodB) || len(result.Groups[2].Files) != 1 {
		t.Fatalf("good group B = %+v", result.Groups[2])
	}
	for _, source := range []string{goodA, goodB} {
		if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("picker cache source %s was not removed: %v", source, err)
		}
	}

	events := h.emitter.snapshot()
	if len(events) != 1 || events[0].SessionID != idA || events[0].Type != domain.EventStateChanged || events[0].Revision != 1 {
		t.Fatalf("attachment events = %+v", events)
	}
	snapshotA, err := h.service.GetSessionSnapshot(idA)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshotA.Attachments) != 2 {
		t.Fatalf("attachments after pick = %+v", snapshotA.Attachments)
	}
	if snapshotA.Revision != 1 {
		t.Fatalf("snapshot revision = %d, want 1", snapshotA.Revision)
	}
	attA0 := filepath.Join(h.root, "attachments", filepath.FromSlash(snapshotA.Attachments[0].RelPath))
	attA1 := filepath.Join(h.root, "attachments", filepath.FromSlash(snapshotA.Attachments[1].RelPath))
	for _, file := range []string{attA0, attA1} {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("imported file missing %s: %v", file, err)
		}
	}

	// Empty selection and picker cancellation return an empty result with no events.
	beforeEvents := len(h.emitter.snapshot())
	beforePicks := h.fake.PickCalls
	h.fake.Files = nil
	emptyResult, err := h.service.PickAttachments(idA)
	if err != nil {
		t.Fatalf("cancel PickAttachments: %v", err)
	}
	if emptyResult.Groups == nil || len(emptyResult.Groups) != 0 {
		t.Fatalf("cancel result = %+v", emptyResult)
	}
	if len(h.emitter.snapshot()) != beforeEvents {
		t.Fatalf("cancel emitted events")
	}
	if h.fake.PickCalls != beforePicks+1 {
		t.Fatalf("picker calls = %d, want %d", h.fake.PickCalls, beforePicks+1)
	}
	h.fake.PickFunc = func(context.Context) ([]string, error) { return nil, context.Canceled }
	cancelResult, err := h.service.PickAttachments(idA)
	if err != nil || cancelResult.Groups == nil || len(cancelResult.Groups) != 0 {
		t.Fatalf("context cancel result = %+v, %v", cancelResult, err)
	}
	if len(h.emitter.snapshot()) != beforeEvents {
		t.Fatalf("context cancel emitted events")
	}
	h.fake.PickFunc = func(context.Context) ([]string, error) { return nil, errors.New("picker denied") }
	if _, err := h.service.PickAttachments(idA); err == nil {
		t.Fatal("picker failure succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeAttachmentError)
		if strings.Contains(appErr.Message, "denied") {
			t.Fatalf("picker error leaks raw detail: %q", appErr.Message)
		}
	}
	h.fake.PickFunc = nil
	beforePicks = h.fake.PickCalls
	if _, err := h.service.PickAttachments("sess_missing"); err == nil {
		t.Fatal("missing session pick succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if h.fake.PickCalls != beforePicks {
		t.Fatal("missing session opened picker")
	}

	// Deleting a Session removes only its own attachment files/directories.
	sessionB, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	idB := sessionB.Session.ID
	h.fake.Files = []string{onlyB}
	if _, err := h.service.PickAttachments(idB); err != nil {
		t.Fatalf("PickAttachments B: %v", err)
	}
	snapshotB, err := h.service.GetSessionSnapshot(idB)
	if err != nil || len(snapshotB.Attachments) != 1 {
		t.Fatalf("snapshot B = %+v, %v", snapshotB, err)
	}
	attB := filepath.Join(h.root, "attachments", filepath.FromSlash(snapshotB.Attachments[0].RelPath))
	if err := h.service.DeleteSession(idA); err != nil {
		t.Fatalf("DeleteSession A: %v", err)
	}
	for _, file := range []string{attA0, attA1} {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deleted session attachment still exists %s: %v", file, err)
		}
	}
	if _, err := os.Stat(attB); err != nil {
		t.Fatalf("other session attachment removed: %v", err)
	}
	if err := h.service.DeleteSession(idB); err != nil {
		t.Fatalf("DeleteSession B: %v", err)
	}
	if _, err := os.Stat(attB); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted session B attachment still exists: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(h.root, "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("attachments root still has entries: %+v", entries)
	}
}

func TestServiceCorruptSessionsIsolatedAndListedWithErrors(t *testing.T) {
	h := newHarness(t)
	valid, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionsDir := filepath.Join(h.root, "sessions")
	corruptPath := filepath.Join(sessionsDir, "sess_corrupt.json")
	corruptRaw := []byte(`{"id":`)
	if err := os.WriteFile(corruptPath, corruptRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	futurePath := filepath.Join(sessionsDir, "sess_future.json")
	if err := os.WriteFile(futurePath, []byte(`{"id":"sess_future","version":99,"title":"Future"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := h.service.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("list = %+v, want 3 entries", list)
	}
	byID := make(map[string]domain.SessionSummary, len(list))
	for _, summary := range list {
		byID[summary.ID] = summary
	}
	good, ok := byID[valid.Session.ID]
	if !ok || good.Error != nil || good.Title != "New Teaching Session" || good.Kind != domain.KindTeach {
		t.Fatalf("valid summary = %+v (present=%v)", good, ok)
	}
	corruptSummary, ok := byID["sess_corrupt"]
	if !ok || corruptSummary.Error == nil {
		t.Fatalf("corrupt summary = %+v (present=%v)", corruptSummary, ok)
	}
	if corruptSummary.Error.Code != domain.CodeCorruptRecord || strings.TrimSpace(corruptSummary.Error.Message) == "" {
		t.Fatalf("corrupt list error = %+v", corruptSummary.Error)
	}
	futureSummary, ok := byID["sess_future"]
	if !ok || futureSummary.Error == nil || futureSummary.Error.Code != domain.CodeUnsupportedVersion {
		t.Fatalf("future summary = %+v (present=%v)", futureSummary, ok)
	}
	if list[0].ID != valid.Session.ID {
		t.Fatalf("readable session not first: %+v", list)
	}

	if _, err := h.service.GetSessionSnapshot("sess_corrupt"); err == nil {
		t.Fatal("corrupt snapshot succeeded")
	} else {
		assertAppError(t, err, domain.CodeCorruptRecord)
	}
	if _, err := h.service.GetSessionSnapshot("sess_future"); err == nil {
		t.Fatal("future snapshot succeeded")
	} else {
		assertAppError(t, err, domain.CodeUnsupportedVersion)
	}
	if _, err := h.service.GetSessionSnapshot(valid.Session.ID); err != nil {
		t.Fatalf("valid session affected by corrupt sibling: %v", err)
	}
	if err := h.service.RenameSession("sess_corrupt", "Changed"); err == nil {
		t.Fatal("rename corrupt succeeded")
	} else {
		assertAppError(t, err, domain.CodeCorruptRecord)
	}
	if got, err := os.ReadFile(corruptPath); err != nil || string(got) != string(corruptRaw) {
		t.Fatalf("corrupt record changed: %q, %v", got, err)
	}

	if err := h.service.DeleteSession("sess_corrupt"); err != nil {
		t.Fatalf("DeleteSession corrupt: %v", err)
	}
	if _, err := os.Stat(corruptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt record still exists: %v", err)
	}
	if err := h.service.DeleteSession("sess_future"); err != nil {
		t.Fatalf("DeleteSession future: %v", err)
	}
	if err := h.service.DeleteSession("../escape"); err == nil {
		t.Fatal("traversal delete succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	list, err = h.service.ListSessions()
	if err != nil || len(list) != 1 || list[0].ID != valid.Session.ID || list[0].Error != nil {
		t.Fatalf("list after corrupt deletes = %+v, %v", list, err)
	}
}

func TestServiceStartupRecovery(t *testing.T) {
	h := newHarness(t)
	st := store.NewSessionStore(h.root)
	started := "2026-12-25T09:00:00.000Z"
	record := &domain.ChatRecord{
		ID:        "sess_recover",
		Title:     "Recovered",
		CreatedAt: started,
		UpdatedAt: started,
		Kind:      domain.KindTeach,
		Messages: []domain.LhMessage{
			{ID: "m_user", Role: domain.RoleUser, Content: json.RawMessage(`"hello"`), Timestamp: 1700000000000},
		},
		ActiveTurn: &domain.ActiveTurnJournal{
			TurnID:    "turn_prev",
			StartedAt: started,
			PartialAssistant: &domain.LhMessage{
				ID:         "m_partial",
				Role:       domain.RoleAssistant,
				Content:    json.RawMessage(`[{"type":"text","text":"partial answer"}]`),
				Timestamp:  1700000001000,
				StopReason: "pending",
			},
		},
	}
	if err := st.Save(record); err != nil {
		t.Fatalf("seed journal: %v", err)
	}

	h.restart()
	events := h.emitter.snapshot()
	if len(events) != 1 || events[0].SessionID != "sess_recover" || events[0].Type != domain.EventStateChanged || events[0].Revision != 1 {
		t.Fatalf("recovery events = %+v", events)
	}
	snapshot, err := h.service.GetSessionSnapshot("sess_recover")
	if err != nil {
		t.Fatalf("GetSessionSnapshot after recovery: %v", err)
	}
	if snapshot.Revision != 1 {
		t.Fatalf("snapshot revision = %d, want 1", snapshot.Revision)
	}
	if snapshot.ActiveTurn != nil || snapshot.Session.Busy {
		t.Fatalf("recovered session still active: %+v busy=%v", snapshot.ActiveTurn, snapshot.Session.Busy)
	}
	if snapshot.Session.MessageCount != 2 || !snapshot.CanRetry {
		t.Fatalf("recovered session summary = %+v canRetry=%v", snapshot.Session, snapshot.CanRetry)
	}
	foundInterrupted := false
	for _, entry := range snapshot.Transcript {
		if entry.Kind == "assistant_text" && entry.Text == "partial answer" && entry.Status == "interrupted" && entry.Error != nil {
			foundInterrupted = true
		}
	}
	if !foundInterrupted {
		t.Fatalf("interrupted assistant entry missing: %+v", snapshot.Transcript)
	}
	if h.fake.ForegroundStarts != 0 {
		t.Fatalf("recovery started foreground %d times", h.fake.ForegroundStarts)
	}
	reloaded, err := st.Load("sess_recover")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.ActiveTurn != nil {
		t.Fatalf("journal not cleared: %+v", reloaded.ActiveTurn)
	}
	if last := reloaded.Messages[len(reloaded.Messages)-1]; last.Role != domain.RoleAssistant || last.StopReason != "interrupted" || last.ErrorMessage == "" {
		t.Fatalf("recovered assistant message = %+v", last)
	}
}

func TestServiceCorruptSettingsReportedWithoutLosingKeys(t *testing.T) {
	h := newHarness(t)
	const secret = "sk-corrupt-settings-secret"
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	settingsPath := filepath.Join(h.root, "settings.json")
	corruptSettings := []byte(`{"providers":[`)
	if err := os.WriteFile(settingsPath, corruptSettings, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := h.service.GetSettings(); err == nil {
		t.Fatal("GetSettings with corrupt settings succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeCorruptRecord)
		if strings.Contains(appErr.Message, secret) {
			t.Fatalf("settings error leaks key: %q", appErr.Message)
		}
	}
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: "https://example.com"}); err == nil {
		t.Fatal("SaveProviderConfig overwrote corrupt settings")
	} else {
		assertAppError(t, err, domain.CodeCorruptRecord)
	}
	if got, err := os.ReadFile(settingsPath); err != nil || string(got) != string(corruptSettings) {
		t.Fatalf("corrupt settings file changed: %q, %v", got, err)
	}
	stored, found, err := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible))
	if err != nil || !found || stored != secret {
		t.Fatalf("secure key lost after corrupt settings: %q found=%v err=%v", stored, found, err)
	}

	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession with corrupt settings: %v", err)
	}
	if created.Session.ID == "" || created.Readiness.Code != domain.ReadinessModelMissing {
		t.Fatalf("created session with corrupt settings = %+v", created)
	}
	updated, err := h.service.ChangeSessionModel(created.Session.ID, domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"})
	if err != nil {
		t.Fatalf("ChangeSessionModel with corrupt settings: %v", err)
	}
	if !updated.Readiness.Ready {
		t.Fatalf("session override readiness with corrupt settings = %+v", updated.Readiness)
	}
	if strings.Contains(mustJSON(t, updated), secret) {
		t.Fatal("snapshot with corrupt settings leaks API key")
	}
}

func TestServiceErrorsMarshalAsStructuredJSON(t *testing.T) {
	h := newHarness(t)
	if _, err := h.service.GetSessionSnapshot("sess_missing"); err == nil {
		t.Fatal("missing snapshot succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeNotFound)
		var decoded map[string]string
		if err := json.Unmarshal([]byte(mustJSON(t, appErr)), &decoded); err != nil {
			t.Fatalf("AppError JSON invalid: %v", err)
		}
		if decoded["code"] != domain.CodeNotFound || strings.TrimSpace(decoded["message"]) == "" {
			t.Fatalf("marshaled AppError = %v", decoded)
		}
	}
}
