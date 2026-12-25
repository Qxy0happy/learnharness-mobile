//go:build !android

package platform

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/Qxy0happy/learnharness-mobile/internal/atomicfile"
)

type Host struct {
	root string

	mu      sync.Mutex
	secrets map[string]string
	loaded  bool
	loadErr error
}

// NewHost creates the host platform using the default config directory.
func NewHost() *Host {
	return NewHostAt(defaultHostRoot())
}

// NewHostAt creates the host platform rooted at root (used by tests and tools).
func NewHostAt(root string) *Host {
	if root == "" {
		root = defaultHostRoot()
	}
	return &Host{root: root}
}

func defaultHostRoot() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "LearnHarness")
	}
	return filepath.Join(os.TempDir(), "LearnHarness")
}

func (h *Host) StorageRoot() string {
	return h.root
}

func (h *Host) StartForeground(title, text string) error {
	return nil
}

func (h *Host) StopForeground() error {
	return nil
}

func (h *Host) securePath() string {
	return filepath.Join(h.root, "secure.dat")
}

func (h *Host) SecureSet(key, value string) error {
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.ensureLoadedLocked(); err != nil {
		return err
	}
	h.secrets[key] = value
	return h.saveLocked()
}

func (h *Host) SecureGet(key string) (string, bool, error) {
	if key == "" {
		return "", false, errors.New("secure storage: empty key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.ensureLoadedLocked(); err != nil {
		return "", false, err
	}
	value, found := h.secrets[key]
	return value, found, nil
}

func (h *Host) SecureDelete(key string) error {
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.ensureLoadedLocked(); err != nil {
		return err
	}
	if _, found := h.secrets[key]; !found {
		return nil
	}
	delete(h.secrets, key)
	return h.saveLocked()
}

func (h *Host) PickFiles(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (h *Host) ensureLoadedLocked() error {
	if h.loaded {
		return h.loadErr
	}
	h.loaded = true
	h.secrets = map[string]string{}
	raw, err := os.ReadFile(h.securePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		h.loadErr = errors.New("secure storage: could not read stored secrets")
		return h.loadErr
	}
	decoded := map[string]string{}
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&decoded); err != nil || decoded == nil {
		h.secrets = nil
		h.loadErr = errors.New("secure storage: stored secrets are unreadable")
		return h.loadErr
	}
	h.secrets = decoded
	return nil
}

func (h *Host) saveLocked() error {
	if h.secrets == nil {
		return errors.New("secure storage: stored secrets are unreadable")
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(h.secrets); err != nil {
		return errors.New("secure storage: could not encode secrets")
	}
	if err := atomicfile.Write(h.securePath(), buf.Bytes(), 0o600); err != nil {
		return errors.New("secure storage: could not write secrets")
	}
	return nil
}
