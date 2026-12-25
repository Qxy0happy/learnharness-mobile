//go:build android

package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Android wraps the Wails Android host APIs and SAF file dialog.
type Android struct {
	mu  sync.RWMutex
	app *application.App
}

// NewAndroid creates the Android platform adapter. The Wails app pointer is
// attached after application.New.
func NewAndroid() *Android {
	return &Android{}
}

// SetApp attaches the Wails app used for dialogs and events.
func (a *Android) SetApp(app *application.App) {
	a.mu.Lock()
	a.app = app
	a.mu.Unlock()
}

func (a *Android) wailsApp() *application.App {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.app
}

func (a *Android) StorageRoot() string {
	if dir := application.Android.StoragePath(); dir != "" {
		return dir
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "LearnHarness")
	}
	return filepath.Join(os.TempDir(), "LearnHarness")
}

func (a *Android) StartForeground(title, text string) error {
	payload, err := json.Marshal(map[string]string{"title": title, "text": text})
	if err != nil {
		return errors.New("foreground service: could not encode notification")
	}
	application.Android.StartForegroundService(string(payload))
	return nil
}

func (a *Android) StopForeground() error {
	application.Android.StopForegroundService()
	return nil
}

func (a *Android) SecureSet(key, value string) error {
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	if err := application.Android.SecureSet(key, value); err != nil {
		return fmt.Errorf("secure storage: %w", err)
	}
	return nil
}

func (a *Android) SecureGet(key string) (string, bool, error) {
	if key == "" {
		return "", false, errors.New("secure storage: empty key")
	}
	value, found, err := application.Android.SecureGet(key)
	if err != nil {
		return "", false, fmt.Errorf("secure storage: %w", err)
	}
	return value, found, nil
}

func (a *Android) SecureDelete(key string) error {
	if key == "" {
		return errors.New("secure storage: empty key")
	}
	if err := application.Android.SecureDelete(key); err != nil {
		return fmt.Errorf("secure storage: %w", err)
	}
	return nil
}

func (a *Android) PickFiles(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	app := a.wailsApp()
	if app == nil || app.Dialog == nil {
		return nil, nil
	}
	paths, err := app.Dialog.OpenFile().
		CanChooseFiles(true).
		SetTitle("Choose files or a ZIP").
		PromptForMultipleSelection()
	if err != nil {
		return nil, fmt.Errorf("file picker: %w", err)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	return paths, nil
}
