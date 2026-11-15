package e2e

// oskar_grid P2 协作/存档冒烟（对运行中的 bin/roomillo-server.exe）：
// 双成员 + 权威快照 + op 广播一致性。
//   A join → state.get（新房间落默认快照）→ grid.set + corner.set + height.set + map.tile
//   B join → state.get → 应看到 A 的全部修改
//   B corner.set → A 应收到 FlagPush 广播（带权威 by）。
// 服务器未启动自动 Skip。

import (
	"encoding/json"
	"testing"

	"github.com/coder/websocket"
)

var ogReqID int

// ogRequest 发 op 并**按 reqId 排水**读应答：中途到达的其他成员广播帧
//（FlagPush）排队在前是常态（B 晚 join 会先吃到 A 的 op 广播），逐帧丢弃。
func ogRequest(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	ogReqID++
	id := ogReqID
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "oskar_grid", "op": op, "reqId": id,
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
		// 否则是广播/杂帧——丢弃继续读
	}
}

func TestOskarGridP2Collab(t *testing.T) {
	wsA := dialWS(t)
	joinRoom(t, wsA, "oskar_grid-p2-1", "oskar_grid")
	wsB := dialWS(t)
	joinRoom(t, wsB, "oskar_grid-p2-1", "oskar_grid")

	// ping（P1 自证保留）
	ogRequest(t, wsA, "ping", map[string]any{"msg": "p2"})

	// A 拉快照（新房间 → 服务端默认快照）
	m := ogRequest(t, wsA, "state.get", nil)
	p, _ := m["payload"].(map[string]any)
	snapA, _ := p["snapshot"].(map[string]any)
	if snapA == nil {
		t.Fatal("state.get 应返回 snapshot")
	}
	gridA, _ := snapA["grid"].(map[string]any)
	seedA, _ := gridA["seed"].(float64)
	if seedA <= 0 {
		t.Fatalf("默认快照 seed 非法: %v", gridA)
	}

	// A 换 seed + 涂一格 + 3D 堆一块 + 重打一块地图 tile
	ogRequest(t, wsA, "grid.set", map[string]any{
		"seed": 777, "params": map[string]any{"seeder": "hex", "r": 0.1, "rings": 4, "pullRate": 0.3, "nIters": 100},
	})
	ogRequest(t, wsA, "corner.set", map[string]any{"vi": 11, "v": true})
	ogRequest(t, wsA, "height.set", map[string]any{"vi": 5, "h": 3.0})
	ogRequest(t, wsA, "map.tile", map[string]any{"q": 1, "r": 0, "biome": "forest"})

	// B 拉快照 → 看到 A 的全部修改
	m = ogRequest(t, wsB, "state.get", nil)
	p, _ = m["payload"].(map[string]any)
	snapB, _ := p["snapshot"].(map[string]any)
	if snapB == nil {
		t.Fatal("B state.get 应返回 snapshot")
	}
	gridB, _ := snapB["grid"].(map[string]any)
	if gridB["seed"].(float64) != 777 {
		t.Fatalf("B 应看到 A 的 seed 777: %v", gridB)
	}
	cornersB, _ := snapB["corners"].([]any)
	if len(cornersB) <= 11 || cornersB[11] != true {
		t.Fatalf("B 应看到 corner[11]=true: %v", cornersB)
	}
	terrainB, _ := snapB["terrain"].(map[string]any)
	heightsB, _ := terrainB["heights"].([]any)
	if len(heightsB) <= 5 || heightsB[5] != 3.0 {
		t.Fatalf("B 应看到 heights[5]=3: %v", heightsB)
	}
	tilesB, _ := snapB["map"].(map[string]any)["tiles"].(map[string]any)
	if tilesB["1,0"] == nil {
		t.Fatal("B 应看到 map tile 1,0 覆盖")
	}

	// B 发 corner.set → A 应收到 FlagPush 广播（无自回声语义的反向：广播只
	// 到 A；B 自己只有 reqId 应答，已被 ogRequest 消费）。
	ogRequest(t, wsB, "corner.set", map[string]any{"vi": 12, "v": true})
	m = envRead(t, wsA)
	if m["op"] != "corner.set" {
		t.Fatalf("A 应收到 B 的 corner.set 广播: %v", m)
	}
	if fl, _ := m["flags"].(float64); fl != 4 {
		t.Fatalf("广播应为 FlagPush(4): %v", m)
	}
	pl, _ := m["payload"].(map[string]any)
	if pl["vi"].(float64) != 12 || pl["by"] == "" {
		t.Fatalf("广播应带 vi/by: %v", pl)
	}

	// 快照可 JSON roundtrip（存档链路间接自证）
	if _, err := json.Marshal(snapB); err != nil {
		t.Fatalf("快照不可序列化: %v", err)
	}
}
