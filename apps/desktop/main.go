package main

import (
	"context"
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

// icon is build/appicon.svg at 256px; X11 drops much larger window icons.
//
//go:embed build/windowicon.png
var icon []byte

func main() {
	app := NewApp()
	if err := wails.Run(&options.App{
		Title: "Mindmesh", Width: 1440, Height: 960, MinWidth: 800, MinHeight: 640,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup: func(ctx context.Context) {
			app.startup(ctx)
			// Without a notification service the app still works; sends fail.
			if err := runtime.InitializeNotifications(ctx); err != nil {
				println("Mindmesh notifications are unavailable.")
			}
			app.setNotify(func(id, title, body string) error {
				return runtime.SendNotification(ctx, runtime.NotificationOptions{ID: id, Title: title, Body: body})
			})
		},
		OnShutdown: runtime.CleanupNotifications,
		Bind:       []interface{}{app},
		Linux:      &linux.Options{Icon: icon, ProgramName: "mindmesh"},
	}); err != nil {
		println("Mindmesh could not start.")
	}
}
