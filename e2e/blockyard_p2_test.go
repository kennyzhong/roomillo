package e2e

// blockyard P2 协作/存档冒烟（对运行中的 bin/roomillo-server.exe）：
// 双成员 + 权威快照 + op 广播一致性。
//   A join → state.get（新房间落 Seeded=false 默认快照）
//   A state.put 播种岛屿（模拟首客户端回写）→ edits.apply 放方块/改地形 → sun.set
//   B join → state.get → 应看到 A 的全部修改（base64 数组解码断言）
//   B edits.apply → A 应收到 FlagPush 广播（带权威 by）
// 服务器未启动自动 Skip。

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var byReqID int

// fnum：宽容取数字字段（缺字段/类型不符返回 0 之外的哨兵，避免断言 panic）。
func fnum(m map[string]any, k string) float64 {
	if v, ok := m[k].(float64); ok {
		return v
	}
	return -1
}

// byRequest 发 op 并按 reqId 排水读应答（中途到达的广播帧 FlagPush 逐帧丢弃）。
func byRequest(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	byReqID++
	id := byReqID
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "blockyard", "op": op, "reqId": id,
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

func TestBlockyardP2Collab(t *testing.T) {
	// 房间名带时间戳：本测试验证「新房间播种流」，必须真新房间——500ms 防抖
	// 会把上一轮的快照写穿落盘，固定房名重跑会拿到持久化态（oskar 用绝对值
	// 断言没踩到；这里第一断言就是 Seeded=false）。
	room := fmt.Sprintf("blockyard-p2-%d", time.Now().UnixMilli())
	wsA := dialWS(t)
	joinRoom(t, wsA, room, "blockyard")
	wsB := dialWS(t)
	joinRoom(t, wsB, room, "blockyard")

	// ping（P1 自证保留）
	byRequest(t, wsA, "ping", map[string]any{"msg": "p2"})

	// A 拉快照（新房间 → 服务端默认快照 Seeded=false + 随机 seed）
	m := byRequest(t, wsA, "state.get", nil)
	p, _ := m["payload"].(map[string]any)
	snapA, _ := p["snapshot"].(map[string]any)
	if snapA == nil {
		t.Fatal("state.get 应返回 snapshot")
	}
	if seeded, _ := snapA["seeded"].(bool); seeded {
		t.Fatalf("新房间应 Seeded=false: %v", snapA)
	}
	seedA, _ := snapA["gridSeed"].(float64)
	if seedA <= 0 {
		t.Fatalf("默认快照 gridSeed 非法: %v", snapA)
	}

	// A 播种岛屿（4 格）+ 放方块 + 翻地形 + 拨太阳
	terrain := []byte{0, 0, 0, 0}
	filled := make([]byte, 16) // 4 cells × uint32 LE
	binary.LittleEndian.PutUint32(filled[4:], 1<<2)
	colors := make([]byte, 4*24)
	colors[1*24+2] = 5
	terrain[2] = 1
	byRequest(t, wsA, "state.put", map[string]any{
		"snapshot": map[string]any{
			"v": 1, "seeded": true, "gridSeed": int64(seedA),
			"timeOfDay": 0.42, "sunAzimuth": 0.25,
			"terrain": base64.StdEncoding.EncodeToString(terrain),
			"filled":  base64.StdEncoding.EncodeToString(filled),
			"colors":  base64.StdEncoding.EncodeToString(colors),
		},
	})
	byRequest(t, wsA, "edits.apply", map[string]any{
		"edits": []map[string]any{
			{"k": "v", "c": 1, "l": 3, "a": 7}, // 再放一块（调色板第 7 色）
			{"k": "t", "c": 3, "a": 1},         // cell3 抬成陆地
		},
	})
	byRequest(t, wsA, "sun.set", map[string]any{"t": 0.9, "az": 0.1}) // 拨到夜

	// B 拉快照 → 看到 A 的全部修改
	m = byRequest(t, wsB, "state.get", nil)
	p, _ = m["payload"].(map[string]any)
	snapB, _ := p["snapshot"].(map[string]any)
	if snapB == nil {
		t.Fatal("B state.get 应返回 snapshot")
	}
	if seeded, _ := snapB["seeded"].(bool); !seeded {
		t.Fatal("B 应看到 Seeded=true（A 已播种）")
	}
	if snapB["gridSeed"].(float64) != seedA {
		t.Fatalf("B 应看到 A 的 gridSeed: %v vs %v", snapB["gridSeed"], seedA)
	}
	if td, _ := snapB["timeOfDay"].(float64); td != 0.9 {
		t.Fatalf("B 应看到 timeOfDay=0.9: %v", snapB["timeOfDay"])
	}
	terrainB, _ := base64.StdEncoding.DecodeString(snapB["terrain"].(string))
	filledB, _ := base64.StdEncoding.DecodeString(snapB["filled"].(string))
	colorsB, _ := base64.StdEncoding.DecodeString(snapB["colors"].(string))
	if len(terrainB) != 4 || len(filledB) != 16 || len(colorsB) != 96 {
		t.Fatalf("B 数组长度不符: t=%d f=%d c=%d", len(terrainB), len(filledB), len(colorsB))
	}
	if got := binary.LittleEndian.Uint32(filledB[4:]); got != (1<<2)|(1<<3) {
		t.Fatalf("B 应看到 cell1 mask=12: %d", got)
	}
	if terrainB[2] != 1 || terrainB[3] != 1 {
		t.Fatalf("B 应看到 cell2/cell3 为陆: %v", terrainB)
	}
	if colorsB[1*24+2] != 5 || colorsB[1*24+3] != 7 {
		t.Fatalf("B 应看到 colors: %v %v", colorsB[1*24+2], colorsB[1*24+3])
	}

	// B 放方块 → A 应收到 FlagPush 广播（带权威 by）
	byRequest(t, wsB, "edits.apply", map[string]any{
		"edits": []map[string]any{{"k": "v", "c": 2, "l": 0, "a": 3}},
	})
	m = envRead(t, wsA)
	if m["op"] != "edits.apply" {
		t.Fatalf("A 应收到 B 的 edits.apply 广播: %v", m)
	}
	if fl, _ := m["flags"].(float64); fl != 4 {
		t.Fatalf("广播应为 FlagPush(4): %v", m)
	}
	pl, _ := m["payload"].(map[string]any)
	eds, _ := pl["edits"].([]any)
	if len(eds) != 1 || pl["by"] == "" {
		t.Fatalf("广播应带 edits/by: %v", pl)
	}
	ed0, _ := eds[0].(map[string]any)
	if ed0["k"] != "v" || fnum(ed0, "c") != 2 || fnum(ed0, "l") != 0 || fnum(ed0, "a") != 3 {
		t.Fatalf("广播编辑内容不符: %v", ed0)
	}

	// B 的 a=0（调色板第 0 色）与 a 缺失（移除）可区分——wire 契约关键点
	byRequest(t, wsB, "edits.apply", map[string]any{
		"edits": []map[string]any{
			{"k": "v", "c": 2, "l": 1, "a": 0}, // 放色 0
			{"k": "v", "c": 2, "l": 0, "a": nil}, // 移除 level0
		},
	})
	m = byRequest(t, wsB, "state.get", nil)
	p, _ = m["payload"].(map[string]any)
	snapB2, _ := p["snapshot"].(map[string]any)
	filledB2, _ := base64.StdEncoding.DecodeString(snapB2["filled"].(string))
	if got := binary.LittleEndian.Uint32(filledB2[8:]); got != 1<<1 {
		t.Fatalf("cell2 应只剩 level1（level0 被移除，level1 色值为 0 仍在）: %d", got)
	}
	colorsB2, _ := base64.StdEncoding.DecodeString(snapB2["colors"].(string))
	if colorsB2[2*24+1] != 0 {
		t.Fatalf("cell2 level1 色应为 0（合法调色板首色）: %d", colorsB2[2*24+1])
	}

	// 快照可 JSON roundtrip（存档链路间接自证）
	if _, err := json.Marshal(snapB2); err != nil {
		t.Fatalf("快照不可序列化: %v", err)
	}
}
