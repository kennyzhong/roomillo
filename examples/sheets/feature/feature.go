// Package sheets 的注册入口（dynamic 通用件，2026-11-23 迁移自自研 rpc 通道 v2）：
// import 即注册——子进程形态走 dynamic.SubprocessRecipe，消除自研通道样板。
package sheets

import (
	sheetsplugin "roomillo/examples/sheets/sheets"
	"github.com/kennyzhong/roomillo-sdk/dynamic"
	"github.com/kennyzhong/roomillo-sdk/spi"
)

// init 自注册：Envelope JSON 透传进子进程 Handler。
func init() {
	spi.Register(dynamic.SubprocessRecipe(sheetsplugin.RoomType, sheetsplugin.DisplayName))
}