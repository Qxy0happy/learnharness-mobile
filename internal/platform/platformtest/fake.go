package platformtest

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// Fake is an in-memory Platform implementation for application-service tests.
type Fake struct {
	mu   sync.Mutex
	root string

	Files   []string
	PickErr error
	// PickFunc, when set, overrides Files/PickErr.
	PickFunc func(ctx context.Context) ([]string, error)

	PickCalls int

	ForegroundStarts    int
	ForegroundStops     int
	LastForegroundTitle string
	LastForegroundText  string

	SecureErr error

	secrets map[string]string
}

var _ interface {
	StorageRoot() string
	StartForeground(string, string) error
	StopForeground() error
	SecureSet(string, string) error
	SecureGet(string) (string, bool, error)
	SecureDelete(string) error
	PickFiles(context.Context) ([]string, error)
} = (*Fake)(nil)

// New creates a Fake rooted at root with empty secure storage.
func New(root string) *Fake {
	return &Fake{root: root, secrets: map[string]string{}}
}

func (f *Fake) StorageRoot() string {
	return f.root
}

func (f *Fake) StartForeground(title, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ForegroundStarts++
	f.LastForegroundTitle = title
	f.LastForegroundText = text
	return nil
}

func (f *Fake) StopForeground() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ForegroundStops++
	return nil
}

func (f *Fake) SecureSet(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SecureErr != nil {
		return f.SecureErr
	}
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	f.secrets[key] = value
	return nil
}

func (f *Fake) SecureGet(key string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SecureErr != nil {
		return "", false, f.SecureErr
	}
	if key == "" {
		return "", false, errors.New("secure storage: empty key")
	}
	value, found := f.secrets[key]
	return value, found, nil
}

func (f *Fake) SecureDelete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SecureErr != nil {
		return f.SecureErr
	}
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	delete(f.secrets, key)
	return nil
}

func (f *Fake) PickFiles(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	f.PickCalls++
	pickFunc := f.PickFunc
	files := slices.Clone(f.Files)
	pickErr := f.PickErr
	f.mu.Unlock()
	if pickFunc != nil {
		return pickFunc(ctx)
	}
	if pickErr != nil {
		return nil, pickErr
	}
	return files, nil
}
