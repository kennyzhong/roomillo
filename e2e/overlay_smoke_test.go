package e2e

// TestOverlaySmoke：overlay 通道（D3）——ov_set 经 WS → gRPC 子进程流 →
// 服务端 overlay 存储（LWW-by-id）；观察者收到 ov_change 推送；
// get_snapshot 读回含 overlay。
// 服务器未起或未装配自动 Skip。

import (
	"context"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func ovWrite(t *testing.T, ws *websocket.Conn, env map[string]any) {
	t.Helper()
	if err := wsjson.Write(context.Background(), ws, env); err != nil {
		t.Fatal(err)
	}
}

func TestOverlaySmoke(t *testing.T) {
	cookie := loginCookie(t)

	// 观察者 A
	wsA := dialWSWithCookie(t, cookie)
	defer wsA.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsA, "smoke-ov", "diwansheets")

	// 写者 B：ov_set 一个 chart（item 为 JSON 对象，服务端原样存储）
	wsB := dialWSWithCookie(t, cookie)
	defer wsB.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsB, "smoke-ov", "diwansheets")

	chartItem := map[string]any{
		"id": "cht_test1", "type": "column", "range": "A1:B2",
		"title": "e2e", "x": 0, "y": 0, "w": 200, "h": 120,
		"options": map[string]any{"legend": false, "headerRow": false, "headerCol": false, "secondaryAxis": false, "bins": 10},
	}
	ovWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 1,
		"payload": map[string]any{"kind": "chart", "key": "cht_test1", "item": chartItem},
	})

	// B 收 ov_set 回执；A 收 ov_change 推送（顺序不定）
	mB := envRead(t, wsB)
	if code, _ := mB["errCode"].(float64); code != 0 {
		t.Fatalf("ov_set 失败: %v", mB)
	}
	mA := envRead(t, wsA)
	if op, _ := mA["op"].(string); op != "ov_change" {
		t.Fatalf("观察者应收到 ov_change，got %v", mA)
	}
	push, _ := mA["payload"].(map[string]any)
	if push["kind"] != "chart" || push["key"] != "cht_test1" {
		t.Fatalf("ov_change 应含 chart/cht_test1，got %v", push)
	}

	// get_snapshot 读回：overlays 段含 chart/cht_test1
	ovWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "get_snapshot", "reqId": 2,
		"payload": map[string]any{"book": "smoke-ov"},
	})
	mSnap := envRead(t, wsB)
	if code, _ := mSnap["errCode"].(float64); code != 0 {
		t.Fatalf("get_snapshot 失败: %v", mSnap)
	}
	snapPayload, _ := mSnap["payload"].(map[string]any)
	overlays, _ := snapPayload["overlays"].(map[string]any)
	if overlays == nil || overlays["chart/cht_test1"] == nil {
		t.Fatalf("get_snapshot 应含 chart/cht_test1，got %v", mSnap)
	}
	stored, ok := overlays["chart/cht_test1"].(map[string]any)
	if !ok {
		t.Fatalf("overlay item 应为对象，got %T", overlays["chart/cht_test1"])
	}
	if stored["id"] != "cht_test1" {
		t.Fatalf("overlay item 应含 id，got %v", stored)
	}

	// ov_remove：观察者收到删除推送（item=null）
	ovWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_remove", "reqId": 3,
		"payload": map[string]any{"kind": "chart", "key": "cht_test1"},
	})
	mB = envRead(t, wsB) // ov_remove 回执
	if code, _ := mB["errCode"].(float64); code != 0 {
		t.Fatalf("ov_remove 失败: %v", mB)
	}
	mA = envRead(t, wsA)
	push, _ = mA["payload"].(map[string]any)
	if op, _ := mA["op"].(string); op != "ov_change" || push["item"] != nil {
		t.Fatalf("观察者应收到 ov_change 删除推送（item=null），got %v", mA)
	}
}
