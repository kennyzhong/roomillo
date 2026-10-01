package e2e

// 端到端冒烟（对运行中的 bin/roomillo-server.exe）：真实 WS 拨号走全链路。
// 服务器未启动时自动 Skip；验收/回归用，也守护协议不被悄悄改坏。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const baseURL = "http://127.0.0.1:8090" // 不用 localhost：Windows 下可能解析到 [::1]，而服务器只绑 IPv4 通配

// loginCookie 登录拿会话 cookie（WS 升级前必须鉴权——gate 的第一道门）。
func loginCookie(t *testing.T) string {
	t.Helper()
	resp, err := http.Post(baseURL+"/api/session/login", "application/json",
		strings.NewReader(`{"user":"smoke"}`))
	if err != nil {
		t.Skipf("服务器未启动：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %s", resp.Status)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "roomillo_session" {
			return c.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

func dialWS(t *testing.T) *websocket.Conn {
	t.Helper()
	token := loginCookie(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, baseURL+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{"roomillo_session=" + token}},
	})
	if err != nil {
		t.Skipf("服务器未启动（先 bin/roomillo-server.exe）：%v", err)
	}
	t.Cleanup(func() { ws.Close(websocket.StatusNormalClosure, "") })
	return ws
}

// joinRoom 选房并返回应答帧（errCode != 0 表示被拒，如类型未装配）。
func joinRoom(t *testing.T, ws *websocket.Conn, room, typ string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "container", "op": "join",
		"payload": map[string]any{"room": room, "type": typ},
	}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := wsjson.Read(ctx, ws, &m); err != nil {
		t.Fatalf("join 失败: %v", err)
	}
	return m
}

// TestEchoSmoke：模板插件 echo 五层全链路（iframe→gate→信封→uitmpl→回包）。
func TestEchoSmoke(t *testing.T) {
	ws := dialWS(t)
	ctx := context.Background()
	joinRoom(t, ws, "smoke-tmpl", "template")

	if err := wsjson.Write(ctx, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "uitmpl", "op": "echo", "reqId": 1,
		"payload": map[string]any{"msg": "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := wsjson.Read(ctx, ws, &m); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(m["payload"])
	if m["feature"] != "uitmpl" || m["op"] != "echo" {
		t.Fatalf("回包特征不对: %v", m)
	}
	var body struct {
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || body.Msg != "echo: hello" {
		t.Fatalf("echo 内容不对: %s", payload)
	}
}
