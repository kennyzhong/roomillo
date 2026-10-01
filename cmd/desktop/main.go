// PC 形态入口（Wails 窗口）：模式即二进制。本机回环起同一套 handler，
// Wails 经 assetserver 反代访问；WS 因 assetserver 不支持 upgrade，
// 由前端直连回环端口 + ticket 认证（/api/ws-config 下发）。
// 内嵌的插件子进程 exe（internal/pluginbundle）首启释放到用户缓存目录——
// PC 端交付物是单执行文件。
package main

import (
	"flag"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"

	"roomillo/internal/pluginbundle"
	_ "roomillo/internal/registry" // 注册表：import 即注册全部选中插件
	"roomillo/internal/webassets"
	"roomillo/runtime/bootstrap"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

func main() {
	log := slog.Default()
	webDir := flag.String("web", "", "开发模式：用外部目录替代内嵌 shell")
	flag.Parse()

	// 插件 exe 定位：优先释放内嵌 bundle，否则用宿主旁路 plugins/ 目录
	pluginsDir := ""
	if exe, err := os.Executable(); err == nil {
		pluginsDir = filepath.Join(filepath.Dir(exe), "plugins")
	}
	if pluginbundle.Has() {
		if cache, err := os.UserCacheDir(); err == nil {
			dir := filepath.Join(cache, "roomillo", "plugins")
			if n, err := pluginbundle.Extract(dir); err != nil {
				log.Warn("pluginbundle extract failed", "err", err)
			} else if n > 0 {
				log.Info("pluginbundle extracted", "dir", dir, "count", n)
			}
			pluginsDir = dir
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Error("desktop listen failed", "err", err)
		return
	}
	handler := bootstrap.BuildHandler(log, webassets.FS(), bootstrap.Options{
		WebDir: *webDir,
		WSBase: "ws://" + ln.Addr().String(),
		ExeDir: pluginsDir,
	})
	go func() {
		if err := http.Serve(ln, handler); err != nil && err != http.ErrServerClosed {
			log.Error("desktop http server exited", "err", err)
		}
	}()

	backend, _ := url.Parse("http://" + ln.Addr().String())
	if err := wails.Run(&options.App{
		Title:  "Console",
		Width:  1280,
		Height: 800,
		AssetServer: &assetserver.Options{
			Handler: httputil.NewSingleHostReverseProxy(backend),
		},
	}); err != nil {
		log.Error("desktop window exited", "err", err)
	}
}
