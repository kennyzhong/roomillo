package e2e

// procedural_terrains 端到端冒烟（对运行中的 bin/roomillo-server.exe）：
// 登录 → dialWS → join type=procedural_terrains → ping / state.put（合成最小
// .ptrterrain 项目文档，服务端 opaque JSON 只验合法性与 4MiB 上界）/ state.get
// 往返断言零 errCode 且文档逐字节一致。写穿落盘与重启水合由浏览器场景人工验收
// （README P1 节）。服务器未启动自动 Skip。

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestProceduralTerrainsSmoke(t *testing.T) {
	ws := dialWS(t)
	// e2e 专用房间：与真实房间 terrain-studio-1 隔离——state.put 是房间级
	// 覆盖，共用房间会把 fixture 文档写进真实存档（2026-11-18 实踩）。
	joinRoom(t, ws, "terrain-studio-e2e-1", "procedural_terrains")

	// ping 往返
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "procedural_terrains", "op": "ping", "reqId": 1,
		"payload": map[string]any{"msg": "e2e-smoke"},
	})
	m := envReadUntilReqID(t, ws, 1, nil)
	if m["errCode"] != nil {
		t.Fatalf("ping errCode=%v err=%v", m["errCode"], m["err"])
	}
	payload := m["payload"].(map[string]any)
	if payload["msg"] != "e2e-smoke" {
		t.Fatalf("ping 回声不符: %v", payload)
	}
	if payload["by"] == "" {
		t.Fatalf("ping 应答缺 by 身份")
	}

	// state.put：合成最小合法项目文档（服务端不解构，只验 JSON 合法性 + 上界）
	doc := map[string]any{
		"schemaVersion": 3,
		"id":            "e2e-fixture-project",
		"metadata": map[string]any{
			"name": "e2e smoke project", "created": "2026-11-18T00:00:00.000Z",
			"modified": "2026-11-18T00:00:00.000Z",
		},
		"terrain": map[string]any{"editorMode": "procedural", "params": map[string]any{"seed": 61985095}},
	}
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "procedural_terrains", "op": "state.put", "reqId": 2,
		"payload": map[string]any{"v": 1, "doc": doc},
	})
	m = envReadUntilReqID(t, ws, 2, nil)
	if m["errCode"] != nil {
		t.Fatalf("state.put errCode=%v err=%v", m["errCode"], m["err"])
	}

	// state.get：文档往返一致（opaque RawMessage 语义 = JSON 等价即可）
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "procedural_terrains", "op": "state.get", "reqId": 3,
	})
	m = envReadUntilReqID(t, ws, 3, nil)
	if m["errCode"] != nil {
		t.Fatalf("state.get errCode=%v err=%v", m["errCode"], m["err"])
	}
	got := m["payload"].(map[string]any)["doc"]
	if got == nil {
		t.Fatalf("state.get doc 为空")
	}
	a, _ := json.Marshal(doc)
	b, _ := json.Marshal(got)
	if !bytes.Equal(canonicalJSON(t, a), canonicalJSON(t, b)) {
		t.Fatalf("文档往返不一致:\n want=%s\n got=%s", a, b)
	}
}

// canonicalJSON 做键序无关比较（Go map marshal 键序稳定但两侧来源不同结构）。
func canonicalJSON(t *testing.T, b []byte) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("canonicalJSON: %v", err)
	}
	out, _ := json.Marshal(v)
	return out
}
