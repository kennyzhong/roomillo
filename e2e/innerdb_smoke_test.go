package e2e

// TestInnerdbSmoke：example_innerdb 的 innerdb 样例（进程内形态，Type=innerdb）——
// Firebase 风格路径 JSON 树（cloudillo-rtdb PoC 子集，仓 roomillo.plugin.example_innerdb）。
// 语义：set → change 广播**排除发送者**（room.go broadcast exceptID 设计）→
// 观察者连接收到推送；get 读回同值。
// 服务器未起或未装配自动 Skip。

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func envWrite(t *testing.T, ws *websocket.Conn, env map[string]any) {
	t.Helper()
	if err := wsjson.Write(context.Background(), ws, env); err != nil {
		t.Fatal(err)
	}
}

func envRead(t *testing.T, ws *websocket.Conn) map[string]any {
	t.Helper()
	rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var m map[string]any
	if err := wsjson.Read(rctx, ws, &m); err != nil {
		t.Fatalf("读消息: %v", err)
	}
	return m
}

func TestInnerdbSmoke(t *testing.T) {
	cookie := loginCookie(t)

	// 观察者 A：join + sync 声明关注前缀
	wsA := dialWSWithCookie(t, cookie)
	defer wsA.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsA, "smoke-innerdb", "innerdb")
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "innerdb", "op": "sync", "reqId": 1,
		"payload": map[string]any{"prefix": "maps/d1"},
	})
	m := envRead(t, wsA) // sync 回执 {items}
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("sync 失败: %v", m)
	}

	// 写者 B：join + set maps/d1/units/1 = {"hp":3}
	wsB := dialWSWithCookie(t, cookie)
	defer wsB.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsB, "smoke-innerdb", "innerdb")
	envWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "innerdb", "op": "set", "reqId": 1,
		"payload": map[string]any{"path": "maps/d1/units/1", "val": map[string]any{"hp": 3}},
	})
	m = envRead(t, wsB) // B 的 set 回执
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("set 失败: %v", m)
	}

	// A 必须收到 change 推送（B 的写入广播给除 B 外的成员）
	m = envRead(t, wsA)
	if op, _ := m["op"].(string); op != "change" {
		t.Fatalf("观察者应收到 change 推送，got %v", m)
	}
	pm, _ := m["payload"].(map[string]any)
	if pmPath, _ := pm["path"].(string); pmPath != "maps/d1/units/1" {
		t.Fatalf("change 推送应含写入路径，got %v", m)
	}

	// get 读回
	envWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "innerdb", "op": "get", "reqId": 2,
		"payload": map[string]any{"path": "maps/d1/units/1"},
	})
	m = envRead(t, wsB)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("get 失败: %v", m)
	}
	gm, _ := m["payload"].(map[string]any)
	if gm == nil || gm["hp"] == nil {
		t.Fatalf("get 应读回写入值，got %v", m)
	}
}
