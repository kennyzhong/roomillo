package e2e

// blockyard 端到端冒烟（对运行中的 bin/roomillo-server.exe）：
// 登录 → dialWS → join type=blockyard → 插件 ping 往返断言零 errCode。
// 服务器未启动自动 Skip（沿用 oskar_smoke_test.go 惯例）。

import (
	"encoding/json"
	"testing"
)

func TestBlockyardSmoke(t *testing.T) {
	ws := dialWS(t)
	joinRoom(t, ws, "blockyard-1", "blockyard")

	// 插件 ping 往返：子进程 Handler（dynamic kit）回显 msg/by/at。
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "blockyard", "op": "ping", "reqId": 1,
		"payload": map[string]any{"msg": "e2e-smoke"},
	})
	m := envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("ping errCode=%v err=%v", m["errCode"], m["err"])
	}
	var p struct {
		Msg string `json:"msg"`
		At  int64  `json:"at"`
	}
	b, _ := json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("payload 解析失败: %v（原文 %s）", err, b)
	}
	if p.Msg != "e2e-smoke" || p.At == 0 {
		t.Fatalf("ping 往返内容不符: %s", b)
	}
}
