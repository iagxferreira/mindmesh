package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	if err := wails.Run(&options.App{
		Title: "Mindmesh", Width: 1440, Height: 960, MinWidth: 800, MinHeight: 640,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup:   app.startup, Bind: []interface{}{app},
	}); err != nil {
		println("Mindmesh could not start.")
	}
}
