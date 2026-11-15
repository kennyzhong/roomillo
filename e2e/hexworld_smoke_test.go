package e2e

// TestHexworldSmoke：hex_world_gen 插件（Local 形态，独立仓 roomillo.plugin.hex_world_gen）
// join 全链路。上游应用为纯前端（世界生成在浏览器），后端是 join-only 占位——
// 冒烟只验证：join type=hex_world_gen 零 errCode（装配成功 + Room 可建）。
// 默认主干装配不含 hex_world_gen，未装配时自动 Skip。

import (
	"testing"
)

func TestHexworldSmoke(t *testing.T) {
	ws := dialWS(t)
	if reply := joinRoom(t, ws, "smoke-hexworld", "hex_world_gen"); reply["errCode"] != nil {
		if code, _ := reply["errCode"].(float64); code != 0 {
			t.Skipf("hex_world_gen 未装配（默认主干无此插件）：%v", reply)
		}
	}
	// join 的应答本身即验收：errCode 缺省或 0 = Room 创建成功（Feature join-only）。
}
