package e2e

// TestSheetsSmoke：sheets 插件（Subprocess 形态）set_cell 全链路。
// 默认主干装配不含 sheets（examples/ 级），未装配时自动 Skip。

import (
	"context"
	"testing"

	"github.com/coder/websocket/wsjson"
)

func TestSheetsSmoke(t *testing.T) {
	ws := dialWS(t)
	if reply := joinRoom(t, ws, "smoke-sheets", "sheets"); reply["errCode"] != nil {
		if code, _ := reply["errCode"].(float64); code != 0 {
			t.Skipf("sheets 未装配（默认主干无此插件）：%v", reply)
		}
	}
	ctx := context.Background()
	if err := wsjson.Write(ctx, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "sheets", "op": "set_cell", "reqId": 1,
		"payload": map[string]any{"book": "bk", "key": "0:1:2", "v": "收入", "ts": 100, "by": "a"},
	}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := wsjson.Read(ctx, ws, &m); err != nil {
		t.Fatal(err)
	}
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("set_cell 失败: %v", m)
	}
}
