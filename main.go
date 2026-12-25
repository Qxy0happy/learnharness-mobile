package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails embeds frontend/dist into the Go binary (asset server).
//
//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[SpikeToken]("spike:token")
	application.RegisterEvent[SpikeDone]("spike:done")
}

func main() {
	service := &SpikeService{}

	app := application.New(application.Options{
		Name:        "LearnHarness",
		Description: "LearnHarness for Android — Wails v3 feasibility spike",
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	service.app = app

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "LearnHarness",
		Width:            412,
		Height:           915,
		BackgroundColour: application.NewRGB(11, 13, 18),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
