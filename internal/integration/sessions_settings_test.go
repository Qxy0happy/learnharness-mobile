package integration_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestIntegrationSessionsLifecyclePersistenceCorruptionAndVersioning(t *testing.T) {
	h := newHarness(t)

	initial, err := h.service.ListSessions()
	if err != nil || initial == nil || len(initial) != 0 {
		t.Fatalf("initial ListSessions = %#v, %v; want empty non-nil", initial, err)
	}
	if _, err := h.service.CreateSession("lecture"); err == nil {
		t.Fatal("CreateSession invalid kind succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}

	teach, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession teach: %v", err)
	}
	if teach.Session.Title != "New Teaching Session" || teach.Session.Kind != domain.KindTeach || teach.Session.Phase != "probe" {
		t.Fatalf("teach session = %+v", teach.Session)
	}
	if teach.Revision != 0 || teach.Transcript == nil || teach.PendingQuestions == nil || teach.Attachments == nil {
		t.Fatalf("teach snapshot shells = %+v", teach)
	}
	rawTeach := h.readFile(t, h.sessionPath(teach.Session.ID))
	var onDisk map[string]any
	if err := json.Unmarshal([]byte(rawTeach), &onDisk); err != nil {
		t.Fatalf("teach record invalid JSON: %v", err)
	}
	if onDisk["version"] != float64(domain.CURRENT_CHAT_VERSION) {
		t.Fatalf("persisted version = %v, want %d", onDisk["version"], domain.CURRENT_CHAT_VERSION)
	}
	if onDisk["title"] != "New Teaching Session" || onDisk["kind"] != domain.KindTeach {
		t.Fatalf("persisted metadata = %s", rawTeach)
	}

	h.clock.Advance(time.Minute)
	practice, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession practice: %v", err)
	}
	if practice.Session.Title != "New Practice Session" || practice.Session.Kind != domain.KindPractice || practice.Session.Phase != "practice" {
		t.Fatalf("practice session = %+v", practice.Session)
	}

	h.clock.Advance(time.Second)

	list, err := h.service.ListSessions()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListSessions = %#v, %v", list, err)
	}
	if list[0].ID != practice.Session.ID || list[1].ID != teach.Session.ID {
		t.Fatalf("list order = [%s %s], want practice newest first", list[0].ID, list[1].ID)
	}

	// Rename trims, persists, updates recency and emits exactly one revisioned event.
	beforeRenameEvents := len(h.emitter.snapshot())
	if err := h.service.RenameSession(practice.Session.ID, "  Problem Set  "); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	renameEvents := h.emitter.snapshot()[beforeRenameEvents:]
	if len(renameEvents) != 1 || renameEvents[0].SessionID != practice.Session.ID ||
		renameEvents[0].Type != domain.EventStateChanged || renameEvents[0].Revision != 1 {
		t.Fatalf("rename events = %+v", renameEvents)
	}
	renamed, err := h.service.GetSessionSnapshot(practice.Session.ID)
	if err != nil || renamed.Session.Title != "Problem Set" || renamed.Session.UpdatedAt == practice.Session.UpdatedAt || renamed.Revision != 1 {
		t.Fatalf("renamed snapshot = %+v, %v", renamed, err)
	}
	if err := h.service.RenameSession(practice.Session.ID, "   "); err == nil {
		t.Fatal("empty rename succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if err := h.service.RenameSession("sess_missing", "Title"); err == nil {
		t.Fatal("missing rename succeeded")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if got := len(h.emitter.snapshot()); got != beforeRenameEvents+1 {
		t.Fatalf("failed renames emitted events: %d -> %d", beforeRenameEvents, got)
	}

	// Default model vs per-session override and readiness.
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-default"}); err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	teachReady, err := h.service.GetSessionSnapshot(teach.Session.ID)
	if err != nil || teachReady.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("teach readiness before key = %+v, %v", teachReady.Readiness, err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, "sk-openai-default-key"); err != nil {
		t.Fatalf("SaveAPIKey openai: %v", err)
	}
	teachReady, err = h.service.GetSessionSnapshot(teach.Session.ID)
	if err != nil || !teachReady.Readiness.Ready || teachReady.Readiness.Provider != domain.ProviderOpenAICompatible || teachReady.Readiness.ModelID != "gpt-default" {
		t.Fatalf("teach default readiness = %+v, %v", teachReady.Readiness, err)
	}

	override, err := h.service.ChangeSessionModel(teach.Session.ID, domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: "  claude-override  "})
	if err != nil {
		t.Fatalf("ChangeSessionModel: %v", err)
	}
	if override.Readiness.Code != domain.ReadinessAPIKeyMissing || override.Readiness.Provider != domain.ProviderAnthropic || override.Readiness.ModelID != "claude-override" {
		t.Fatalf("override readiness = %+v", override.Readiness)
	}
	var teachDisk map[string]any
	if err := json.Unmarshal([]byte(h.readFile(t, h.sessionPath(teach.Session.ID))), &teachDisk); err != nil {
		t.Fatal(err)
	}
	savedModel := teachDisk["settings"].(map[string]any)["model"].(map[string]any)
	if savedModel["provider"] != domain.ProviderAnthropic || savedModel["id"] != "claude-override" {
		t.Fatalf("persisted session model = %+v", savedModel)
	}
	if _, has := savedModel["modelId"]; has {
		t.Fatalf("persisted session model uses modelId key: %+v", savedModel)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderAnthropic, "sk-ant-override-key"); err != nil {
		t.Fatalf("SaveAPIKey anthropic: %v", err)
	}
	override, err = h.service.GetSessionSnapshot(teach.Session.ID)
	if err != nil || !override.Readiness.Ready || override.Readiness.Provider != domain.ProviderAnthropic {
		t.Fatalf("override ready = %+v, %v", override.Readiness, err)
	}
	h.clock.Advance(time.Second)
	fresh, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession fresh: %v", err)
	}
	if !fresh.Readiness.Ready || fresh.Readiness.Provider != domain.ProviderOpenAICompatible || fresh.Readiness.ModelID != "gpt-default" {
		t.Fatalf("fresh default readiness = %+v", fresh.Readiness)
	}

	// Restart on the same temp root: titles, ordering, models and keys survive.
	restarted := h.restart()
	reloaded, err := restarted.ListSessions()
	if err != nil || len(reloaded) != 3 {
		t.Fatalf("reloaded ListSessions = %#v, %v", reloaded, err)
	}
	byID := map[string]domain.SessionSummary{}
	for _, summary := range reloaded {
		byID[summary.ID] = summary
	}
	if byID[practice.Session.ID].Title != "Problem Set" || byID[teach.Session.ID].Title != "New Teaching Session" {
		t.Fatalf("reloaded titles = %+v", reloaded)
	}
	if reloaded[0].ID != fresh.Session.ID {
		t.Fatalf("reloaded newest first = %s, want %s", reloaded[0].ID, fresh.Session.ID)
	}
	restartedTeach, err := restarted.GetSessionSnapshot(teach.Session.ID)
	if err != nil || restartedTeach.Revision != 0 || !restartedTeach.Readiness.Ready || restartedTeach.Readiness.Provider != domain.ProviderAnthropic {
		t.Fatalf("restarted teach = %+v, %v", restartedTeach, err)
	}
	restartedFresh, err := restarted.GetSessionSnapshot(fresh.Session.ID)
	if err != nil || restartedFresh.Readiness.Provider != domain.ProviderOpenAICompatible {
		t.Fatalf("restarted fresh = %+v, %v", restartedFresh, err)
	}

	// Corrupt and newer-version records are isolated, surfaced in the list and
	// never overwritten.
	sessionsDir := filepath.Join(h.root, "sessions")
	corruptPath := filepath.Join(sessionsDir, "sess_corrupt.json")
	corruptRaw := `{"id":`
	writeTestFile(t, corruptPath, corruptRaw)
	futurePath := filepath.Join(sessionsDir, "sess_future.json")
	futureRaw := `{"id":"sess_future","version":99,"title":"Future","createdAt":"2026-12-25T10:00:00.000Z","updatedAt":"2026-12-25T10:00:00.000Z"}`
	writeTestFile(t, futurePath, futureRaw)

	listed, err := restarted.ListSessions()
	if err != nil || len(listed) != 5 {
		t.Fatalf("ListSessions with corrupt = %#v, %v", listed, err)
	}
	listedByID := map[string]domain.SessionSummary{}
	for _, summary := range listed {
		listedByID[summary.ID] = summary
	}
	if listedByID["sess_corrupt"].Error == nil || listedByID["sess_corrupt"].Error.Code != domain.CodeCorruptRecord {
		t.Fatalf("corrupt list entry = %+v", listedByID["sess_corrupt"])
	}
	if listedByID["sess_future"].Error == nil || listedByID["sess_future"].Error.Code != domain.CodeUnsupportedVersion {
		t.Fatalf("future list entry = %+v", listedByID["sess_future"])
	}
	for _, readableID := range []string{teach.Session.ID, practice.Session.ID, fresh.Session.ID} {
		if summary, ok := listedByID[readableID]; !ok || summary.Error != nil {
			t.Fatalf("readable summary %s = %+v", readableID, summary)
		}
	}

	for _, tc := range []struct {
		id   string
		code string
	}{
		{id: "sess_corrupt", code: domain.CodeCorruptRecord},
		{id: "sess_future", code: domain.CodeUnsupportedVersion},
	} {
		if _, err := restarted.GetSessionSnapshot(tc.id); err == nil {
			t.Fatalf("GetSessionSnapshot(%s) succeeded", tc.id)
		} else {
			assertAppError(t, err, tc.code)
		}
		if err := restarted.RenameSession(tc.id, "Changed"); err == nil {
			t.Fatalf("RenameSession(%s) succeeded", tc.id)
		} else {
			assertAppError(t, err, tc.code)
		}
		if _, err := restarted.ChangeSessionModel(tc.id, domain.ModelRef{Provider: domain.ProviderAnthropic, ModelID: "claude"}); err == nil {
			t.Fatalf("ChangeSessionModel(%s) succeeded", tc.id)
		} else {
			assertAppError(t, err, tc.code)
		}
	}
	if got := h.readFile(t, corruptPath); got != corruptRaw {
		t.Fatalf("corrupt record overwritten: %q", got)
	}
	if got := h.readFile(t, futurePath); got != futureRaw {
		t.Fatalf("future record overwritten: %q", got)
	}
	if _, err := restarted.GetSessionSnapshot(teach.Session.ID); err != nil {
		t.Fatalf("valid session affected by corrupt sibling: %v", err)
	}

	// Deleting removes only the target; corrupt rows can still be cleared.
	if err := restarted.DeleteSession(practice.Session.ID); err != nil {
		t.Fatalf("DeleteSession practice: %v", err)
	}
	if _, err := restarted.GetSessionSnapshot(practice.Session.ID); err == nil {
		t.Fatal("deleted session still loads")
	} else {
		assertAppError(t, err, domain.CodeNotFound)
	}
	if err := restarted.DeleteSession("sess_corrupt"); err != nil {
		t.Fatalf("DeleteSession corrupt: %v", err)
	}
	if _, err := os.Stat(corruptPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt file still exists: %v", err)
	}
	if err := restarted.DeleteSession("../escape"); err == nil {
		t.Fatal("traversal delete succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if _, err := restarted.GetSessionSnapshot(teach.Session.ID); err != nil {
		t.Fatalf("other session affected by delete: %v", err)
	}
}

func TestIntegrationSettingsKeysReadinessAndModelFetch(t *testing.T) {
	h := newHarness(t)
	const secret = "sk-integration-secret-1234567890"
	const secret2 = "sk-integration-replacement-5566778899"

	view, err := h.service.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings initial: %v", err)
	}
	if len(view.Providers) != 2 || view.Providers[0].Provider != domain.ProviderOpenAICompatible || view.Providers[1].Provider != domain.ProviderAnthropic {
		t.Fatalf("provider order = %+v", view.Providers)
	}
	if view.Providers[0].Label != "OpenAI-compatible" || view.Providers[1].Label != "Anthropic" {
		t.Fatalf("provider labels = %+v", view.Providers)
	}
	if view.Providers[0].BaseURL != "" || view.Providers[0].DefaultBaseURL != "https://api.openai.com/v1" ||
		view.Providers[1].BaseURL != "" || view.Providers[1].DefaultBaseURL != "https://api.anthropic.com" {
		t.Fatalf("default providers = %+v", view.Providers)
	}
	if view.DefaultModel != nil || view.Readiness.Ready || view.Readiness.Code != domain.ReadinessModelMissing {
		t.Fatalf("initial readiness = %+v default=%+v", view.Readiness, view.DefaultModel)
	}
	settingsPath := filepath.Join(h.root, "settings.json")

	// Invalid provider configs are rejected before any file is written.
	for _, req := range []domain.ProviderConfigInput{
		{Provider: "bogus", BaseURL: "https://example.com"},
		{Provider: domain.ProviderOpenAICompatible, BaseURL: "ftp://example.com"},
		{Provider: domain.ProviderOpenAICompatible, BaseURL: "https://user:pass@example.com/v1"},
		{Provider: domain.ProviderAnthropic, BaseURL: "https://example.com/v1?x=1"},
		{Provider: domain.ProviderAnthropic, BaseURL: "https://example.com/v1#frag"},
		{Provider: domain.ProviderAnthropic, BaseURL: "https://example.com/with space"},
	} {
		if _, err := h.service.SaveProviderConfig(req); err == nil {
			t.Fatalf("SaveProviderConfig(%+v) succeeded", req)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	if _, err := os.Stat(settingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid provider configs wrote settings.json: %v", err)
	}

	// Blank base URL means the provider default; overrides normalize trailing slashes.
	view, err = h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderOpenAICompatible,
		BaseURL:  "",
	})
	if err != nil {
		t.Fatalf("SaveProviderConfig blank: %v", err)
	}
	if view.Providers[0].BaseURL != "" || view.Providers[0].DefaultBaseURL != "https://api.openai.com/v1" {
		t.Fatalf("blank base URL view = %+v", view.Providers[0])
	}
	view, err = h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderOpenAICompatible,
		BaseURL:  "  https://gateway.example.com/v1/  ",
	})
	if err != nil {
		t.Fatalf("SaveProviderConfig override: %v", err)
	}
	if view.Providers[0].BaseURL != "https://gateway.example.com/v1" || view.Providers[1].BaseURL != "" {
		t.Fatalf("normalized base URLs = %+v", view.Providers)
	}
	settingsRaw := h.readFile(t, settingsPath)
	var settingsDisk map[string]any
	if err := json.Unmarshal([]byte(settingsRaw), &settingsDisk); err != nil {
		t.Fatal(err)
	}
	providersSaved := settingsDisk["providers"].([]any)
	if len(providersSaved) != 2 || providersSaved[0].(map[string]any)["baseUrl"] != "https://gateway.example.com/v1" {
		t.Fatalf("settings.json providers = %+v", providersSaved)
	}
	if strings.Contains(settingsRaw, "apiKey") {
		t.Fatalf("settings.json contains apiKey field: %s", settingsRaw)
	}

	// Default model validation and readiness.
	for _, model := range []domain.ModelRef{
		{Provider: "bogus", ModelID: "m"},
		{Provider: domain.ProviderAnthropic, ModelID: "   "},
	} {
		if _, err := h.service.SetDefaultModel(model); err == nil {
			t.Fatalf("SetDefaultModel(%+v) succeeded", model)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	view, err = h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"})
	if err != nil {
		t.Fatalf("SetDefaultModel: %v", err)
	}
	if view.Readiness.Code != domain.ReadinessAPIKeyMissing || !strings.Contains(view.Readiness.Message, "API key") {
		t.Fatalf("readiness without key = %+v", view.Readiness)
	}

	created, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.Session.ID
	if created.Readiness.Code != domain.ReadinessAPIKeyMissing || !strings.Contains(created.Readiness.Message, "API key") {
		t.Fatalf("session readiness without key = %+v", created.Readiness)
	}

	// Key readiness matrix blocks turns without saving messages or starting FGS.
	startBlocked := func(code string, wantMessage string) {
		t.Helper()
		current, err := h.service.GetSessionSnapshot(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		beforeMessages := current.Session.MessageCount
		beforeStarts := h.fake.ForegroundStarts
		beforeRequests := h.provider.requestCount()
		if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Blocked turn"}); err == nil {
			t.Fatalf("StartTurn succeeded while %s", code)
		} else {
			appErr := assertAppError(t, err, domain.CodeNotReady)
			if wantMessage != "" && !strings.Contains(strings.ToLower(appErr.Message), wantMessage) {
				t.Fatalf("not_ready message = %q, want %q", appErr.Message, wantMessage)
			}
		}
		after, err := h.service.GetSessionSnapshot(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Session.MessageCount != beforeMessages {
			t.Fatalf("blocked StartTurn saved messages: %d -> %d", beforeMessages, after.Session.MessageCount)
		}
		if h.fake.ForegroundStarts != beforeStarts {
			t.Fatalf("blocked StartTurn started foreground service")
		}
		if h.provider.requestCount() != beforeRequests {
			t.Fatalf("blocked StartTurn reached provider")
		}
	}
	startBlocked("api_key_missing", "api key")

	// API key validation, masking, secure storage only, replacement and deletion.
	if _, err := h.service.SaveAPIKey("bogus", secret); err == nil {
		t.Fatal("SaveAPIKey unknown provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	for _, empty := range []string{"", "   \n\t"} {
		if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, empty); err == nil {
			t.Fatalf("SaveAPIKey(%q) succeeded", empty)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	if _, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); found {
		t.Fatal("invalid key save stored a secret")
	}

	view, err = h.service.SaveAPIKey(domain.ProviderOpenAICompatible, "  "+secret+"  ")
	if err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	masked := view.Providers[0].MaskedAPIKey
	if !view.Providers[0].HasAPIKey || masked == "" || masked == secret || strings.Contains(masked, secret) {
		t.Fatalf("masked key = %q, view=%+v", masked, view.Providers[0])
	}
	if !view.Readiness.Ready || view.Readiness.Code != "" || view.Readiness.Message != "" {
		t.Fatalf("readiness after key = %+v", view.Readiness)
	}
	stored, found, err := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible))
	if err != nil || !found || stored != secret {
		t.Fatalf("secure storage = %q found=%v err=%v", stored, found, err)
	}

	// Key never reaches settings/session JSON, snapshots or events; the
	// provider request uses the saved key against the configured effective URL.
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderOpenAICompatible,
		BaseURL:  h.provider.openAIBaseURL(),
	}); err != nil {
		t.Fatalf("SaveProviderConfig fake endpoint: %v", err)
	}
	if h.provider.requestCount() != 0 {
		t.Fatalf("saving settings performed a provider request")
	}
	h.provider.push(scriptedResponse{Text: "Hello from the fake provider."})
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Say hello"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	final := waitIdle(t, h, sessionID)
	if settled.TurnID == "" || final.Session.MessageCount != 2 {
		t.Fatalf("turn settled = %+v final=%+v", settled, final)
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground counts = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("provider requests = %+v", reqs)
	}
	if got := reqs[0].header("Authorization"); got != "Bearer "+secret {
		t.Fatalf("provider Authorization = %q", got)
	}
	checkNoSecret := func(label string) {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(h.root, "sessions", "*.json"))
		files = append(files, settingsPath)
		for _, file := range files {
			if content, err := os.ReadFile(file); err == nil && strings.Contains(string(content), secret) {
				t.Fatalf("%s leaks API key: %s", file, label)
			}
		}
		current, err := h.service.GetSessionSnapshot(sessionID)
		if err == nil && strings.Contains(mustJSON(t, current), secret) {
			t.Fatalf("snapshot leaks API key (%s)", label)
		}
		if strings.Contains(mustJSON(t, h.emitter.snapshot()), secret) {
			t.Fatalf("events leak API key (%s)", label)
		}
	}
	checkNoSecret("success")

	// Provider failure redacts the key from persisted errors, snapshots and events.
	h.provider.push(scriptedResponse{Status: http.StatusUnauthorized, Body: `{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`})
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: sessionID, Text: "Trigger failure"}); err != nil {
		t.Fatalf("StartTurn second: %v", err)
	}
	failed := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventTurnSettled && event.Status == "failed"
	})
	if failed.Error == nil || failed.Error.Code != domain.CodeProviderError {
		t.Fatalf("failed settled = %+v", failed)
	}
	if strings.Contains(mustJSON(t, failed), secret) {
		t.Fatalf("failed event leaked API key: %s", mustJSON(t, failed))
	}
	afterFailure := waitIdle(t, h, sessionID)
	if !afterFailure.CanRetry {
		t.Fatalf("after failure CanRetry = false: %+v", afterFailure)
	}
	checkNoSecret("failure")
	if strings.Contains(h.readFile(t, h.sessionPath(sessionID)), secret) {
		t.Fatal("session file leaks API key after failure")
	}

	// Replace and delete the key.
	view, err = h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret2)
	if err != nil {
		t.Fatalf("replace API key: %v", err)
	}
	if view.Providers[0].MaskedAPIKey == masked || strings.Contains(view.Providers[0].MaskedAPIKey, secret2) {
		t.Fatalf("replacement mask = %q", view.Providers[0].MaskedAPIKey)
	}
	if stored, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); !found || stored != secret2 {
		t.Fatalf("replaced key = %q found=%v", stored, found)
	}
	view, err = h.service.DeleteAPIKey(domain.ProviderOpenAICompatible)
	if err != nil {
		t.Fatalf("DeleteAPIKey: %v", err)
	}
	if view.Providers[0].HasAPIKey || view.Providers[0].MaskedAPIKey != "" || view.Readiness.Code != domain.ReadinessAPIKeyMissing {
		t.Fatalf("after delete view = %+v readiness=%+v", view.Providers[0], view.Readiness)
	}
	if _, found, _ := h.fake.SecureGet(domain.ProviderAPIKeyKey(domain.ProviderOpenAICompatible)); found {
		t.Fatal("deleted key still in secure storage")
	}
	if _, err := h.service.DeleteAPIKey(domain.ProviderOpenAICompatible); err != nil {
		t.Fatalf("deleting absent key failed: %v", err)
	}
	if _, err := h.service.DeleteAPIKey("bogus"); err == nil {
		t.Fatal("delete unknown provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	startBlocked("api_key_deleted", "api key")

	// Secure-storage failures are safe and never include the secret.
	h.fake.SecureErr = errors.New("keystore unavailable")
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err == nil {
		t.Fatal("SaveAPIKey with secure error succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeStorageError)
		if strings.Contains(appErr.Message, secret) || strings.Contains(appErr.Message, "keystore") {
			t.Fatalf("safe storage error = %q", appErr.Message)
		}
	}
	if _, err := h.service.GetSettings(); err == nil {
		t.Fatal("GetSettings with secure error succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeStorageError)
		if strings.Contains(appErr.Message, "keystore") {
			t.Fatalf("GetSettings leaked platform error: %q", appErr.Message)
		}
	}
	h.fake.SecureErr = nil
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret); err != nil {
		t.Fatalf("SaveAPIKey restore: %v", err)
	}

	// base_url_invalid readiness from a persisted (hand-edited) invalid URL.
	writeTestFile(t, settingsPath, `{"providers":[{"provider":"openai-compatible","baseUrl":"ftp://bad"},{"provider":"anthropic","baseUrl":""}],"defaultModel":{"provider":"openai-compatible","modelId":"gpt-4o"}}`)
	view, err = h.service.GetSettings()
	if err != nil || view.Readiness.Code != domain.ReadinessBaseURLInvalid || !strings.Contains(strings.ToLower(view.Readiness.Message), "base url") {
		t.Fatalf("base_url_invalid readiness = %+v, %v", view.Readiness, err)
	}
	blockedSnapshot, err := h.service.GetSessionSnapshot(sessionID)
	if err != nil || blockedSnapshot.Readiness.Code != domain.ReadinessBaseURLInvalid {
		t.Fatalf("session base_url_invalid readiness = %+v, %v", blockedSnapshot.Readiness, err)
	}
	startBlocked("base_url_invalid", "base url")

	// provider_missing readiness from a persisted unknown provider.
	writeTestFile(t, settingsPath, `{"providers":[],"defaultModel":{"provider":"unknown","modelId":"m"}}`)
	view, err = h.service.GetSettings()
	if err != nil || view.Readiness.Code != domain.ReadinessProviderMissing || !strings.Contains(strings.ToLower(view.Readiness.Message), "provider") {
		t.Fatalf("provider_missing readiness = %+v, %v", view.Readiness, err)
	}
	if _, err := h.service.CreateSession(domain.KindTeach); err != nil {
		t.Fatalf("CreateSession with provider_missing settings: %v", err)
	}
	startBlocked("provider_missing", "provider")

	// Restore a valid provider config and default model for FetchModels.
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: h.provider.openAIBaseURL()}); err != nil {
		t.Fatalf("SaveProviderConfig restore: %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "gpt-4o"}); err != nil {
		t.Fatalf("SetDefaultModel restore: %v", err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, secret2); err != nil {
		t.Fatalf("SaveAPIKey restore: %v", err)
	}

	// FetchModels success, auth failure, server failure and invalid stored URL.
	h.provider.setModels(http.StatusOK, `{"data":[{"id":"z-model","name":"Zed"},{"id":"a-model"}]}`)
	models, err := h.service.FetchModels(domain.ProviderOpenAICompatible)
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if !slices.Equal(models, []domain.ModelInfo{{ID: "a-model", Name: "a-model"}, {ID: "z-model", Name: "Zed"}}) {
		t.Fatalf("models = %+v", models)
	}
	modelReqs := h.provider.requestsSnapshot()
	lastModelReq := modelReqs[len(modelReqs)-1]
	if lastModelReq.Method != http.MethodGet || lastModelReq.Path != "/v1/models" || lastModelReq.header("Authorization") != "Bearer "+secret2 {
		t.Fatalf("model list request = %+v", lastModelReq)
	}
	if _, err := h.service.FetchModels("bogus"); err == nil {
		t.Fatal("FetchModels unknown provider succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}

	h.provider.setModels(http.StatusUnauthorized, `{"error":{"message":"Invalid API key `+secret2+`"}}`)
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels 401 succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodePermissionDenied)
		if strings.Contains(appErr.Message, secret2) || !strings.Contains(strings.ToLower(appErr.Message), "api key") {
			t.Fatalf("401 fetch error = %q", appErr.Message)
		}
	}
	h.provider.setModels(http.StatusInternalServerError, `{"error":{"message":"upstream exploded"}}`)
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels 500 succeeded")
	} else {
		appErr := assertAppError(t, err, domain.CodeProviderError)
		if !strings.Contains(appErr.Message, "upstream exploded") || strings.Contains(appErr.Message, secret2) {
			t.Fatalf("500 fetch error = %q", appErr.Message)
		}
	}

	// Model-list failure never blocks saving a model manually or starting a turn.
	view, err = h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "manual-model"})
	if err != nil || !view.Readiness.Ready || view.DefaultModel == nil || view.DefaultModel.ModelID != "manual-model" {
		t.Fatalf("manual default model after fetch failure = %+v, %v", view, err)
	}
	beforeRequests := h.provider.requestCount()
	h.provider.push(scriptedResponse{Text: "Manual model answered."})
	freshSession, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession manual: %v", err)
	}
	if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: freshSession.Session.ID, Text: "Hello manual model"}); err != nil {
		t.Fatalf("StartTurn manual model: %v", err)
	}
	h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == freshSession.Session.ID && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	finalManual := waitIdle(t, h, freshSession.Session.ID)
	if len(findTranscriptKind(finalManual, "assistant_text")) == 0 {
		t.Fatalf("manual model turn transcript = %+v", finalManual.Transcript)
	}
	manualReqs := h.provider.requestsSnapshot()
	if len(manualReqs) != beforeRequests+1 {
		t.Fatalf("manual model requests = %d, want %d", len(manualReqs), beforeRequests+1)
	}
	if model, _ := manualReqs[len(manualReqs)-1].Parsed["model"].(string); model != "manual-model" {
		t.Fatalf("manual model request model = %q", model)
	}

	// A stored invalid base URL fails FetchModels without a network request.
	writeTestFile(t, settingsPath, `{"providers":[{"provider":"openai-compatible","baseUrl":"ftp://bad"}],"defaultModel":{"provider":"openai-compatible","modelId":"gpt-4o"}}`)
	requestsBeforeInvalid := h.provider.requestCount()
	if _, err := h.service.FetchModels(domain.ProviderOpenAICompatible); err == nil {
		t.Fatal("FetchModels invalid base URL succeeded")
	} else {
		assertAppError(t, err, domain.CodeInvalidInput)
	}
	if h.provider.requestCount() != requestsBeforeInvalid {
		t.Fatalf("invalid base URL FetchModels performed a network request")
	}

	// Restore a valid persisted configuration and verify restart persistence.
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{Provider: domain.ProviderOpenAICompatible, BaseURL: h.provider.openAIBaseURL()}); err != nil {
		t.Fatalf("SaveProviderConfig final restore: %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "manual-model"}); err != nil {
		t.Fatalf("SetDefaultModel final restore: %v", err)
	}
	restarted := h.restart()
	persisted, err := restarted.GetSettings()
	if err != nil {
		t.Fatalf("restarted GetSettings: %v", err)
	}
	if persisted.DefaultModel == nil || persisted.DefaultModel.ModelID != "manual-model" || !persisted.Readiness.Ready {
		t.Fatalf("restarted default model = %+v readiness=%+v", persisted.DefaultModel, persisted.Readiness)
	}
}
