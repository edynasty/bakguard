package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/edynasty/bakguard/internal/cli"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

//go:embed build/appicon-dark.png
var appIconDark []byte

// isCLISubcommandInvocation reports whether argv invokes a CLI subcommand
// (e.g. "hook", "check", "save") rather than launching the desktop GUI
// (which receives no args, desktop flags like --preview-http/--config,
// or macOS LaunchServices -psn_0_... arguments).
func isCLISubcommandInvocation(args []string) bool {
	if len(args) < 2 {
		return false
	}
	first := strings.TrimSpace(args[1])
	return first != "" && !strings.HasPrefix(first, "-")
}

func main() {
	if isCLISubcommandInvocation(os.Args) {
		os.Exit(cli.Execute())
	}
	daemon.ConfigureSystemProxy()

	previewHTTP := flag.String("preview-http", "", "run loopback HTTP preview server (e.g. 127.0.0.1:18422) instead of native window")
	configPath := flag.String("config", "", "optional override path to BakGuard config.yaml")
	flag.Parse()

	if paths, pErr := config.ResolvePaths(*configPath); pErr == nil {
		if cfg, cErr := config.Load(paths.ConfigFile); cErr == nil && cfg != nil {
			daemon.ApplyProxyConfig(cfg.EffectiveProxy())
		}
	}

	app := NewApp(*configPath)

	if *previewHTTP != "" {
		if err := runPreviewHTTP(*previewHTTP, app, assets); err != nil {
			log.Fatalf("preview http server error: %v", err)
		}
		return
	}

	err := wails.Run(&options.App{
		Title:             "BakGuard",
		Width:             1200,
		Height:            780,
		MinWidth:          960,
		MinHeight:         640,
		HideWindowOnClose: true,
		BackgroundColour:  &options.RGBA{R: 0, G: 0, B: 0, A: 0},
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
