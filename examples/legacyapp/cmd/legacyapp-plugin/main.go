// roomillo 壳：把存量核心适配成动态插件（dynamic.Serve 一行 + 事件绑定）。
package main

import (
	"roomillo/examples/legacyapp/adapter"
	"roomillo/examples/legacyapp/internal/core"
	"roomillo/sdk/dynamic"
)

func main() {
	// Type = "legacy_app"（manifest 声明；PluginName/FeatureName 与之一致）。
	a := adapter.New(core.New())
	srv := dynamic.NewServer("legacy_app", a)
	a.Bind(srv)
	srv.Serve()
}
