package e2e

// cartographer 端到端冒烟（对运行中的 bin/roomillo-server.exe）：
// 登录 → dialWS → join type=cartographer → ping 往返 → 新房间 doc.get 发种子 →
// doc.put 回写 → doc.get 读回一致 → 第二连接收到 FlagPush 广播（带 by）。
// 服务器未启动自动 Skip（blockyard smoke 同款惯例）。

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestCartographerSmoke(t *testing.T) {
	room := fmt.Sprintf("cartographer-e2e-%d", time.Now().UnixMilli()) // 500ms 防抖：复用房名会读到旧存档

	ws := dialWS(t)
	joinRoom(t, ws, room, "cartographer")

	// ping 往返
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "cartographer", "op": "ping", "reqId": 1,
		"payload": map[string]any{"msg": "e2e-smoke"},
	})
	m := envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("ping errCode=%v err=%v", m["errCode"], m["err"])
	}

	// 新房间 doc.get → doc=null + 服务端发的种子
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "cartographer", "op": "doc.get", "reqId": 2, "payload": map[string]any{},
	})
	m = envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("doc.get errCode=%v", m["errCode"])
	}
	var gr struct {
		Doc  *struct {
			V      int             `json:"v"`
			Params json.RawMessage `json:"params"`
		} `json:"doc"`
		Seed string `json:"seed"`
	}
	b, _ := json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &gr); err != nil {
		t.Fatalf("doc.get payload 解析失败: %v（原文 %s）", err, b)
	}
	if gr.Doc != nil || gr.Seed == "" {
		t.Fatalf("新房间应 doc=null + 种子: %s", b)
	}

	// 第二连接先行挂上，等广播
	ws2 := dialWS(t)
	joinRoom(t, ws2, room, "cartographer")

	// doc.put 回写（模拟首客户端生成完成后上行）
	doc := map[string]any{
		"v":      1,
		"params": map[string]any{"seed": gr.Seed, "width": 1024, "height": 640, "landRatio": 0.36, "naming": "auto", "settlements": false},
	}
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "cartographer", "op": "doc.put", "reqId": 3,
		"payload": map[string]any{"doc": doc},
	})
	m = envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("doc.put errCode=%v err=%v", m["errCode"], m["err"])
	}

	// 广播：另一成员收到 FlagPush doc.put，带权威 by
	m2 := envReadWithOp(t, ws2, "doc.put", 5*time.Second)
	if code, _ := m2["errCode"].(float64); code != 0 {
		t.Fatalf("广播 errCode=%v", m2["errCode"])
	}
	var broad map[string]any
	bb, _ := json.Marshal(m2["payload"])
	if err := json.Unmarshal(bb, &broad); err != nil {
		t.Fatalf("广播 payload 解析失败: %v（原文 %s）", err, bb)
	}
	if broad["by"] == nil || broad["doc"] == nil {
		t.Fatalf("广播应带 doc/by: %s", bb)
	}

	// 重连（新 Handler 实例）读回：持久化 + 装载链路
	ws3 := dialWS(t)
	joinRoom(t, ws3, room, "cartographer")
	envWrite(t, ws3, map[string]any{
		"v": 1, "flags": 1, "feature": "cartographer", "op": "doc.get", "reqId": 4, "payload": map[string]any{},
	})
	m = envRead(t, ws3)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("回读 doc.get errCode=%v", m["errCode"])
	}
	var gr2 struct {
		Doc *struct {
			Params struct {
				Seed string `json:"seed"`
			} `json:"params"`
		} `json:"doc"`
		Seed string `json:"seed"`
	}
	b, _ = json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &gr2); err != nil {
		t.Fatalf("回读 payload 解析失败: %v（原文 %s）", err, b)
	}
	if gr2.Doc == nil || gr2.Doc.Params.Seed != gr.Seed {
		t.Fatalf("回读文档种子应一致: %s（want %s）", b, gr.Seed)
	}
}

// envReadWithOp：读到指定 op 的下一帧（跳过无关帧），超时 fail。
func envReadWithOp(t *testing.T, ws *websocket.Conn, op string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		rctx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		var m map[string]any
		err := wsjson.Read(rctx, ws, &m)
		cancel()
		if err != nil {
			t.Fatalf("等待 op=%s: %v", op, err)
		}
		if mop, _ := m["op"].(string); mop == op {
			return m
		}
	}
}
