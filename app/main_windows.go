//go:build windows

// Guanwei is a native Windows WebView2 application with embedded assets.
// No HTTP listener, Node installation, GPU runtime or administrator is needed.
package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Syoong-s/stock/app/internal/desk"
	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/research"
	"github.com/Syoong-s/stock/app/internal/store"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	windowsOptions "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

//go:embed all:frontend/dist
var frontend embed.FS

// launch uses the Windows shell API with a validated document or URL.
// No command shell, parameter interpolation or custom protocols are used.
func launch(target string) error {
	path, err := windows.UTF16PtrFromString(target)
	if err != nil || target == "" {
		return errors.New("无效的打开目标")
	}
	if windows.ShellExecute(0, nil, path, nil, nil, windows.SW_SHOWNORMAL) != nil {
		return errors.New("Windows 无法打开此目录或网页")
	}
	return nil
}

// messages localizes the pre-WebView dependency fallback.
func messages() *windowsOptions.Messages {
	m := windowsOptions.DefaultMessages()
	m.MissingRequirements = "观微 · 缺少运行组件"
	m.InstallationRequired = "需要 Microsoft Edge WebView2 运行时。确定后将下载并安装。"
	m.UpdateRequired = "请更新 Microsoft Edge WebView2 运行时。"
	m.Webview2NotInstalled = "未安装 WebView2 运行时"
	m.Error = "观微 · 启动失败"
	m.DownloadPage = "需要 Microsoft Edge WebView2 运行时。确定后打开微软下载页。最低版本 "
	m.FailedToInstall = "运行时安装失败，请检查网络。"
	m.PressOKToInstall = "点击确定安装。"
	m.ContactAdmin = "请联系管理员安装 WebView2。"
	m.InvalidFixedWebview2 = "WebView2 路径或版本无效。"
	m.WebView2ProcessCrash = "WebView2 意外退出，请重启观微。"
	return m
}

// initialSize converts the primary work area (excluding the taskbar) from
// physical pixels to WebView layout pixels. The release manifest enables
// per-monitor DPI awareness, including on mixed-scale desktops.
func initialSize() (int, int) {
	user := windows.NewLazySystemDLL("user32.dll")
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	var area [4]int32
	const getWorkArea = 0x0030
	ok, _, _ := user.NewProc("SystemParametersInfoW").Call(getWorkArea, 0, uintptr(unsafe.Pointer(&area[0])), 0)
	if ok == 0 || dpi == 0 || area[2] <= area[0] || area[3] <= area[1] {
		return 1024, 640
	}
	spaceX := int(area[2]-area[0]) * 96 / int(dpi)
	spaceY := int(area[3]-area[1]) * 96 / int(dpi)
	return min(1280, spaceX-12), min(836, spaceY-12)
}

// main hosts the frontend on a single-instance, DPI-aware Windows surface.
func main() {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	root := filepath.Join(base, "Guanwei")
	assets, err := fs.Sub(frontend, "frontend/dist")
	if err != nil {
		panic(err)
	}
	var opened atomic.Pointer[desk.Service]
	service := sync.OnceValue(func() *desk.Service {
		s := desk.Open(root, market.NewFeed(), research.NewClient(), store.DPAPI{}, time.Now)
		opened.Store(s)
		return s
	})
	defer func() {
		if s := opened.Load(); s != nil {
			s.Close()
		}
	}()
	width, height := initialSize()
	var mu sync.Mutex
	var appContext context.Context
	err = wails.Run(&options.App{
		Title: "观微 · Guanwei", Width: width, Height: height, MinWidth: min(820, width), MinHeight: min(540, height), Frameless: true,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: options.NewRGB(250, 250, 251),
		DragAndDrop:      &options.DragAndDrop{DisableWebViewDrop: true},
		Bind:             []any{desk.NewLazyBridge(service, launch)},
		OnStartup:        func(ctx context.Context) { mu.Lock(); appContext = ctx; mu.Unlock() },
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "8d50b88a-d276-4b7a-8e38-3c9bd94ebe99",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				mu.Lock()
				ctx := appContext
				mu.Unlock()
				if ctx != nil {
					runtime.WindowUnminimise(ctx)
					runtime.WindowShow(ctx)
				}
			}},
		Windows: &windowsOptions.Options{
			Messages: messages(), WebviewUserDataPath: filepath.Join(root, "WebView2"),
			DisablePinchZoom: true, WindowClassName: "GuanweiApp", DLLSearchPaths: windowsOptions.DLLSearchSystem32,
		},
	})
	if err != nil {
		windows.MessageBox(0, windows.StringToUTF16Ptr("启动失败，请确认 WebView2 可用且数据目录可写。"), windows.StringToUTF16Ptr("观微"), windows.MB_ICONERROR)
	}
}
