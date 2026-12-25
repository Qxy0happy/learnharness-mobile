package spike

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "spike-state.json")

	empty, err := LoadState(path)
	if err != nil {
		t.Fatalf("LoadState missing: %v", err)
	}
	if empty.Counter != 0 || empty.Note != "" {
		t.Fatalf("empty state = %#v", empty)
	}

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if err := SaveState(path, PersistedState{Counter: 3, Note: "hello"}, now); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	loaded, err := LoadState(path)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if loaded.Counter != 3 || loaded.Note != "hello" || loaded.UpdatedAt != "2026-12-25T12:00:00Z" {
		t.Fatalf("loaded = %#v", loaded)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state permissions = %o, want 600", info.Mode().Perm())
	}

	if err := SaveState(path, PersistedState{Counter: 4, Note: "updated"}, now.Add(time.Second)); err != nil {
		t.Fatalf("second SaveState: %v", err)
	}
	loaded, err = LoadState(path)
	if err != nil || loaded.Counter != 4 || loaded.Note != "updated" {
		t.Fatalf("second load = %#v, %v", loaded, err)
	}
}
