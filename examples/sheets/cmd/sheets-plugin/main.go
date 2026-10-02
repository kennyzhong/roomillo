// sheets-plugin 子进程入口：go-plugin 子进程形态的 sheets 数据插件。
// 由宿主（bin/app.exe 或 app-desktop.exe）按需拉起，进程隔离 = 崩溃不伤主程序。
// 数据逻辑与进程内形态共用 core.go——"等价实现"由同一份代码保证。
//
// ⚠ 数据面在子进程内存中：子进程崩溃重启后 LWW 状态从空开始（PoC 接受，
//
//	持久化版把 MemoryStore 换 SQLite 即可——接口已就位）。
package main

import (
	"os"

	"roomillo/examples/sheets/sheets"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
)

func main() {
	logger := hclog.New(&hclog.LoggerOptions{
		Level:      hclog.Info,
		Output:     os.Stderr, // go-plugin 约定：stdout 是握手通道，日志走 stderr
		JSONFormat: true,
	})

	// go-plugin 按插件类型自动选协议：Plugins 里放 GRPCPlugin + 提供 GRPCServer
	// ⇒ gRPC（单条常驻双向流）。日志走 stderr（stdout 是握手通道）。
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: sheets.Handshake,
		Plugins: map[string]plugin.Plugin{
			"sheets": sheets.NewChannelPlugin(sheets.NewCoreDefault()),
		},
		GRPCServer: plugin.DefaultGRPCServer,
		Logger:     logger,
	})
}
