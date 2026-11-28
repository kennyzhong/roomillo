// sheets-plugin 子进程入口（dynamic 通用件，2026-11-23 迁移自自研 rpc 通道 v2）：
// 一行装配——HandlerFactory 每房建一个 Handler（LWW core），Serve 阻塞至 SHUTDOWN。
// 数据面在子进程内存：崩溃重启后 LWW 状态从空开始（PoC 接受；持久化版换
// SQLite SheetStore 即可，接口已就位）。
package main

import (
	"roomillo/examples/sheets/sheets"
	"github.com/kennyzhong/roomillo-sdk/dynamic"
)

func main() {
	dynamic.NewServerFactory(sheets.PluginName, sheets.Factory{}).Serve()
}