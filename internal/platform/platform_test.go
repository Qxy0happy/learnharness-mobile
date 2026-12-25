package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostSecureStoragePersistsPrivately(t *testing.T) {
	root := t.TempDir()
	host := NewHostAt(root)
	if got := host.StorageRoot(); got != root {
		t.Fatalf("StorageRoot() = %q, want %q", got, root)
	}
	if err := host.StartForeground("LearnHarness", "Working"); err != nil {
		t.Fatalf("StartForeground: %v", err)
	}
	if err := host.StopForeground(); err != nil {
		t.Fatalf("StopForeground: %v", err)
	}
	if paths, err := host.PickFiles(t.Context()); err != nil || len(paths) != 0 {
		t.Fatalf("PickFiles = %v, %v; want empty, nil", paths, err)
	}

	if err := host.SecureSet("provider:anthropic:api-key", "sk-ant-secret"); err != nil {
		t.Fatalf("SecureSet: %v", err)
	}
	value, found, err := host.SecureGet("provider:anthropic:api-key")
	if err != nil || !found || value != "sk-ant-secret" {
		t.Fatalf("SecureGet = %q, %v, %v", value, found, err)
	}
	value, found, err = host.SecureGet("provider:openai-compatible:api-key")
	if err != nil || found || value != "" {
		t.Fatalf("SecureGet missing = %q, %v, %v", value, false, err)
	}

	// Empty stored values are valid and distinguishable from missing keys.
	if err := host.SecureSet("empty", ""); err != nil {
		t.Fatalf("SecureSet empty: %v", err)
	}
	if value, found, err := host.SecureGet("empty"); err != nil || !found || value != "" {
		t.Fatalf("SecureGet empty = %q, %v, %v", value, found, err)
	}
	if err := host.SecureSet("", "x"); err == nil {
		t.Fatal("SecureSet with empty key succeeded")
	}

	securePath := filepath.Join(root, "secure.dat")
	info, err := os.Stat(securePath)
	if err != nil {
		t.Fatalf("stat secure file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secure file mode = %o, want 600", perm)
	}
	if info, err := os.Stat(securePath); err != nil || info.Size() == 0 {
		t.Fatalf("secure file stat: %v, size=%d", err, info.Size())
	}

	// Reopening the host reads persisted secrets.
	reopened := NewHostAt(root)
	if value, found, err := reopened.SecureGet("provider:anthropic:api-key"); err != nil || !found || value != "sk-ant-secret" {
		t.Fatalf("reopened SecureGet = %q, %v, %v", value, found, err)
	}
	if err := reopened.SecureDelete("provider:anthropic:api-key"); err != nil {
		t.Fatalf("SecureDelete: %v", err)
	}
	if _, found, err := reopened.SecureGet("provider:anthropic:api-key"); err != nil || found {
		t.Fatalf("after delete SecureGet found=%v err=%v", found, err)
	}
	if err := reopened.SecureDelete("provider:anthropic:api-key"); err != nil {
		t.Fatalf("deleting missing key failed: %v", err)
	}

	// A corrupt secure file is never silently overwritten.
	if err := os.WriteFile(securePath, []byte(`{"broken":`), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := NewHostAt(root)
	if _, _, err := broken.SecureGet("provider:anthropic:api-key"); err == nil {
		t.Fatal("SecureGet on corrupt secure file succeeded")
	}
	if err := broken.SecureSet("provider:anthropic:api-key", "new"); err == nil {
		t.Fatal("SecureSet on corrupt secure file succeeded")
	}
	after, _ := os.ReadFile(securePath)
	if string(after) != `{"broken":` {
		t.Fatalf("corrupt secure file was modified: %s", after)
	}
}

func TestHostDefaultRootIsUsable(t *testing.T) {
	// Avoid touching the real user config directory in tests.
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	host := NewHost()
	if host.StorageRoot() == "" {
		t.Fatal("default StorageRoot is empty")
	}
	if !filepath.IsAbs(host.StorageRoot()) {
		t.Fatalf("default StorageRoot %q is not absolute", host.StorageRoot())
	}
	if err := host.SecureSet("k", "v"); err != nil {
		t.Fatalf("SecureSet: %v", err)
	}
	if value, found, err := host.SecureGet("k"); err != nil || !found || value != "v" {
		t.Fatalf("SecureGet = %q, %v, %v", value, found, err)
	}
}
