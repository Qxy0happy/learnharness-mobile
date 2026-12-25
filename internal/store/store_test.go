package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestSessionStoreSaveLoadAndAtomicWrite(t *testing.T) {
	root := t.TempDir()
	st := NewSessionStore(root)
	if got, want := st.Dir(), filepath.Join(root, "sessions"); got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}

	record := &domain.ChatRecord{
		ID:        "sess_one",
		Title:     "New Teaching Session",
		CreatedAt: "2026-12-25T10:00:00.000Z",
		UpdatedAt: "2026-12-25T10:00:00.000Z",
		Messages:  []domain.LhMessage{{ID: "m1", Role: domain.RoleUser, Content: json.RawMessage(`"hello"`)}},
		Kind:      domain.KindTeach,
		Version:   1,
	}
	if err := st.Save(record); err != nil {
		t.Fatalf("Save: %v", err)
	}

	path, err := st.Path("sess_one")
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	if path != filepath.Join(root, "sessions", "sess_one.json") {
		t.Fatalf("Path = %q", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("saved file invalid JSON: %v", err)
	}
	if onDisk["version"] != float64(domain.CURRENT_CHAT_VERSION) {
		t.Fatalf("saved version = %v", onDisk["version"])
	}
	assertNoTempFiles(t, filepath.Dir(path))

	loaded, err := st.Load("sess_one")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ID != record.ID || loaded.Title != record.Title || loaded.Kind != domain.KindTeach {
		t.Fatalf("loaded metadata = %+v", loaded)
	}
	if loaded.Version != domain.CURRENT_CHAT_VERSION {
		t.Fatalf("loaded version = %d", loaded.Version)
	}
	if len(loaded.Messages) != 1 || loaded.Messages[0].Role != domain.RoleUser {
		t.Fatalf("loaded messages = %+v", loaded.Messages)
	}

	// A second save fully replaces the file atomically.
	loaded.Title = "Renamed"
	loaded.UpdatedAt = "2026-12-25T10:05:00.000Z"
	if err := st.Save(loaded); err != nil {
		t.Fatalf("second Save: %v", err)
	}
	again, err := st.Load("sess_one")
	if err != nil {
		t.Fatalf("Load after second save: %v", err)
	}
	if again.Title != "Renamed" || again.UpdatedAt != loaded.UpdatedAt {
		t.Fatalf("loaded after update = %+v", again)
	}
	assertNoTempFiles(t, filepath.Dir(path))
}

func TestSessionStoreVersionHandling(t *testing.T) {
	root := t.TempDir()
	st := NewSessionStore(root)
	if err := os.MkdirAll(st.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}

	// Absent version is read as v1.
	v1Path, _ := st.Path("sess_v1")
	if err := os.WriteFile(v1Path, []byte(`{"id":"sess_v1","title":"Old","createdAt":"2026-12-25T10:00:00.000Z","updatedAt":"2026-12-25T10:00:00.000Z","messages":[],"kind":"teach"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	v1, err := st.Load("sess_v1")
	if err != nil {
		t.Fatalf("Load v1: %v", err)
	}
	if v1.Version != domain.ChatVersionV1 {
		t.Fatalf("absent version = %d, want 1", v1.Version)
	}
	if err := st.Save(v1); err != nil {
		t.Fatalf("Save v1: %v", err)
	}
	raw, _ := os.ReadFile(v1Path)
	if !strings.Contains(string(raw), `"version":2`) {
		t.Fatalf("rewritten record not stamped version 2: %s", raw)
	}

	// Newer records are refused and left untouched.
	newerPath, _ := st.Path("sess_newer")
	newer := []byte(`{"id":"sess_newer","title":"Future","createdAt":"2026-12-25T10:00:00.000Z","updatedAt":"2026-12-25T10:00:00.000Z","messages":[],"version":3}`)
	if err := os.WriteFile(newerPath, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Load("sess_newer"); err == nil {
		t.Fatal("Load newer version succeeded, want unsupported_version")
	} else {
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr.Code != domain.CodeUnsupportedVersion {
			t.Fatalf("Load newer error = %v", err)
		}
	}
	after, _ := os.ReadFile(newerPath)
	if string(after) != string(newer) {
		t.Fatalf("newer record was modified: %s", after)
	}
}

func TestSessionStoreCorruptIsolationAndListOrder(t *testing.T) {
	root := t.TempDir()
	st := NewSessionStore(root)
	base := func(id, updated string) *domain.ChatRecord {
		return &domain.ChatRecord{
			ID:        id,
			Title:     id,
			CreatedAt: "2026-12-25T10:00:00.000Z",
			UpdatedAt: updated,
			Messages:  []domain.LhMessage{},
			Kind:      domain.KindTeach,
		}
	}
	for _, rec := range []*domain.ChatRecord{
		base("sess_old", "2026-12-25T10:00:00.000Z"),
		base("sess_new", "2026-12-25T12:00:00.000Z"),
		base("sess_mid", "2026-12-25T11:00:00.000Z"),
	} {
		if err := st.Save(rec); err != nil {
			t.Fatalf("Save %s: %v", rec.ID, err)
		}
	}
	if err := os.WriteFile(filepath.Join(st.Dir(), "sess_corrupt.json"), []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Dir(), "sess_future.json"), []byte(`{"id":"sess_future","title":"F","createdAt":"","updatedAt":"","messages":[],"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Temporary siblings and non-JSON files are ignored by List.
	if err := os.WriteFile(filepath.Join(st.Dir(), ".sess_old.json.tmp-1"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Load("sess_corrupt"); err == nil {
		t.Fatal("Load corrupt succeeded")
	} else {
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr.Code != domain.CodeCorruptRecord {
			t.Fatalf("corrupt error = %v", err)
		}
	}
	if _, err := st.Load("sess_old"); err != nil {
		t.Fatalf("valid session affected by corrupt sibling: %v", err)
	}

	list, err := st.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]string, 0, len(list))
	for _, rec := range list {
		ids = append(ids, rec.ID)
	}
	want := []string{"sess_new", "sess_mid", "sess_old"}
	if !slices.Equal(ids, want) {
		t.Fatalf("List order = %v, want %v", ids, want)
	}
}

func TestSessionStoreDeleteAndIDValidation(t *testing.T) {
	root := t.TempDir()
	st := NewSessionStore(root)
	rec := &domain.ChatRecord{
		ID:        "sess_del",
		Title:     "Delete me",
		CreatedAt: "2026-12-25T10:00:00.000Z",
		UpdatedAt: "2026-12-25T10:00:00.000Z",
		Messages:  []domain.LhMessage{},
	}
	if err := st.Save(rec); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := st.Delete("sess_del"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Load("sess_del"); err == nil {
		t.Fatal("Load after delete succeeded")
	} else {
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr.Code != domain.CodeNotFound {
			t.Fatalf("Load after delete error = %v", err)
		}
	}
	if err := st.Delete("sess_del"); err == nil {
		t.Fatal("second Delete succeeded")
	}

	for _, bad := range []string{"", "../escape", "a/b", "a\\b", ".hidden", "a..b"} {
		if _, err := st.Path(bad); err == nil {
			t.Fatalf("Path(%q) succeeded", bad)
		}
		if _, err := st.Load(bad); err == nil {
			t.Fatalf("Load(%q) succeeded", bad)
		}
	}
	// Ensure nothing was created outside sessions/.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "sessions" {
		t.Fatalf("unexpected root entries: %v", entries)
	}
}

func TestSessionStoreLoadErrors(t *testing.T) {
	st := NewSessionStore(t.TempDir())
	if _, err := st.Load("sess_missing"); err == nil {
		t.Fatal("Load missing succeeded")
	} else {
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr.Code != domain.CodeNotFound {
			t.Fatalf("missing error = %v", err)
		}
	}
	// An empty directory list is an empty slice, not an error.
	list, err := st.List()
	if err != nil {
		t.Fatalf("List missing dir: %v", err)
	}
	if list == nil || len(list) != 0 {
		t.Fatalf("List = %#v, want empty non-nil", list)
	}
}

func TestSettingsStoreRoundTripAndCorruption(t *testing.T) {
	root := t.TempDir()
	st := NewSettingsStore(root)
	if got, want := st.Path(), filepath.Join(root, "settings.json"); got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
	empty, err := st.Load()
	if err != nil {
		t.Fatalf("Load absent: %v", err)
	}
	if empty.DefaultModel != nil || len(empty.Providers) != 0 {
		t.Fatalf("absent settings = %+v", empty)
	}

	settings := domain.PersistedSettings{
		Providers: []domain.ProviderConfig{
			{Provider: domain.ProviderOpenAICompatible, BaseURL: "https://api.example.com/v1"},
			{Provider: domain.ProviderAnthropic, BaseURL: ""},
		},
		DefaultModel: &domain.ModelRef{Provider: domain.ProviderOpenAICompatible, ModelID: "m1"},
	}
	if err := st.Save(settings); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-") || strings.Contains(string(raw), "apiKey") {
		t.Fatalf("settings file contains secret-looking content: %s", raw)
	}
	assertNoTempFiles(t, root)
	loaded, err := st.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.DefaultModel == nil || loaded.DefaultModel.ModelID != "m1" || len(loaded.Providers) != 2 {
		t.Fatalf("loaded settings = %+v", loaded)
	}
	if loaded.Providers[0].BaseURL != "https://api.example.com/v1" {
		t.Fatalf("loaded providers = %+v", loaded.Providers)
	}

	if err := os.WriteFile(st.Path(), []byte(`{"providers":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Load(); err == nil {
		t.Fatal("Load corrupt settings succeeded")
	} else {
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr.Code != domain.CodeCorruptRecord {
			t.Fatalf("corrupt settings error = %v", err)
		}
	}
}

func TestSessionStoreUpdateSerializesConcurrentMutations(t *testing.T) {
	root := t.TempDir()
	st := NewSessionStore(root)
	ts := "2026-01-01T00:00:00.000Z"
	if err := st.Save(&domain.ChatRecord{
		ID:        "sess_concurrent",
		Title:     "Concurrent",
		CreatedAt: ts,
		UpdatedAt: ts,
		Messages:  []domain.LhMessage{},
	}); err != nil {
		t.Fatal(err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := st.Update("sess_concurrent", func(record *domain.ChatRecord) error {
				record.Messages = append(record.Messages, domain.LhMessage{
					ID:        fmt.Sprintf("m%d", i),
					Role:      domain.RoleUser,
					Content:   []byte(`"x"`),
					Timestamp: int64(i + 1),
				})
				return nil
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Update: %v", err)
	}
	got, err := st.Load("sess_concurrent")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != workers {
		t.Fatalf("concurrent Update lost mutations: got %d, want %d", len(got.Messages), workers)
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") {
			t.Fatalf("temporary file left behind: %s", entry.Name())
		}
	}
}
