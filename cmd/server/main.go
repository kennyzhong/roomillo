// 服务器形态入口：单一执行文件（前端经 internal/webassets 内嵌）。
// 模式即二进制——本程序就是服务器，无 -desktop 之类模式参数。
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	_ "roomillo/internal/registry" // 注册表：import 即注册全部选中插件
	"roomillo/internal/webassets"
	"roomillo/runtime/bootstrap"
)

func main() {
	log := slog.Default()
	addr := flag.String("addr", ":8090", "监听地址")
	webDir := flag.String("web", "", "开发模式：用外部目录替代内嵌 shell（前端热更调试）")
	dynamic_ := flag.Bool("dynamic", false, "启用动态插件安装/卸载（server 形态默认关，D8）")
	flag.Parse()

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	opts := bootstrap.Options{
		WebDir:               *webDir,
		ExeDir:               filepath.Join(exeDir, "plugins"), // Subprocess 插件 exe 旁路目录
		HostVersion:          "0.3.0-dev",
		EnableDynamicInstall: *dynamic_,
		MaxUploadBytes:       256 << 20,
	}
	if *dynamic_ {
		// 动态安装区与 staging 放宿主工作目录（server 形态；UserConfigDir 选型随 PC 形态落地）
		opts.DynamicDir = "installed"
	}
	handler := bootstrap.BuildHandler(log, webassets.FS(), opts)
	log.Info("server listening", "addr", *addr)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		log.Error("server exited", "err", err)
		os.Exit(1)
	}
}
