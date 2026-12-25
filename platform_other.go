//go:build !android

package main

import (
	"os"
	"path/filepath"
)

func platformStorageRoot() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "LearnHarness-Mobile-Spike")
	}
	return os.TempDir()
}

func startForeground(title, text string) {}

func stopForeground() {}

func platformSecureRoundTrip(token string) (bool, string) {
	return false, "Android Keystore is only available in the Android build"
}
