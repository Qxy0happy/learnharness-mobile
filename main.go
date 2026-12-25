package main

import (
	"embed"
	"encoding/json"
	"errors"
	"log"

	"github.com/Qxy0happy/learnharness-mobile/internal/app"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails embeds frontend/dist into the Go binary (asset server).
//
//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[domain.SessionEvent]("session:event")
}

// wailsEventEmitter forwards service events through the Wails event bus once
// the application instance exists.
type wailsEventEmitter struct {
	app *application.App
}

func (e *wailsEventEmitter) Emit(name string, data ...any) bool {
	if e == nil || e.app == nil || e.app.Event == nil {
		return false
	}
	return e.app.Event.Emit(name, data...)
}

func marshalAppError(err error) []byte {
	if err == nil {
		return nil
	}
	if appErr, ok := errors.AsType[*domain.AppError](err); ok {
		if raw, marshalErr := json.Marshal(appErr); marshalErr == nil {
			return raw
		}
	}
	raw, marshalErr := json.Marshal(domain.AppError{Code: domain.CodeError, Message: err.Error()})
	if marshalErr != nil {
		return nil
	}
	return raw
}

func main() {
	plat := newPlatform()
	emitter := &wailsEventEmitter{}
	service, err := app.NewService(plat, app.WithEmitter(emitter))
	if err != nil {
		log.Printf("startup recovery: %v", err)
	}

	wailsApp := application.New(application.Options{
		Name:        "LearnHarness",
		Description: "LearnHarness for Android — on-device teaching and practice",
		Services: []application.Service{
			application.NewServiceWithOptions(service, application.ServiceOptions{
				MarshalError: marshalAppError,
			}),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	emitter.app = wailsApp
	attachPlatform(wailsApp, plat)

	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "LearnHarness",
		Width:            412,
		Height:           915,
		BackgroundColour: application.NewRGB(11, 13, 18),
		URL:              "/",
	})

	if err := wailsApp.Run(); err != nil {
		log.Fatal(err)
	}
}
