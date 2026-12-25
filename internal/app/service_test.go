package app_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/app"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform/platformtest"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

type recordingEmitter struct {
	mu     sync.Mutex
	events []domain.SessionEvent
	notify chan struct{}
}

func newRecordingEmitter() *recordingEmitter {
	return &recordingEmitter{notify: make(chan struct{}, 1)}
}

func (r *recordingEmitter) Emit(name string, data ...any) bool {
	if name != domain.SessionEventName {
		return false
	}
	r.mu.Lock()
	for _, item := range data {
		if event, ok := item.(domain.SessionEvent); ok {
			r.events = append(r.events, event)
		}
	}
	notify := r.notify
	r.mu.Unlock()
	if notify != nil {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	return false
}

func (r *recordingEmitter) snapshot() []domain.SessionEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func (r *recordingEmitter) waitForEvent(t *testing.T, predicate func(domain.SessionEvent) bool) domain.SessionEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		for _, event := range r.snapshot() {
			if predicate(event) {
				return event
			}
		}
		select {
		case <-r.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for event; events=%+v", r.snapshot())
		}
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type harness struct {
	root    string
	fake    *platformtest.Fake
	emitter *recordingEmitter
	clock   *fakeClock
	service *app.Service
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	h := &harness{
		root:    root,
		fake:    platformtest.New(root),
		emitter: newRecordingEmitter(),
		clock:   newFakeClock(),
	}
	h.service = h.newService()
	return h
}

func (h *harness) newService() *app.Service {
	svc, err := app.NewService(h.fake, app.WithEmitter(h.emitter), app.WithClock(h.clock.Now))
	if err != nil {
		panic(err)
	}
	return svc
}

func (h *harness) restart() *app.Service {
	h.emitter = newRecordingEmitter()
	h.service = h.newService()
	return h.service
}

func (h *harness) sessionPath(id string) string {
	return filepath.Join(h.root, "sessions", id+".json")
}

func (h *harness) readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func assertAppError(t *testing.T, err error, code string) *domain.AppError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected AppError %q, got nil", code)
	}
	appErr, ok := errors.AsType[*domain.AppError](err)
	if !ok {
		t.Fatalf("error %v (%T) is not *domain.AppError", err, err)
	}
	if appErr.Code != code {
		t.Fatalf("error code = %q, want %q (message: %s)", appErr.Code, code, appErr.Message)
	}
	if strings.TrimSpace(appErr.Message) == "" {
		t.Fatalf("AppError %q has empty message", code)
	}
	return appErr
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(raw)
}

func TestServiceCreateListSnapshotAndPersistenceAcrossRestart(t *testing.T) {
	h := newHarness(t)

	initialList, err := h.service.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if initialList == nil || len(initialList) != 0 {
		t.Fatalf("initial list = %#v, want empty non-nil", initialList)
	}

	teach, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession teach: %v", err)
	}
	if teach.Session.ID == "" {
		t.Fatal("created session id is empty")
	}
	if teach.Session.Title != "New Teaching Session" {
		t.Fatalf("teach title = %q", teach.Session.Title)
	}
	if teach.Session.Kind != domain.KindTeach {
		t.Fatalf("teach kind = %q", teach.Session.Kind)
	}
	if teach.Session.MessageCount != 0 || teach.Session.Phase != "probe" {
		t.Fatalf("teach summary = %+v", teach.Session)
	}
	if teach.Revision != 0 {
		t.Fatalf("new session revision = %d, want 0", teach.Revision)
	}
	if teach.Transcript == nil || len(teach.Transcript) != 0 {
		t.Fatalf("transcript = %#v, want empty non-nil", teach.Transcript)
	}
	if teach.PendingQuestions == nil || len(teach.PendingQuestions) != 0 {
		t.Fatalf("pendingQuestions = %#v, want empty non-nil", teach.PendingQuestions)
	}
	if teach.Attachments == nil || len(teach.Attachments) != 0 {
		t.Fatalf("attachments = %#v, want empty non-nil", teach.Attachments)
	}
	if teach.Readiness.Ready || teach.Readiness.Code != domain.ReadinessModelMissing {
		t.Fatalf("readiness = %+v", teach.Readiness)
	}
	if !strings.Contains(strings.ToLower(teach.Readiness.Message), "model") {
		t.Fatalf("readiness message not actionable: %q", teach.Readiness.Message)
	}
	if teach.CanRetry || teach.NextPracticeAvailable || teach.Plan != nil || teach.Practice != nil || teach.ActiveTurn != nil {
		t.Fatalf("unexpected non-empty snapshot fields: %+v", teach)
	}
	createdAt := domain.ParseTimestamp(teach.Session.CreatedAt)
	if createdAt.IsZero() {
		t.Fatalf("createdAt %q is not valid ISO", teach.Session.CreatedAt)
	}
	if teach.Session.CreatedAt != teach.Session.UpdatedAt {
		t.Fatalf("created/updated mismatch: %q vs %q", teach.Session.CreatedAt, teach.Session.UpdatedAt)
	}
	snapshotJSON := mustJSON(t, teach)
	if strings.Contains(snapshotJSON, `"transcript":null`) || strings.Contains(snapshotJSON, `"attachments":null`) || strings.Contains(snapshotJSON, `"pendingQuestions":null`) {
		t.Fatalf("snapshot contains null arrays: %s", snapshotJSON)
	}

	recordRaw := h.readFile(t, h.sessionPath(teach.Session.ID))
	var recordOnDisk map[string]any
	if err := json.Unmarshal([]byte(recordRaw), &recordOnDisk); err != nil {
		t.Fatalf("session file invalid JSON: %v", err)
	}
	if recordOnDisk["version"] != float64(domain.CURRENT_CHAT_VERSION) {
		t.Fatalf("session file version = %v", recordOnDisk["version"])
	}
	if recordOnDisk["kind"] != domain.KindTeach || recordOnDisk["title"] != "New Teaching Session" {
		t.Fatalf("session file metadata = %s", recordRaw)
	}
	if _, ok := recordOnDisk["messages"].([]any); !ok {
		t.Fatalf("session messages not an array: %s", recordRaw)
	}

	h.clock.Advance(time.Minute)
	practice, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession practice: %v", err)
	}
	if practice.Session.Title != "New Practice Session" || practice.Session.Kind != domain.KindPractice {
		t.Fatalf("practice session = %+v", practice.Session)
	}

	list, err := h.service.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list length = %d, want 2", len(list))
	}
	if list[0].ID != practice.Session.ID || list[1].ID != teach.Session.ID {
		t.Fatalf("list order = [%s, %s], want newest first", list[0].ID, list[1].ID)
	}

	// Invalid kind is rejected without creating a record.
	if _, err := h.service.CreateSession("lecture"); err == nil {
		t.Fatal("CreateSession invalid kind succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	listAfterInvalid, err := h.service.ListSessions()
	if err != nil || len(listAfterInvalid) != 2 {
		t.Fatalf("invalid create changed list: %v, %v", listAfterInvalid, err)
	}

	// Persistence across a new service instance backed by the same storage root.
	restarted := h.restart()
	reloaded, err := restarted.ListSessions()
	if err != nil {
		t.Fatalf("restarted ListSessions: %v", err)
	}
	if len(reloaded) != 2 || reloaded[0].ID != practice.Session.ID || reloaded[1].Title != "New Teaching Session" {
		t.Fatalf("reloaded list = %+v", reloaded)
	}
	reloadedTeach, err := restarted.GetSessionSnapshot(teach.Session.ID)
	if err != nil {
		t.Fatalf("restarted GetSessionSnapshot: %v", err)
	}
	if reloadedTeach.Session.Title != "New Teaching Session" || reloadedTeach.Session.CreatedAt != teach.Session.CreatedAt {
		t.Fatalf("reloaded snapshot = %+v", reloadedTeach)
	}
	if reloadedTeach.Revision != 0 {
		t.Fatalf("new process revision = %d, want 0", reloadedTeach.Revision)
	}

	// Missing and corrupt records are isolated errors.
	if _, err := restarted.GetSessionSnapshot("sess_missing"); err == nil {
		t.Fatal("missing snapshot succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if err := os.WriteFile(filepath.Join(h.root, "sessions", "sess_corrupt.json"), []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.GetSessionSnapshot("sess_corrupt"); err == nil {
		t.Fatal("corrupt snapshot succeeded")
	} else {
		assertAppError(t, err, domain.CodeCorruptRecord)
	}
	if _, err := restarted.GetSessionSnapshot(teach.Session.ID); err != nil {
		t.Fatalf("valid session affected by corrupt sibling: %v", err)
	}
	if _, err := restarted.GetSessionSnapshot("../escape"); err == nil {
		t.Fatal("traversal session id succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
}

func TestServiceRenameDeleteAndEvents(t *testing.T) {
	h := newHarness(t)
	a, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession a: %v", err)
	}
	b, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession b: %v", err)
	}
	if events := h.emitter.snapshot(); len(events) != 0 {
		t.Fatalf("create emitted events: %+v", events)
	}

	h.clock.Advance(2 * time.Second)
	if err := h.service.RenameSession(a.Session.ID, "  Linear Algebra  "); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	snapshot, err := h.service.GetSessionSnapshot(a.Session.ID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot: %v", err)
	}
	if snapshot.Session.Title != "Linear Algebra" {
		t.Fatalf("renamed title = %q", snapshot.Session.Title)
	}
	if snapshot.Session.UpdatedAt == a.Session.UpdatedAt {
		t.Fatalf("rename did not update updatedAt: %q", snapshot.Session.UpdatedAt)
	}
	if snapshot.Revision != 1 {
		t.Fatalf("revision after rename = %d, want 1", snapshot.Revision)
	}
	events := h.emitter.snapshot()
	if len(events) != 1 {
		t.Fatalf("events after rename = %+v", events)
	}
	if ev := events[0]; ev.SessionID != a.Session.ID || ev.Revision != 1 || ev.Type != domain.EventStateChanged || ev.TurnID != "" || ev.Text != "" || ev.Status != "" || ev.Error != nil {
		t.Fatalf("rename event = %+v", ev)
	}

	h.clock.Advance(time.Second)
	if err := h.service.RenameSession(a.Session.ID, "Linear Algebra II"); err != nil {
		t.Fatalf("second RenameSession: %v", err)
	}
	if err := h.service.RenameSession(b.Session.ID, "Practice Problems"); err != nil {
		t.Fatalf("rename other session: %v", err)
	}
	events = h.emitter.snapshot()
	if len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	if events[1].SessionID != a.Session.ID || events[1].Revision != 2 || events[2].SessionID != b.Session.ID || events[2].Revision != 1 {
		t.Fatalf("revision progression = %+v", events)
	}
	snapshotA, _ := h.service.GetSessionSnapshot(a.Session.ID)
	if snapshotA.Session.Title != "Linear Algebra II" || snapshotA.Revision != 2 {
		t.Fatalf("snapshot A = %+v", snapshotA)
	}

	// Empty titles and missing sessions are rejected without emitting.
	before := len(h.emitter.snapshot())
	if err := h.service.RenameSession(a.Session.ID, "   "); err == nil {
		t.Fatal("empty rename succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if err := h.service.RenameSession("sess_missing", "Title"); err == nil {
		t.Fatal("rename missing succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if after := len(h.emitter.snapshot()); after != before {
		t.Fatalf("failed rename emitted events: %d -> %d", before, after)
	}

	// Rename survives restart.
	restarted := h.restart()
	persisted, err := restarted.GetSessionSnapshot(a.Session.ID)
	if err != nil || persisted.Session.Title != "Linear Algebra II" {
		t.Fatalf("persisted snapshot = %+v, %v", persisted, err)
	}

	// Delete removes only that session.
	if err := restarted.DeleteSession(a.Session.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := restarted.GetSessionSnapshot(a.Session.ID); err == nil {
		t.Fatal("deleted session still loads")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if _, err := restarted.GetSessionSnapshot(b.Session.ID); err != nil {
		t.Fatalf("other session affected by delete: %v", err)
	}
	if err := restarted.DeleteSession(a.Session.ID); err == nil {
		t.Fatal("second delete succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if err := restarted.DeleteSession("sess_missing"); err == nil {
		t.Fatal("delete missing succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
}

func TestServiceChangeSessionModelAndSessionReadiness(t *testing.T) {
	h := newHarness(t)
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	id := created.Session.ID

	if _, err := h.service.ChangeSessionModel(id, domain.ModelRef{Provider: "bogus", ModelID: "m"}); err == nil {
		t.Fatal("unsupported provider accepted")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := h.service.ChangeSessionModel(id, domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: "  "}); err == nil {
		t.Fatal("empty model id accepted")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := h.service.ChangeSessionModel("sess_missing", domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: "claude"}); err == nil {
		t.Fatal("missing session model change succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if len(h.emitter.snapshot()) != 0 {
		t.Fatalf("failed model changes emitted events: %+v", h.emitter.snapshot())
	}

	h.clock.Advance(time.Minute)
	updated, err := h.service.ChangeSessionModel(id, domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "  gpt-4o  "})
	if err != nil {
		t.Fatalf("ChangeSessionModel: %v", err)
	}
	if updated.Readiness.Ready || updated.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("readiness without key = %+v", updated.Readiness)
	}
	if updated.Readiness.Provider != domain.ProviderOpenAICompatible || updated.Readiness.ModelID != "gpt-4o" {
		t.Fatalf("readiness model coordinates = %+v", updated.Readiness)
	}
	if !strings.Contains(updated.Readiness.Message, "API key") || !strings.Contains(updated.Readiness.Message, "OpenAI-compatible") {
		t.Fatalf("readiness message not actionable: %q", updated.Readiness.Message)
	}
	if updated.Revision != 1 {
		t.Fatalf("model change revision = %d, want 1", updated.Revision)
	}
	events := h.emitter.snapshot()
	if len(events) != 1 || events[0].SessionID != id || events[0].Revision != 1 || events[0].Type != domain.EventStateChanged {
		t.Fatalf("model change events = %+v", events)
	}
	if updated.Session.UpdatedAt == created.Session.UpdatedAt {
		t.Fatalf("model change did not update updatedAt")
	}

	recordRaw := h.readFile(t, h.sessionPath(id))
	var onDisk map[string]any
	if err := json.Unmarshal([]byte(recordRaw), &onDisk); err != nil {
		t.Fatal(err)
	}
	model := onDisk["settings"].(map[string]any)["model"].(map[string]any)
	if model["provider"] != domain.ProviderOpenAICompatible || model["id"] != "gpt-4o" {
		t.Fatalf("persisted settings.model = %v", model)
	}
	if _, ok := model["modelId"]; ok {
		t.Fatalf("persisted settings.model must use id: %v", model)
	}

	// API key for the overridden provider makes only that provider ready.
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, "sk-openai-test-secret"); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	ready, err := h.service.GetSessionSnapshot(id)
	if err != nil {
		t.Fatalf("GetSessionSnapshot: %v", err)
	}
	if !ready.Readiness.Ready || ready.Readiness.Code != "" || ready.Readiness.Message != "" {
		t.Fatalf("readiness after key = %+v", ready.Readiness)
	}
	if ready.Readiness.Provider != domain.ProviderOpenAICompatible || ready.Readiness.ModelID != "gpt-4o" {
		t.Fatalf("ready coordinates = %+v", ready.Readiness)
	}
	if ready.Revision != 1 {
		t.Fatalf("settings save changed session revision to %d", ready.Revision)
	}

	// Default model applies to new sessions until overridden per session.
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: "claude-sonnet"}); err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	fresh, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession fresh: %v", err)
	}
	if fresh.Readiness.Code != domain.ReadinessAPIKeyMissing || fresh.Readiness.Provider != domain.ProviderAnthropic {
		t.Fatalf("fresh session readiness = %+v", fresh.Readiness)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderAnthropic, "sk-ant-test-secret"); err != nil {
		t.Fatalf("SaveAPIKey anthropic: %v", err)
	}
	fresh, err = h.service.GetSessionSnapshot(fresh.Session.ID)
	if err != nil || !fresh.Readiness.Ready {
		t.Fatalf("fresh session after anthropic key = %+v, %v", fresh.Readiness, err)
	}
	overridden, err := h.service.GetSessionSnapshot(id)
	if err != nil || !overridden.Readiness.Ready || overridden.Readiness.Provider != domain.ProviderOpenAICompatible {
		t.Fatalf("overridden session should still use openai-compatible: %+v, %v", overridden.Readiness, err)
	}

	// Switching the session model persists across restart.
	h.restart()
	reloaded, err := h.service.GetSessionSnapshot(id)
	if err != nil || reloaded.Readiness.Provider != domain.ProviderOpenAICompatible || reloaded.Readiness.ModelID != "gpt-4o" || !reloaded.Readiness.Ready {
		t.Fatalf("reloaded session readiness = %+v, %v", reloaded.Readiness, err)
	}
}

func TestServiceSettingsProviderConfigAndReadinessCodes(t *testing.T) {
	h := newHarness(t)
	view, err := h.service.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if len(view.Providers) != 2 {
		t.Fatalf("providers = %+v, want 2", view.Providers)
	}
	if view.Providers[0].Provider != domain.ProviderOpenAICompatible || view.Providers[1].Provider != domain.ProviderAnthropic {
		t.Fatalf("provider order = %+v", view.Providers)
	}
	if view.Providers[0].Label != "OpenAI-compatible" || view.Providers[1].Label != "Anthropic" {
		t.Fatalf("provider labels = %+v", view.Providers)
	}
	if view.Providers[0].BaseURL != "" || view.Providers[0].DefaultBaseURL != "https://api.openai.com/v1" {
		t.Fatalf("openai config view = %+v", view.Providers[0])
	}
	if view.Providers[1].BaseURL != "" || view.Providers[1].DefaultBaseURL != "https://api.anthropic.com" {
		t.Fatalf("anthropic config view = %+v", view.Providers[1])
	}
	for _, p := range view.Providers {
		if p.HasAPIKey || p.MaskedAPIKey != "" {
			t.Fatalf("provider %s unexpectedly has a key: %+v", p.Provider, p)
		}
	}
	if view.DefaultModel != nil || view.Readiness.Ready || view.Readiness.Code != domain.ReadinessModelMissing {
		t.Fatalf("initial settings readiness = %+v, default=%+v", view.Readiness, view.DefaultModel)
	}

	// Provider config validation and normalization.
	for _, req := range []domain.ProviderConfigInput{
		{Provider: "bogus", BaseURL: "https://example.com"},
		{Provider: domain.ProviderOpenAICompatible, BaseURL: "ftp://example.com"},
		{Provider: domain.ProviderOpenAICompatible, BaseURL: "https://user:pass@example.com/v1"},
		{Provider: domain.ProviderAnthropic, BaseURL: "https://example.com/v1?x=1"},
		{Provider: domain.ProviderAnthropic, BaseURL: "https://example.com/v1#frag"},
	} {
		if _, err := h.service.SaveProviderConfig(req); err == nil {
			t.Fatalf("SaveProviderConfig(%+v) succeeded", req)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	view, err = h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderOpenAICompatible,
		BaseURL:  "  https://gateway.example.com/v1/  ",
	})
	if err != nil {
		t.Fatalf("SaveProviderConfig valid: %v", err)
	}
	if view.Providers[0].BaseURL != "https://gateway.example.com/v1" {
		t.Fatalf("normalized base URL = %q", view.Providers[0].BaseURL)
	}
	view, err = h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderAnthropic,
		BaseURL:  "",
	})
	if err != nil {
		t.Fatalf("SaveProviderConfig empty: %v", err)
	}
	if view.Providers[1].BaseURL != "" || view.Providers[0].BaseURL != "https://gateway.example.com/v1" {
		t.Fatalf("saved providers = %+v", view.Providers)
	}
	var settingsOnDisk map[string]any
	if err := json.Unmarshal([]byte(h.readFile(t, filepath.Join(h.root, "settings.json"))), &settingsOnDisk); err != nil {
		t.Fatalf("settings.json invalid: %v", err)
	}
	providersSaved := settingsOnDisk["providers"].([]any)
	if len(providersSaved) != 2 || providersSaved[0].(map[string]any)["baseUrl"] != "https://gateway.example.com/v1" {
		t.Fatalf("settings.json providers = %v", providersSaved)
	}
	if _, ok := settingsOnDisk["defaultModel"]; ok {
		t.Fatalf("defaultModel unexpectedly present: %v", settingsOnDisk)
	}
	if strings.Contains(h.readFile(t, filepath.Join(h.root, "settings.json")), "apiKey") {
		t.Fatal("settings.json contains apiKey field")
	}

	// Default model validation and persistence.
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: "bogus", ModelID: "m"}); err == nil {
		t.Fatal("SetDefaultModel bogus provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: ""}); err == nil {
		t.Fatal("SetDefaultModel empty model succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	view, err = h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"})
	if err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	if view.DefaultModel == nil || view.DefaultModel.Provider != domain.ProviderOpenAICompatible || view.DefaultModel.ModelID != "gpt-4o" {
		t.Fatalf("default model = %+v", view.DefaultModel)
	}
	if view.Readiness.Ready || view.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("readiness after default model = %+v", view.Readiness)
	}
	if !strings.Contains(view.Readiness.Message, "API key") {
		t.Fatalf("api key missing message = %q", view.Readiness.Message)
	}

	// Restart preserves default model and provider config.
	restarted := h.restart()
	persisted, err := restarted.GetSettings()
	if err != nil {
		t.Fatalf("restarted GetSettings: %v", err)
	}
	if persisted.DefaultModel == nil || persisted.DefaultModel.ModelID != "gpt-4o" {
		t.Fatalf("persisted default model = %+v", persisted.DefaultModel)
	}
	if persisted.Providers[0].BaseURL != "https://gateway.example.com/v1" {
		t.Fatalf("persisted base URL = %+v", persisted.Providers[0])
	}

	// Readiness codes for provider_missing and base_url_invalid from a persisted
	// (hand-edited) settings file.
	settingsPath := filepath.Join(h.root, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"providers":[],"defaultModel":{"provider":"unknown","modelId":"m"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	view, err = restarted.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings provider_missing: %v", err)
	}
	if view.Readiness.Code != domain.ReadinessProviderMissing || !strings.Contains(strings.ToLower(view.Readiness.Message), "provider") {
		t.Fatalf("provider_missing readiness = %+v", view.Readiness)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"providers":[{"provider":"openai-compatible","baseUrl":"ftp://bad"}],"defaultModel":{"provider":"openai-compatible","modelId":"gpt-4o"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	view, err = restarted.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings base_url_invalid: %v", err)
	}
	if view.Readiness.Code != domain.ReadinessBaseURLInvalid || !strings.Contains(strings.ToLower(view.Readiness.Message), "base url") {
		t.Fatalf("base_url_invalid readiness = %+v", view.Readiness)
	}
	if _, err := restarted.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: ""}); err != nil {
		t.Fatalf("fixing base URL: %v", err)
	}
	view, err = restarted.GetSettings()
	if err != nil || view.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("readiness after fixing base URL = %+v, %v", view.Readiness, err)
	}
	view, err = restarted.SaveAPIKey(domain.ProviderOpenAICompatible, "sk-openai-ready-key")
	if err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	if !view.Readiness.Ready || view.Readiness.Code != "" || view.Readiness.Message != "" {
		t.Fatalf("ready settings = %+v", view.Readiness)
	}
	if view.Providers[0].BaseURL != "" {
		t.Fatalf("blank base URL not preserved: %+v", view.Providers[0])
	}
}

func TestServiceAPIKeysAreSecureAndMasked(t *testing.T) {
	h := newHarness(t)
	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"}); err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}

	const secret = "sk-test-secret-1234567890"
	if _, err := h.service.SaveAPIKey("bogus", secret); err == nil {
		t.Fatal("unknown provider key save succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	for _, empty := range []string{"", "   \n\t"} {
		if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, empty); err == nil {
			t.Fatalf("empty key %q accepted", empty)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	if _, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); found {
		t.Fatal("invalid key save stored a secret")
	}

	view, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, "  "+secret+"  ")
	if err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	providerView := view.Providers[0]
	if !providerView.HasAPIKey {
		t.Fatalf("saved key not reported present: %+v", providerView)
	}
	if providerView.MaskedAPIKey == "" || providerView.MaskedAPIKey == secret || strings.Contains(providerView.MaskedAPIKey, secret) {
		t.Fatalf("masked key reveals secret: %q", providerView.MaskedAPIKey)
	}
	if !view.Readiness.Ready {
		t.Fatalf("readiness after saving key = %+v", view.Readiness)
	}
	stored, found, err := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible))
	if err != nil || !found || stored != secret {
		t.Fatalf("secure storage value = %q, %v, %v", stored, found, err)
	}

	// The plaintext key never reaches JSON files, snapshots or events.
	settingsRaw := h.readFile(t, filepath.Join(h.root, "settings.json"))
	sessionRaw := h.readFile(t, h.sessionPath(created.Session.ID))
	snapshot, err := h.service.GetSessionSnapshot(created.Session.ID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot: %v", err)
	}
	snapshotRaw := mustJSON(t, snapshot)
	eventsRaw := mustJSON(t, h.emitter.snapshot())
	for name, content := range map[string]string{
		"settings.json": settingsRaw,
		"session file":  sessionRaw,
		"snapshot":      snapshotRaw,
		"events":        eventsRaw,
	} {
		if strings.Contains(content, secret) || strings.Contains(content, "1234567890") {
			t.Fatalf("%s leaks the API key: %s", name, content)
		}
	}
	entries, err := os.ReadDir(filepath.Join(h.root, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(h.readFile(t, filepath.Join(h.root, "sessions", entry.Name())), secret) {
			t.Fatalf("session file %s leaks the API key", entry.Name())
		}
	}

	// Replacing the key updates the stored value and the masked hint.
	const replacement = "sk-second-secret-different-9876"
	view, err = h.service.SaveAPIKey(domain.ProviderOpenAICompatible, replacement)
	if err != nil {
		t.Fatalf("replace key: %v", err)
	}
	if view.Providers[0].MaskedAPIKey == providerView.MaskedAPIKey || strings.Contains(view.Providers[0].MaskedAPIKey, replacement) {
		t.Fatalf("replacement mask = %q", view.Providers[0].MaskedAPIKey)
	}
	if stored, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); !found || stored != replacement {
		t.Fatalf("replaced stored key = %q, found=%v", stored, found)
	}

	// Delete removes secure storage and readiness reflects it.
	view, err = h.service.DeleteAPIKey(domain.ProviderOpenAICompatible)
	if err != nil {
		t.Fatalf("DeleteAPIKey: %v", err)
	}
	if view.Providers[0].HasAPIKey || view.Providers[0].MaskedAPIKey != "" {
		t.Fatalf("key still reported after delete: %+v", view.Providers[0])
	}
	if view.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("readiness after delete = %+v", view.Readiness)
	}
	if _, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); found {
		t.Fatal("key still present in secure storage")
	}
	if _, err := h.service.DeleteAPIKey(domain.ProviderOpenAICompatible); err != nil {
		t.Fatalf("deleting missing key failed: %v", err)
	}
	if _, err := h.service.DeleteAPIKey("bogus"); err == nil {
		t.Fatal("delete unknown provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}

	// Secure-storage errors are reported safely without the secret.
	h.fake.SecureErr = errors.New("keystore unavailable")
	_, err = h.service.SaveAPIKey(domain.ProviderAnthropic, "sk-anthropic-very-secret")
	if err == nil {
		t.Fatal("SaveAPIKey with secure error succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeStorageError)
		if strings.Contains(appErr.Message, "sk-anthropic-very-secret") {
			t.Fatalf("error leaks key: %q", appErr.Message)
		}
	}
	if _, err := h.service.GetSettings(); err == nil {
		t.Fatal("GetSettings with secure error succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeStorageError)
		if strings.Contains(appErr.Message, "keystore") {
			t.Fatalf("settings error leaks platform error detail: %q", appErr.Message)
		}
	}
}

func TestServiceSnapshotShellAndAttachments(t *testing.T) {
	h := newHarness(t)
	record := &domain.ChatRecord{
		ID:        "sess_shell",
		Title:     "Attachments",
		CreatedAt: "2026-12-25T10:00:00.000Z",
		UpdatedAt: "2026-12-25T10:05:00.000Z",
		Messages:  []domain.LhMessage{{ID: "m1", Role: domain.RoleUser, Content: json.RawMessage(`"hi"`)}},
		Kind:      domain.KindTeach,
		Tree:      &domain.PlanTree{Nodes: []domain.PlanNode{{ID: "n1", Title: "Step"}}, Edges: []domain.PlanEdge{}, Version: 1},
		Attachments: []domain.Attachment{
			{ID: "att_1", DisplayName: "notes.md", RelPath: "notes.md", Kind: domain.AttachmentKindMarkdown, Readable: true, Bytes: 10, Preview: "hello"},
			{ID: "att_2", DisplayName: "figure.bin", RelPath: "figure.bin", Kind: domain.AttachmentKindOther, Readable: false, Bytes: 4},
		},
	}
	st := store.NewSessionStore(h.root)
	if err := st.Save(record); err != nil {
		t.Fatalf("seed record: %v", err)
	}

	attachments, err := h.service.ListAttachments(record.ID)
	if err != nil {
		t.Fatalf("ListAttachments: %v", err)
	}
	if len(attachments) != 2 || attachments[0].ID != "att_1" || attachments[1].Readable {
		t.Fatalf("attachments = %+v", attachments)
	}
	snapshot, err := h.service.GetSessionSnapshot(record.ID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot: %v", err)
	}
	if snapshot.Session.MessageCount != 1 || snapshot.Session.Title != "Attachments" || snapshot.Session.Kind != domain.KindTeach {
		t.Fatalf("shell session summary = %+v", snapshot.Session)
	}
	if len(snapshot.Attachments) != 2 || snapshot.Attachments[0].DisplayName != "notes.md" {
		t.Fatalf("snapshot attachments = %+v", snapshot.Attachments)
	}
	if snapshot.Plan == nil || len(snapshot.Plan.Nodes) != 1 || snapshot.Plan.Nodes[0].ID != "n1" {
		t.Fatalf("snapshot plan = %+v", snapshot.Plan)
	}
	if snapshot.Transcript == nil || len(snapshot.Transcript) != 2 {
		t.Fatalf("projected transcript = %#v, want learner message and plan entry", snapshot.Transcript)
	}
	if snapshot.Transcript[0].Kind != "learner_message" || snapshot.Transcript[0].Text != "hi" {
		t.Fatalf("learner transcript entry = %+v", snapshot.Transcript[0])
	}
	if snapshot.Transcript[1].Kind != "plan" || snapshot.Transcript[1].Plan == nil {
		t.Fatalf("plan transcript entry = %+v", snapshot.Transcript[1])
	}
	if snapshot.PendingQuestions == nil || len(snapshot.PendingQuestions) != 0 {
		t.Fatalf("shell pending questions = %#v", snapshot.PendingQuestions)
	}

	empty, err := h.service.ListAttachments(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Mutating the returned slice must not modify persisted state.
	empty = append(empty[:0:0], empty...)
	if len(empty) != 2 {
		t.Fatalf("copied attachments len = %d", len(empty))
	}
	if _, err := h.service.ListAttachments("sess_missing"); err == nil {
		t.Fatal("ListAttachments missing succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}

	// A record without attachments returns an empty non-nil list.
	plain, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	plainAttachments, err := h.service.ListAttachments(plain.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plainAttachments == nil || len(plainAttachments) != 0 {
		t.Fatalf("plain attachments = %#v", plainAttachments)
	}
}
