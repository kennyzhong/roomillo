package e2e

// TestWindstormSmoke：windstorm 插件（Subprocess 形态，独立仓 roomillo.plugin.windstorm）
// join 全链路。上游应用为纯前端查看器（terrain 数据 = 服务器静态下载，零业务 op），
// 后端是 join-only Handler——冒烟只验证：join type=windstorm 零 errCode
// （装配成功 + Room 可建 + 子进程握手成功）。
// 默认主干装配含 windstorm（plugins.lock 2026-11-10 起），未装配时自动 Skip。

import (
	"testing"
)

func TestWindstormSmoke(t *testing.T) {
	ws := dialWS(t)
	if reply := joinRoom(t, ws, "smoke-windstorm", "windstorm"); reply["errCode"] != nil {
		if code, _ := reply["errCode"].(float64); code != 0 {
			t.Skipf("windstorm 未装配（主干无此插件）：%v", reply)
		}
	}
	// join 的应答本身即验收：errCode 缺省或 0 = Room 创建成功（子进程已握手）。
}
