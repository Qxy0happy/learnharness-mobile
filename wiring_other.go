//go:build !android

package main

import (
	"github.com/Qxy0happy/learnharness-mobile/internal/platform"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func newPlatform() platform.Platform {
	return platform.NewHost()
}

func attachPlatform(*application.App, platform.Platform) {}
