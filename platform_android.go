//go:build android

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func platformStorageRoot() string {
	if dir := application.Android.StoragePath(); dir != "" {
		return dir
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "LearnHarness")
	}
	return os.TempDir()
}

func startForeground(title, text string) {
	payload, _ := json.Marshal(map[string]string{"title": title, "text": text})
	application.Android.StartForegroundService(string(payload))
}

func stopForeground() {
	application.Android.StopForegroundService()
}

func platformSecureRoundTrip(token string) (bool, string) {
	const key = "learnharness.spike.secret"
	if err := application.Android.SecureSet(key, token); err != nil {
		return false, "SecureSet: " + err.Error()
	}
	value, found, err := application.Android.SecureGet(key)
	_ = application.Android.SecureDelete(key)
	if err != nil {
		return false, "SecureGet: " + err.Error()
	}
	if !found {
		return false, "SecureGet: value not found"
	}
	if value != token {
		return false, "SecureGet: value mismatch"
	}
	return true, "Android Keystore round-trip ok (set/get/delete)"
}
