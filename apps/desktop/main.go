package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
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
		OnStartup:   app.startup, Bind: []interface{}{app},
		Linux: &linux.Options{Icon: icon, ProgramName: "mindmesh"},
	}); err != nil {
		println("Mindmesh could not start.")
	}
}
