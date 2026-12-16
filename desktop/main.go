package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

func main() {
	previewHTTP := flag.String("preview-http", "", "run loopback HTTP preview server (e.g. 127.0.0.1:18422) instead of native window")
	configPath := flag.String("config", "", "optional override path to BakGuard config.yaml")
	flag.Parse()

	app := NewApp(*configPath)

	if *previewHTTP != "" {
		if err := runPreviewHTTP(*previewHTTP, app, assets); err != nil {
			log.Fatalf("preview http server error: %v", err)
		}
		return
	}

	err := wails.Run(&options.App{
		Title:            "BakGuard",
		Width:            1200,
		Height:           780,
		MinWidth:         960,
		MinHeight:        640,
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: app.startup,
		Bind: []interface{}{
			app,
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarHiddenInset(),
			Appearance:           mac.DefaultAppearance,
			WebviewIsTransparent: true,
			WindowIsTranslucent:  true,
			About: &mac.AboutInfo{
				Title:   "BakGuard",
				Message: "Engineering Backup Vault & Connector Hub",
				Icon:    appIcon,
			},
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "BakGuard desktop failed: %v\n", err)
		os.Exit(1)
	}
}
