//go:build android

package main

import (
	"github.com/Qxy0happy/learnharness-mobile/internal/platform"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func newPlatform() platform.Platform {
	return platform.NewAndroid()
}

func attachPlatform(wailsApp *application.App, plat platform.Platform) {
	if android, ok := plat.(*platform.Android); ok {
		android.SetApp(wailsApp)
	}
}
