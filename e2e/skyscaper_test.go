package e2e

// sky_scaper 端到端冒烟（对运行中的 bin/roomillo-server.exe）：
//   单成员链路（TestSkyScaperSmoke）：join → ping 往返 → state.get 默认快照
//   （starter 418）→ world.apply 放置/移除 → env.set + 形状防御。
//   双成员协作（TestSkyScaperCollab）：A 修改 → B 快照可见；B 修改 → A 收
//   FlagPush 广播（带权威 by）。
// 帧序注意（host remote.go「全员扇出（含发起者）」）：mutating op 的推送帧
// （flags=4，无 reqId）先于应答帧到达发起者——读应答须按 reqId 排水（oskar
// ogRequest 同款）。服务器未启动自动 Skip（沿用 smoke_test.go 惯例）。

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var ssReqID int

// ssRequest 发 op 并**按 reqId 排水**读应答：中途到达的其他帧（含本成员自回声
// 广播 FlagPush）逐帧丢弃，直到命中 reqId。
func ssRequest(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	ssReqID++
	id := ssReqID
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "sky_scaper", "op": op, "reqId": id,
		"payload": payload,
	})
	for {
		m := envRead(t, ws)
		if rid, _ := m["reqId"].(float64); rid == float64(id) {
			if code, _ := m["errCode"].(float64); code != 0 {
				t.Fatalf("%s 失败: %v", op, m)
			}
			return m
		}
		// 否则是推送/杂帧——丢弃继续读
	}
}

func ssSnapshot(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	p, _ := m["payload"].(map[string]any)
	snap, _ := p["snapshot"].(map[string]any)
	if snap == nil {
		t.Fatalf("state.get 应返回 snapshot: %v", m)
	}
	return snap
}

func TestSkyScaperSmoke(t *testing.T) {
	// 每次运行用新房间：快照写穿会让同名房间带着上次的状态（那是特性不是 bug）
	room := fmt.Sprintf("sky_scaper-smoke-%d", time.Now().UnixNano())
	ws := dialWS(t)
	joinRoom(t, ws, room, "sky_scaper")

	// ping 往返
	m := ssRequest(t, ws, "ping", map[string]any{"msg": "e2e-smoke"})
	var p struct {
		Msg string `json:"msg"`
		At  int64  `json:"at"`
	}
	b, _ := json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &p); err != nil || p.Msg != "e2e-smoke" || p.At == 0 {
		t.Fatalf("ping 往返内容不符: %s", b)
	}

	// state.get：新房间 → 服务端默认快照（starter 418）
	snap := ssSnapshot(t, ssRequest(t, ws, "state.get", nil))
	if seed, _ := snap["worldSeed"].(float64); seed != 418 {
		t.Fatalf("默认快照 worldSeed 应为 418: %v", snap["worldSeed"])
	}
	occ, _ := snap["occupancy"].([]any)
	if len(occ) != 1 {
		t.Fatalf("默认快照应有 1 个占用点: %v", occ)
	}

	// world.apply：放置两层
	ssRequest(t, ws, "world.apply", map[string]any{"edits": []any{
		map[string]any{"cellId": "c1_0", "level": 0, "color": 2},
		map[string]any{"cellId": "c1_0", "level": 1, "color": 1},
	}})

	// 移除一层（color null）
	ssRequest(t, ws, "world.apply", map[string]any{"edits": []any{
		map[string]any{"cellId": "c1_0", "level": 1, "color": nil},
	}})

	// state.get 复核：c1_0@0 存在 color=2，c1_0@1 已移除
	snap = ssSnapshot(t, ssRequest(t, ws, "state.get", nil))
	occ, _ = snap["occupancy"].([]any)
	saw0, saw1 := false, false
	for _, o := range occ {
		om, _ := o.(map[string]any)
		if om["cellId"] != "c1_0" {
			continue
		}
		switch lv, _ := om["level"].(float64); lv {
		case 0:
			if cl, _ := om["color"].(float64); cl != 2 {
				t.Fatalf("c1_0@0 应 color=2: %v", om)
			}
			saw0 = true
		case 1:
			saw1 = true
		}
	}
	if !saw0 || saw1 {
		t.Fatalf("c1_0 应仅剩 level 0（color=2）: %v", occ)
	}

	// env.set：合法 + 非法形状防御
	ssRequest(t, ws, "env.set", map[string]any{"time": "night", "weather": "rain"})
	ssReqID++
	id := ssReqID
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "sky_scaper", "op": "env.set", "reqId": id,
		"payload": map[string]any{"time": "noon", "weather": "rain"},
	})
	m = envRead(t, ws)
	if code, _ := m["errCode"].(float64); code == 0 {
		t.Fatalf("非法 time 应被拒绝: %v", m)
	}
}

func TestSkyScaperCollab(t *testing.T) {
	room := fmt.Sprintf("sky_scaper-collab-%d", time.Now().UnixNano())
	wsA := dialWS(t)
	joinRoom(t, wsA, room, "sky_scaper")
	wsB := dialWS(t)
	joinRoom(t, wsB, room, "sky_scaper")

	// A：state.get（新房间默认快照）+ 放置两层
	ssSnapshot(t, ssRequest(t, wsA, "state.get", nil))
	ssRequest(t, wsA, "world.apply", map[string]any{"edits": []any{
		map[string]any{"cellId": "c2_1", "level": 0, "color": 3},
		map[string]any{"cellId": "c2_1", "level": 1, "color": 3},
	}})

	// B：state.get → 看到 A 的修改
	snap := ssSnapshot(t, ssRequest(t, wsB, "state.get", nil))
	occ, _ := snap["occupancy"].([]any)
	n := 0
	for _, o := range occ {
		om, _ := o.(map[string]any)
		if om["cellId"] == "c2_1" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("B 应看到 A 的 c2_1 两层: %v", occ)
	}

	// B：env.set → A 收 FlagPush 广播（带权威 by；B 的自回声已被 ssRequest 排水）
	ssRequest(t, wsB, "env.set", map[string]any{"time": "sunset", "weather": "cloudy"})
	m := envRead(t, wsA)
	if m["op"] != "env.set" {
		t.Fatalf("A 应收到 B 的 env.set 广播: %v", m)
	}
	if fl, _ := m["flags"].(float64); fl != 4 {
		t.Fatalf("广播应为 FlagPush(4): %v", m)
	}
	pl, _ := m["payload"].(map[string]any)
	if pl["time"] != "sunset" || pl["by"] == "" {
		t.Fatalf("广播应带 time/by: %v", pl)
	}
}
