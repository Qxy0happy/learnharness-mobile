package platform

import "context"

// Platform is the platform port used by the app service. Android implements it
// with Wails' Android Keystore, foreground service and SAF dialog; host builds
// use the in-memory/private-file fallback.
type Platform interface {
	// StorageRoot returns the absolute app-private data root.
	StorageRoot() string

	// StartForeground starts the Android foreground service notification.
	StartForeground(title, text string) error
	// StopForeground stops the Android foreground service notification.
	StopForeground() error

	// SecureSet, SecureGet and SecureDelete manage Keystore-backed secrets.
	// SecureGet returns ("", false, nil) when key is absent.
	SecureSet(key, value string) error
	SecureGet(key string) (string, bool, error)
	SecureDelete(key string) error

	// PickFiles lets the learner choose files, returning readable cache paths.
	// Cancelling the picker returns empty, nil.
	PickFiles(ctx context.Context) ([]string, error)
}
