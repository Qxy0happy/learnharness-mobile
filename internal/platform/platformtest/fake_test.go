package platformtest

import (
	"errors"
	"slices"
	"testing"
)

func TestFakePlatformRecordsCallsAndBehaves(t *testing.T) {
	root := t.TempDir()
	fake := New(root)
	if fake.StorageRoot() != root {
		t.Fatalf("StorageRoot() = %q", fake.StorageRoot())
	}
	if err := fake.SecureSet("k", "v"); err != nil {
		t.Fatalf("SecureSet: %v", err)
	}
	if value, found, err := fake.SecureGet("k"); err != nil || !found || value != "v" {
		t.Fatalf("SecureGet = %q,%v,%v", value, found, err)
	}
	if _, found, err := fake.SecureGet("missing"); err != nil || found {
		t.Fatalf("SecureGet missing = %v,%v", found, err)
	}
	if err := fake.SecureDelete("k"); err != nil {
		t.Fatalf("SecureDelete: %v", err)
	}
	if _, found, _ := fake.SecureGet("k"); found {
		t.Fatal("value still present after delete")
	}
	if err := fake.SecureSet("", "v"); err == nil {
		t.Fatal("empty key accepted")
	}

	if err := fake.StartForeground("T", "B"); err != nil {
		t.Fatalf("StartForeground: %v", err)
	}
	if err := fake.StopForeground(); err != nil {
		t.Fatalf("StopForeground: %v", err)
	}
	if fake.ForegroundStarts != 1 || fake.ForegroundStops != 1 || fake.LastForegroundTitle != "T" || fake.LastForegroundText != "B" {
		t.Fatalf("foreground tracking = %+v", fake)
	}

	fake.Files = []string{"/cache/a.txt", "/cache/b.zip"}
	paths, err := fake.PickFiles(t.Context())
	if err != nil || !slices.Equal(paths, fake.Files) {
		t.Fatalf("PickFiles = %v, %v", paths, err)
	}
	if fake.PickCalls != 1 {
		t.Fatalf("PickCalls = %d", fake.PickCalls)
	}
	fake.Files = nil
	paths, err = fake.PickFiles(t.Context())
	if err != nil || len(paths) != 0 {
		t.Fatalf("PickFiles cancel = %v, %v; want empty,nil", paths, err)
	}
	fake.PickErr = errors.New("picker failed")
	if _, err := fake.PickFiles(t.Context()); err == nil {
		t.Fatal("PickErr not returned")
	}
	fake.SecureErr = errors.New("keystore unavailable")
	if err := fake.SecureSet("k", "v"); err == nil {
		t.Fatal("SecureErr not returned")
	}
}
