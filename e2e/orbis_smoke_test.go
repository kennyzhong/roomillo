package e2e

// orbis 端到端冒烟（对运行中的 bin/roomillo-server.exe）：
// 登录 → dialWS → join type=orbis → ping / state.put（合成 telluric-civilization
// v7 直通快照）/ state.get 往返断言零 errCode + 写穿重启水合由重启场景人工验收
// （合成快照不含可水合 sim，客户端水合走 UI 验收）。服务器未启动自动 Skip。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// orbisSaveFixture 合成最小合法快照（format/version/engine/parameters.seed/simulation 全过校验）。
func orbisSaveFixture(seed string) map[string]any {
	return map[string]any{
		"format":  "telluric-civilization",
		"version": 7,
		"engine":  "9.0.0",
		"parameters": map[string]any{
			"seed": seed, "plates": 12, "continents": 5, "islands": 1.0,
			"volcanism": 1.0, "temperature": 0, "aridity": 1.0,
		},
		"options":    map[string]any{"realms": 12, "conflict": 1.0, "historySeed": "First-dawn"},
		"simulation": map[string]any{"year": 431, "seed": seed, "options": map[string]any{"historySeed": "First-dawn"}},
		"note":       "e2e fixture",
		"seed":       seed,
		"year":       431,
	}
}

// envReadUntilReqID 排水读帧：跳过无 reqId 的广播帧（可选捕获到最后一条 meta），
// 直到拿到目标 reqId 的应答帧。
func envReadUntilReqID(t *testing.T, ws *websocket.Conn, want float64, meta *map[string]any) map[string]any {
	t.Helper()
	for {
		m := envRead(t, ws)
		rid, has := m["reqId"].(float64)
		if !has {
			if meta != nil {
				*meta = m["payload"].(map[string]any)
			}
			continue
		}
		if rid == want {
			return m
		}
	}
}

func TestOrbisSmoke(t *testing.T) {
	ws := dialWS(t)
	joinRoom(t, ws, "orbis-1", "orbis")

	// ping 往返
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "orbis", "op": "ping", "reqId": 1,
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
	if err := json.Unmarshal(b, &p); err != nil || p.Msg != "e2e-smoke" || p.At == 0 {
		t.Fatalf("ping 往返内容不符: %s（err=%v）", b, err)
	}

	// state.put：合成快照入权威。host 广播含发起者（sky_scaper 实测同款），
	// meta 广播帧（无 reqId）可能先于应答帧到达——按 reqId 排水。
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "orbis", "op": "state.put", "reqId": 2,
		"payload": map[string]any{"snapshot": orbisSaveFixture("E2E-Smoke-47")},
	})
	var sawMeta map[string]any
	m = envReadUntilReqID(t, ws, 2, &sawMeta)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("state.put errCode=%v err=%v", m["errCode"], m["err"])
	}
	var put struct {
		OK      bool  `json:"ok"`
		SavedAt int64 `json:"savedAt"`
	}
	b, _ = json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &put); err != nil || !put.OK || put.SavedAt == 0 {
		t.Fatalf("state.put 应答不符: %s（err=%v）", b, err)
	}
	// meta 广播（不带货）：by/seed/year 三件套
	if sawMeta == nil {
		t.Fatalf("未收到 state.put meta 广播帧")
	}
	metaB, _ := json.Marshal(sawMeta)
	var meta struct {
		By   string `json:"by"`
		Seed string `json:"seed"`
		Year int    `json:"year"`
		Snap map[string]any `json:"snapshot"`
	}
	if err := json.Unmarshal(metaB, &meta); err != nil || meta.Seed != "E2E-Smoke-47" || meta.Year != 431 || meta.By == "" {
		t.Fatalf("meta 广播内容不符: %s（err=%v）", metaB, err)
	}
	if meta.Snap != nil {
		t.Fatalf("meta 广播不应携带快照本体: %s", metaB)
	}

	// state.get：读回快照，关键字段逐一对账
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "orbis", "op": "state.get", "reqId": 3, "payload": map[string]any{},
	})
	m = envReadUntilReqID(t, ws, 3, nil)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("state.get errCode=%v err=%v", m["errCode"], m["err"])
	}
	var get struct {
		Snapshot *struct {
			Format     string `json:"format"`
			Version    int    `json:"version"`
			Engine     string `json:"engine"`
			Seed       string `json:"seed"`
			Year       int    `json:"year"`
			SavedAt    int64  `json:"savedAt"`
			Parameters struct {
				Seed string `json:"seed"`
			} `json:"parameters"`
			Simulation struct {
				Year int `json:"year"`
			} `json:"simulation"`
		} `json:"snapshot"`
	}
	b, _ = json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &get); err != nil {
		t.Fatalf("state.get payload 解析失败: %v（原文 %s）", err, b)
	}
	if get.Snapshot == nil {
		t.Fatalf("state.get 快照为空")
	}
	s := get.Snapshot
	if s.Format != "telluric-civilization" || s.Version != 7 || s.Engine != "9.0.0" ||
		s.Parameters.Seed != "E2E-Smoke-47" || s.Simulation.Year != 431 ||
		s.Seed != "E2E-Smoke-47" || s.Year != 431 || s.SavedAt == 0 {
		t.Fatalf("快照对账不符: %s", b)
	}
	if !strings.Contains(string(b), `"seed":"E2E-Smoke-47"`) {
		t.Fatalf("冗余 meta seed 缺失")
	}
}

// TestOrbisHydration 重启水合：**先跑过 TestOrbisSmoke 并重启 server 后执行**——
// 只做 state.get，断言写穿落盘的快照跨进程重启仍在（Handler Init loadSnapshot）。
func TestOrbisHydration(t *testing.T) {
	ws := dialWS(t)
	joinRoom(t, ws, "orbis-1", "orbis")

	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "orbis", "op": "state.get", "reqId": 1, "payload": map[string]any{},
	})
	m := envReadUntilReqID(t, ws, 1, nil)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("state.get errCode=%v err=%v", m["errCode"], m["err"])
	}
	var get struct {
		Snapshot *struct {
			Seed string `json:"seed"`
			Year int    `json:"year"`
		} `json:"snapshot"`
	}
	b, _ := json.Marshal(m["payload"])
	if err := json.Unmarshal(b, &get); err != nil {
		t.Fatalf("payload 解析失败: %v（原文 %s）", err, b)
	}
	if get.Snapshot == nil || get.Snapshot.Seed != "E2E-Smoke-47" || get.Snapshot.Year != 431 {
		t.Fatalf("重启水合对账不符（无快照或 seed/year 不对）: %s", b)
	}
}
