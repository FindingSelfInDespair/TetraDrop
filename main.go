package main

import (
    "embed"
    "os"

    "github.com/wailsapp/wails/v2"
    "github.com/wailsapp/wails/v2/pkg/options"
    "github.com/wailsapp/wails/v2/pkg/options/assetserver"
    "github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var trayIconPNG []byte

func main() {
    app := NewApp(trayIconPNG)

    err := wails.Run(&options.App{
        Title:     "TetraDrop",
        Width:     940,
        Height:    670,
        MinWidth:  840,
        MinHeight: 600,
        AssetServer: &assetserver.Options{
            Assets: assets,
        },
        BackgroundColour: &options.RGBA{R: 10, G: 14, B: 23, A: 255},
        OnStartup:        app.startup,
        OnBeforeClose:    app.onBeforeClose,
        OnShutdown:       app.shutdown,
        SingleInstanceLock: &options.SingleInstanceLock{
            UniqueId: "tetradrop-single-instance-v1",
            OnSecondInstanceLaunch: func(data options.SecondInstanceData) {
                app.showMainWindow()
                if len(data.Args) > 1 {
                    var valid []string
                    for _, arg := range data.Args[1:] {
                        if _, statErr := os.Stat(arg); statErr == nil {
                            valid = append(valid, arg)
                        }
                    }
                    if len(valid) > 0 {
                        app.AddSharedPaths(valid)
                    }
                }
            },
        },
        DragAndDrop: &options.DragAndDrop{
            EnableFileDrop:     true,
            DisableWebViewDrop: false,
            CSSDropProperty:    "--wails-drop-target",
            CSSDropValue:       "drop",
        },
        Bind: []interface{}{
            app,
        },
        Windows: &windows.Options{
            Theme:                windows.Dark,
            WebviewIsTransparent: false,
            WindowIsTranslucent:  false,
            ZoomFactor:           1.0,
            IsZoomControlEnabled: false,
        },
    })

    if err != nil {
        println("Ошибка запуска:", err.Error())
    }
}