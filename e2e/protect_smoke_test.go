package e2e

// TestProtectedRangeSmoke：D5 protected ranges 服务端 fail-closed 执法——
// 双身份（属主 = 首个进入者；非可编辑者）逐项验证 403 语义：
// 矩形内 cell 拒 / 矩形外放行 / clear 同路 / 删保护拒 / 降级拒 / 挪矩形拒 /
// 幂等重设放行 / warningOnly 旁路 / 属主放行与解除。
// 服务器未起自动 Skip。

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// loginCookieAs 以指定用户名登录（PoC 本地身份源：仅用户名）。
func loginCookieAs(t *testing.T, user string) string {
	t.Helper()
	resp, err := http.Post(baseURL+"/api/session/login", "application/json",
		strings.NewReader(`{"user":"`+user+`"}`))
	if err != nil {
		t.Skipf("服务器未启动：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login %s failed: %s", user, resp.Status)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "roomillo_session" {
			return c.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

// writeAndReply 发一帧并读到对应 reqId 的应答（跳过中途的推送帧）。
func writeAndReply(t *testing.T, ws *websocket.Conn, env map[string]any) map[string]any {
	t.Helper()
	reqID, _ := env["reqId"].(int)
	if err := wsjson.Write(context.Background(), ws, env); err != nil {
		t.Fatal(err)
	}
	for {
		var m map[string]any
		if err := wsjson.Read(context.Background(), ws, &m); err != nil {
			t.Fatal(err)
		}
		// flags bit0 = response（容器 reply 约定）；推送无 reqId 匹配
		if id, ok := m["reqId"].(float64); ok && int(id) == reqID {
			return m
		}
	}
}

func TestProtectedRangeSmoke(t *testing.T) {
	room := "d5pr"

	// 属主 = 首个进入房间的身份
	ownerCookie := loginCookieAs(t, "owner1")
	wsOwner := dialWSWithCookie(t, ownerCookie)
	defer wsOwner.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsOwner, room, "diwansheets")

	// 非可编辑者
	bobCookie := loginCookieAs(t, "bob")
	wsBob := dialWSWithCookie(t, bobCookie)
	defer wsBob.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsBob, room, "diwansheets")

	// 属主建 RESTRICTED 保护 A1:B2，editors=[alice]（不含 bob）
	pr := map[string]any{
		"id": "p1", "sheetIndex": 0, "name": "locked",
		"range":       map[string]any{"startRow": 0, "startCol": 0, "endRow": 1, "endCol": 1},
		"warningOnly": false, "editors": []string{"alice"},
	}
	m := writeAndReply(t, wsOwner, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 1,
		"payload": map[string]any{"kind": "protectedRange", "key": "p1", "item": pr},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("建保护失败: %v", m)
	}

	// 属主写矩形内 → 放行
	m = writeAndReply(t, wsOwner, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 2,
		"payload": map[string]any{"book": room, "key": "0:0:0", "v": "by-owner", "ts": 1759200000001, "by": "owner1"},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("属主写矩形内应放行: %v", m)
	}

	// bob 写矩形内 → 1003（protected range）
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 1,
		"payload": map[string]any{"book": room, "key": "0:0:0", "v": "hacked", "ts": 1759200000002, "by": "bob"},
	})
	if code, _ := m["errCode"].(float64); code != 1003 {
		t.Fatalf("非可编辑者写矩形内应 1003，got %v", m)
	}
	// clear 同路
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "clear_cell", "reqId": 2,
		"payload": map[string]any{"book": room, "key": "0:0:0", "ts": 1759200000003, "by": "bob"},
	})
	if code, _ := m["errCode"].(float64); code != 1003 {
		t.Fatalf("非可编辑者清矩形内应 1003，got %v", m)
	}
	// 矩形外放行
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 3,
		"payload": map[string]any{"book": room, "key": "0:5:5", "v": "outside", "ts": 1759200000004, "by": "bob"},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("矩形外应放行: %v", m)
	}

	// bob 删保护 → 1003（"先解除保护再改"封死于第一步）
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_remove", "reqId": 4,
		"payload": map[string]any{"kind": "protectedRange", "key": "p1"},
	})
	if code, _ := m["errCode"].(float64); code != 1003 {
		t.Fatalf("非可编辑者删保护应 1003，got %v", m)
	}
	// bob 降级为 warningOnly → 1003
	weakened := map[string]any{
		"id": "p1", "sheetIndex": 0,
		"range":       map[string]any{"startRow": 0, "startCol": 0, "endRow": 1, "endCol": 1},
		"warningOnly": true, "editors": []string{"alice"},
	}
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 5,
		"payload": map[string]any{"kind": "protectedRange", "key": "p1", "item": weakened},
	})
	if code, _ := m["errCode"].(float64); code != 1003 {
		t.Fatalf("降级保护应 1003，got %v", m)
	}
	// bob 挪矩形 → 1003
	moved := map[string]any{
		"id": "p1", "sheetIndex": 0,
		"range":       map[string]any{"startRow": 9, "startCol": 9, "endRow": 9, "endCol": 9},
		"warningOnly": false, "editors": []string{"alice"},
	}
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 6,
		"payload": map[string]any{"kind": "protectedRange", "key": "p1", "item": moved},
	})
	if code, _ := m["errCode"].(float64); code != 1003 {
		t.Fatalf("挪矩形应 1003，got %v", m)
	}

	// warningOnly 旁路：p1（RESTRICTED）仍在，属主另建 warningOnly p2 于别处矩形
	// → bob 写 p2 矩形内放行（服务端不拦告警式保护）
	warnOnly := map[string]any{
		"id": "p2", "sheetIndex": 0,
		"range":       map[string]any{"startRow": 5, "startCol": 5, "endRow": 6, "endCol": 6},
		"warningOnly": true, "editors": []string{},
	}
	m = writeAndReply(t, wsOwner, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 3,
		"payload": map[string]any{"kind": "protectedRange", "key": "p2", "item": warnOnly},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("建 warningOnly 保护失败: %v", m)
	}
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 7,
		"payload": map[string]any{"book": room, "key": "0:5:5", "v": "warned-ok", "ts": 1759200000005, "by": "bob"},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("warningOnly 矩形内应旁路，got %v", m)
	}

	// 属主解除 p1 → 放行；随后 bob 写原矩形 → 放行（保护已不在）
	m = writeAndReply(t, wsOwner, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_remove", "reqId": 4,
		"payload": map[string]any{"kind": "protectedRange", "key": "p1"},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("属主删保护应放行: %v", m)
	}
	m = writeAndReply(t, wsBob, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 8,
		"payload": map[string]any{"book": room, "key": "0:0:0", "v": "after-unprotect", "ts": 1759200000006, "by": "bob"},
	})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("解除后 bob 应可写: %v", m)
	}
}
