package e2e

// yoresee 端到端冒烟（对运行中的 bin/roomillo-server.exe，smoke_test.go 惯例
// 自动 Skip）：
//   TestYoreseeDocsSmoke —— 注册房间 docs.create/list/rename/delete。
//   TestYoreseeCollab —— 双成员 Yjs 协同：A yjs.update（ygo 造真实 update）→
//     A 收自回声（FlagPush，全员扇出含发起者）；B join + yjs.sync（sv 空）→
//     差量=全内容；已同步后二次 sync 幂等；A 二次编辑 → B 实时收 push；
//     awareness 快照随 sync 应答。进程重启水合由插件单测覆盖（store round-trip），
//     此处不重复（e2e 不控服务器进程生命周期）。
//
// 帧序注意（host 全员扇出）：yjs.update 无应答帧（fire-and-forget），读帧按
// op 过滤；请求型 op 用 yoreseeRequest 按 reqId 排水（ssRequest 同款）。

import (
	"os"
	"path/filepath"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/reearth/ygo/crdt"
)

var yrReqID int

// yoreseeRequest 发请求型 op 并按 reqId 排水读应答（推送/自回声逐帧丢弃）。
func yoreseeRequest(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	yrReqID++
	id := yrReqID
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "yoresee", "op": op, "reqId": id,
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
	}
}

// yoreseeReadPush 读到指定 op 的 FlagPush 帧（跳过其他帧）。
func yoreseeReadPush(t *testing.T, ws *websocket.Conn, op string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m := envRead(t, ws)
		if mop, _ := m["op"].(string); mop == op {
			return m
		}
	}
	t.Fatalf("等待 push %s 超时", op)
	return nil
}

// ygoClient 模拟一个 yjs 客户端（编辑 Y.Text('content')）。
type ygoClient struct {
	doc  *crdt.Doc
	text *crdt.YText
}

func newYgoClient() *ygoClient {
	d := crdt.New()
	return &ygoClient{doc: d, text: d.GetText("content")}
}

func (c *ygoClient) insertAt(index int, s string) {
	c.doc.Transact(func(txn *crdt.Transaction) { c.text.Insert(txn, index, s, nil) })
}

func (c *ygoClient) updateB64() string {
	return base64.StdEncoding.EncodeToString(c.doc.EncodeStateAsUpdate())
}

func (c *ygoClient) svB64() string {
	return base64.StdEncoding.EncodeToString(crdt.EncodeStateVectorV1(c.doc))
}

func (c *ygoClient) applyB64(s string) {
	if s == "" {
		return
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	if err := c.doc.ApplyUpdate(b); err != nil {
		panic(err)
	}
}

func (c *ygoClient) text_() string { return c.text.ToString() }

func TestYoreseeDocsSmoke(t *testing.T) {
	ws := dialWS(t)
	joinRoom(t, ws, "yoresee-registry", "yoresee")

	// create → 24 位 id
	m := yoreseeRequest(t, ws, "docs.create", map[string]any{"title": "e2e-doc", "type": "markdown", "creator": "smoke"})
	var cr struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	b, _ := json.Marshal(m)
	if err := json.Unmarshal(b, &cr); err != nil || len(cr.Payload.ID) != 24 {
		t.Fatalf("docs.create 应返回 24 位 id: %s", b)
	}
	id := cr.Payload.ID

	// list 包含
	m = yoreseeRequest(t, ws, "docs.list", nil)
	b, _ = json.Marshal(m)
	if !strings.Contains(string(b), id) {
		t.Fatalf("docs.list 应含新文档: %s", b)
	}

	// rename
	yoreseeRequest(t, ws, "docs.rename", map[string]any{"id": id, "title": "e2e-doc-2"})
	m = yoreseeRequest(t, ws, "docs.list", nil)
	b, _ = json.Marshal(m)
	if !strings.Contains(string(b), "e2e-doc-2") {
		t.Fatalf("rename 未生效: %s", b)
	}

	// delete → list 不再包含
	yoreseeRequest(t, ws, "docs.delete", map[string]any{"id": id})
	m = yoreseeRequest(t, ws, "docs.list", nil)
	b, _ = json.Marshal(m)
	if strings.Contains(string(b), id) {
		t.Fatalf("delete 未生效: %s", b)
	}

	ws.Close(websocket.StatusNormalClosure, "")
}

func TestYoreseeCollab(t *testing.T) {
	// 建文档
	wsReg := dialWS(t)
	joinRoom(t, wsReg, "yoresee-registry", "yoresee")
	m := yoreseeRequest(t, wsReg, "docs.create", map[string]any{"title": "collab-e2e", "type": "markdown", "creator": "smoke"})
	var cr struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	b, _ := json.Marshal(m)
	if err := json.Unmarshal(b, &cr); err != nil {
		t.Fatalf("docs.create: %s", b)
	}
	docID := cr.Payload.ID

	// A 编辑并上行（fire-and-forget，无应答帧）
	wsA := dialWS(t)
	joinRoom(t, wsA, docID, "yoresee")
	a := newYgoClient()
	a.insertAt(0, "hello")
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "yoresee", "op": "yjs.update",
		"payload": map[string]any{"u": a.updateB64()},
	})
	// A 收自回声（echo-all）
	echo := yoreseeReadPush(t, wsA, "yjs.update")
	var ep struct {
		Payload struct {
			U string `json:"u"`
		} `json:"payload"`
	}
	b, _ = json.Marshal(echo)
	_ = json.Unmarshal(b, &ep)
	if eb, err := base64.StdEncoding.DecodeString(ep.Payload.U); err != nil || len(eb) == 0 {
		t.Fatalf("自回声 update 不可解: %s", b)
	}

	// B 迟到加入：sync（sv 空 = 全量）→ 差量 + awareness 快照
	wsB := dialWS(t)
	joinRoom(t, wsB, docID, "yoresee")
	clientB := newYgoClient()
	mb := yoreseeRequest(t, wsB, "yjs.sync", map[string]any{"sv": ""})
	var pb struct {
		Payload struct {
			Diff      string `json:"diff"`
			Awareness string `json:"awareness"`
		} `json:"payload"`
	}
	b, _ = json.Marshal(mb)
	if err := json.Unmarshal(b, &pb); err != nil || pb.Payload.Diff == "" {
		t.Fatalf("yjs.sync 应答缺 diff: %s", b)
	}
	clientB.applyB64(pb.Payload.Diff)
	if got := clientB.text_(); got != "hello" {
		t.Fatalf("B sync 后内容=%q, want hello", got)
	}
	if pb.Payload.Awareness == "" {
		t.Fatalf("yjs.sync 应答应带 awareness 快照")
	}

	// 已同步客户端二次 sync：幂等
	mb = yoreseeRequest(t, wsB, "yjs.sync", map[string]any{"sv": clientB.svB64()})
	var pb2 struct {
		Payload struct {
			Diff string `json:"diff"`
		} `json:"payload"`
	}
	b, _ = json.Marshal(mb)
	_ = json.Unmarshal(b, &pb2)
	clientB.applyB64(pb2.Payload.Diff)
	if got := clientB.text_(); got != "hello" {
		t.Fatalf("幂等 sync 改变内容: %q", got)
	}

	// A 续写 → B 实时收 push
	a.insertAt(5, " world")
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "yoresee", "op": "yjs.update",
		"payload": map[string]any{"u": a.updateB64()},
	})
	push2 := yoreseeReadPush(t, wsB, "yjs.update")
	var ep2 struct {
		Payload struct {
			U string `json:"u"`
		} `json:"payload"`
	}
	b, _ = json.Marshal(push2)
	_ = json.Unmarshal(b, &ep2)
	clientB.applyB64(ep2.Payload.U)
	if got := clientB.text_(); got != "hello world" {
		t.Fatalf("B 实时合并=%q, want hello world", got)
	}

	// 收尾：删文档（顺带覆盖 doc.deleted 扇出路径不炸）
	yoreseeRequest(t, wsReg, "docs.delete", map[string]any{"id": docID})
	for _, c := range []*websocket.Conn{wsReg, wsA, wsB} {
		c.Close(websocket.StatusNormalClosure, "")
	}
}

// TestYoreseeRestartHydration —— D6 重启水合验收（两阶段，默认 Skip 不进 smoke）：
//   阶段 1（YORESEE_E2E_PHASE=1）：建固定标题文档 + 写入 persist-me → 记录 id 到
//     testdata/yoresee-restart-id.txt，然后 Skip（提示重启服务器）。
//   阶段 2（YORESEE_E2E_PHASE=2）：重启服务器后重跑 → 读 id → join → sync →
//     断言内容仍在 → 清场删文档。
// 手动驱动：phase1 → kill+重启 bin/roomillo-server.exe → phase2。
func TestYoreseeRestartHydration(t *testing.T) {
	phase := os.Getenv("YORESEE_E2E_PHASE")
	if phase != "1" && phase != "2" {
		t.Skip("设 YORESEE_E2E_PHASE=1|2 两阶段手动跑（见注释）")
	}
	marker := filepath.Join("testdata", "yoresee-restart-id.txt")

	ws := dialWS(t)
	joinRoom(t, ws, "yoresee-registry", "yoresee")
	wsDoc := dialWS(t)

	if phase == "1" {
		m := yoreseeRequest(t, ws, "docs.create", map[string]any{"title": "restart-e2e", "type": "markdown", "creator": "smoke"})
		var cr struct {
			Payload struct {
				ID string `json:"id"`
			} `json:"payload"`
		}
		b, _ := json.Marshal(m)
		if err := json.Unmarshal(b, &cr); err != nil || len(cr.Payload.ID) != 24 {
			t.Fatalf("create: %s", b)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(marker, []byte(cr.Payload.ID), 0o644); err != nil {
			t.Fatal(err)
		}
		joinRoom(t, wsDoc, cr.Payload.ID, "yoresee")
		c := newYgoClient()
		c.insertAt(0, "persist-me")
		envWrite(t, wsDoc, map[string]any{
			"v": 1, "flags": 1, "feature": "yoresee", "op": "yjs.update",
			"payload": map[string]any{"u": c.updateB64()},
		})
		yoreseeReadPush(t, wsDoc, "yjs.update") // 等自回声 = 写穿已发生（广播在 AppendUpdate 之后）
		t.Skipf("阶段1完成：文档 %s 已写入。请 kill 并重启 bin/roomillo-server.exe，然后 YORESEE_E2E_PHASE=2 重跑", cr.Payload.ID)
	}

	// 阶段 2
	idBytes, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("阶段 2 需先跑阶段 1（testdata/yoresee-restart-id.txt 缺失）：%v", err)
	}
	docID := strings.TrimSpace(string(idBytes))
	joinRoom(t, wsDoc, docID, "yoresee")
	clientB := newYgoClient()
	m := yoreseeRequest(t, wsDoc, "yjs.sync", map[string]any{"sv": ""})
	var pb struct {
		Payload struct {
			Diff string `json:"diff"`
		} `json:"payload"`
	}
	b, _ := json.Marshal(m)
	if err := json.Unmarshal(b, &pb); err != nil {
		t.Fatalf("sync: %s", b)
	}
	clientB.applyB64(pb.Payload.Diff)
	if got := clientB.text_(); got != "persist-me" {
		t.Fatalf("重启后水合=%q, want persist-me", got)
	}
	yoreseeRequest(t, ws, "docs.delete", map[string]any{"id": docID})
	_ = os.Remove(marker)
	t.Logf("重启水合验证通过（doc=%s）", docID)
}
