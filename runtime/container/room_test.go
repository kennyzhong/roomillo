package container_test

// 这份测试是 Room 架构的可执行规格：
// join/leave 入 mailbox 串行处理、apply→广播顺序一致、cursor 追赶、关闭时序。
// 使用内联 ydoc 桩（与 examples/doc 相同的最小契约）——引擎规格自包含，不依赖插件模块。

import (
	"encoding/json"
	"testing"
	"time"

	"roomillo/runtime/container"
	"roomillo/runtime/provider/local"
	"github.com/kennyzhong/roomillo-sdk/types"
)

// ---- 内联桩：ydoc 最小契约 ----

type docState struct {
	updates [][]byte
}

type docPlugin struct {
	ctx  types.RoomContext
	docs map[string]*docState
}

func newDocPlugin() *docPlugin { return &docPlugin{docs: map[string]*docState{}} }

func (p *docPlugin) Name() string                     { return "ydoc" }
func (p *docPlugin) Init(ctx types.RoomContext) error { p.ctx = ctx; return nil }
func (p *docPlugin) Close() error                     { return nil }

func (p *docPlugin) ensure(doc string) *docState {
	d, ok := p.docs[doc]
	if !ok {
		d = &docState{}
		p.docs[doc] = d
	}
	return d
}

func (p *docPlugin) Append(doc string, data []byte) int {
	d := p.ensure(doc)
	d.updates = append(d.updates, data)
	return len(d.updates)
}

func (p *docPlugin) State(doc string, cursor int) ([][]byte, int) {
	d := p.ensure(doc)
	if cursor < 0 || cursor > len(d.updates) {
		cursor = len(d.updates)
	}
	return d.updates[cursor:], len(d.updates)
}

type docFeature struct{ p *docPlugin }

func (f *docFeature) Name() string       { return "doc" }
func (f *docFeature) Requires() []string { return []string{"ydoc"} }
func (f *docFeature) Close() error       { return nil }
func (f *docFeature) Init(_ types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["ydoc"].(*docPlugin)
	if !ok {
		return types.NewStatusError(types.ErrCodeInternal, "ydoc missing")
	}
	f.p = p
	return nil
}

func dataFrame(t *testing.T, doc string, data string) []byte {
	t.Helper()
	return mustDataFrame(doc, data)
}

// mustDataFrame 供 Feature（Actor goroutine）使用：无 testing.T 可依赖。
func mustDataFrame(doc string, data string) []byte {
	b, _ := json.Marshal(map[string]any{"doc": doc, "data": []byte(data)})
	return b
}

func (f *docFeature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "join":
		var req struct {
			Doc    string `json:"doc"`
			Cursor int    `json:"cursor"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "join: need {doc,cursor}")
		}
		updates, next := f.p.State(req.Doc, req.Cursor)
		payload, err := json.Marshal(map[string]any{"updates": updates, "nextSeq": next})
		if err != nil {
			return nil, err
		}
		return &types.Envelope{Ver: types.Ver1, Flags: types.FlagResponse, Feature: "doc", Op: "join", ReqID: env.ReqID, Payload: payload}, nil
	case "apply":
		var req struct {
			Doc  string `json:"doc"`
			Data []byte `json:"data"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "apply: need {doc,data}")
		}
		seq := f.p.Append(req.Doc, req.Data)
		pushPayload, _ := json.Marshal(map[string]any{"doc": req.Doc, "seq": seq, "data": []byte(req.Data)})
		f.p.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: "doc", Op: "update",
			Payload: pushPayload,
		}, from)
		payload, _ := json.Marshal(map[string]any{"seq": seq})
		return &types.Envelope{Ver: types.Ver1, Flags: types.FlagResponse, Feature: "doc", Op: "apply", ReqID: env.ReqID, Payload: payload}, nil
	case "awareness":
		var req struct {
			Doc  string `json:"doc"`
			Data []byte `json:"data"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "awareness: need {doc,data}")
		}
		f.p.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: "doc", Op: "awareness",
			Payload: mustDataFrame(req.Doc, string(req.Data)),
		}, from)
		return nil, nil
	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, "unknown op")
	}
}

// ---- 规格 ----

// fakeSub 是 Subscriber 的最小实现：出站 channel 容量足够大（测试不测慢消费者）。
type fakeSub struct {
	id string
	ch chan types.Envelope
}

func newFake(id string) *fakeSub { return &fakeSub{id: id, ch: make(chan types.Envelope, 32)} }

func (s *fakeSub) ID() string { return s.id }
func (s *fakeSub) Send(env types.Envelope) error {
	select {
	case s.ch <- env:
		return nil
	default:
		return nil // 测试场景不会满
	}
}
func (s *fakeSub) Close() error { return nil }

func waitEnv(t *testing.T, s *fakeSub) types.Envelope {
	t.Helper()
	select {
	case env := <-s.ch:
		return env
	case <-time.After(time.Second):
		t.Fatalf("timeout waiting envelope for %s", s.id)
		return types.Envelope{}
	}
}

func newManager(t *testing.T) *container.RoomManager {
	t.Helper()
	provider := local.New()
	provider.Register("ydoc", func() (types.Plugin, error) { return newDocPlugin(), nil })
	ps := container.NewPluginServer(provider, nil)
	ps.RegisterFeature("doc", func() types.Feature { return &docFeature{} })
	return container.NewManager(ps, nil)
}

func TestRoomCollabFlow(t *testing.T) {
	mgr := newManager(t)
	room, err := mgr.GetOrCreate(container.RoomConfig{
		ID:       "doc-1",
		Plugins:  []container.PluginConfig{{Name: "ydoc"}},
		Features: []string{"doc"},
	})
	if err != nil {
		t.Fatal(err)
	}

	s1, s2 := newFake("c1"), newFake("c2")
	if err := room.Join(s1); err != nil {
		t.Fatal(err)
	}
	if err := room.Join(s2); err != nil {
		t.Fatal(err)
	}

	// mailbox FIFO 保证：下面的 Submit 一定在两个 Join 处理完之后才被处理，
	// 所以广播能到达 s2——这正是 join 入队（而非直接改 map）换来的确定性。
	req1 := types.Envelope{
		Ver: types.Ver1, Flags: types.FlagRequest,
		Feature: "doc", Op: "apply", ReqID: 42,
		Payload: dataFrame(t, "d1", "update-A"),
	}
	if err := room.Submit("c1", req1); err != nil {
		t.Fatal(err)
	}

	// 发送者收到带同 ReqID 的 ack（seq=1）
	ack := waitEnv(t, s1)
	if ack.Flags != types.FlagResponse || ack.ReqID != 42 || ack.ErrCode != 0 {
		t.Fatalf("bad ack: %+v", ack)
	}
	var seqR struct {
		Seq int `json:"seq"`
	}
	if err := json.Unmarshal(ack.Payload, &seqR); err != nil || seqR.Seq != 1 {
		t.Fatalf("bad ack payload: %s", ack.Payload)
	}

	// 其他成员收到 push，且顺序 = 应用顺序
	push := waitEnv(t, s2)
	if push.Op != "update" || push.Flags != types.FlagPush {
		t.Fatalf("expected update push, got %+v", push)
	}
	var fr struct {
		Doc  string `json:"doc"`
		Seq  int    `json:"seq"`
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(push.Payload, &fr); err != nil || fr.Seq != 1 || string(fr.Data) != "update-A" {
		t.Fatalf("bad push payload: %s", push.Payload)
	}

	// 新成员 cursor=0 追赶：收到全部 1 条 update
	s3 := newFake("c3")
	if err := room.Join(s3); err != nil {
		t.Fatal(err)
	}
	joinPayload, _ := json.Marshal(map[string]any{"doc": "d1", "cursor": 0})
	if err := room.Submit("c3", types.Envelope{
		Ver: types.Ver1, Flags: types.FlagRequest,
		Feature: "doc", Op: "join", ReqID: 43, Payload: joinPayload,
	}); err != nil {
		t.Fatal(err)
	}
	resp := waitEnv(t, s3)
	if resp.ReqID != 43 || resp.ErrCode != 0 {
		t.Fatalf("bad join resp: %+v", resp)
	}
	var jr struct {
		Updates [][]byte `json:"updates"`
		NextSeq int      `json:"nextSeq"`
	}
	if err := json.Unmarshal(resp.Payload, &jr); err != nil || len(jr.Updates) != 1 || jr.NextSeq != 1 {
		t.Fatalf("bad join payload: %s", resp.Payload)
	}

	// 第二条 update：s2、s3 都收到 push（顺序一致），s1 收 ack
	req2 := req1
	req2.ReqID = 44
	req2.Payload = dataFrame(t, "d1", "update-B")
	if err := room.Submit("c1", req2); err != nil {
		t.Fatal(err)
	}
	if ack2 := waitEnv(t, s1); ack2.ReqID != 44 {
		t.Fatalf("bad ack2: %+v", ack2)
	}
	for _, s := range []*fakeSub{s2, s3} {
		p := waitEnv(t, s)
		if p.Op != "update" {
			t.Fatalf("%s: expected update push, got %+v", s.id, p)
		}
	}

	// awareness：纯中继，发送者无回复
	if err := room.Submit("c2", types.Envelope{
		Ver: types.Ver1, Flags: types.FlagRequest,
		Feature: "doc", Op: "awareness", Payload: dataFrame(t, "d1", "cursor-info"),
	}); err != nil {
		t.Fatal(err)
	}
	if a := waitEnv(t, s1); a.Op != "awareness" {
		t.Fatalf("expected awareness push to s1, got %+v", a)
	}

	// 关闭时序：Close 返回即清理完成，Submit 之后拒绝
	if err := room.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-room.Done():
	case <-time.After(time.Second):
		t.Fatal("room not closed in time")
	}
	if err := room.Submit("c1", req1); err != types.ErrRoomClosed {
		t.Fatalf("want ErrRoomClosed, got %v", err)
	}
}

func TestFeatureRequiresMissingPlugin(t *testing.T) {
	provider := local.New()
	provider.Register("ydoc", func() (types.Plugin, error) { return newDocPlugin(), nil })
	ps := container.NewPluginServer(provider, nil)
	// 注册依赖 ydoc 的 feature，但房间配置里不给 ydoc —— 注入期必须失败
	ps.RegisterFeature("doc", func() types.Feature { return &docFeature{} })
	mgr := container.NewManager(ps, nil)

	_, err := mgr.GetOrCreate(container.RoomConfig{
		ID:       "bad-room",
		Plugins:  nil,
		Features: []string{"doc"},
	})
	if err == nil {
		t.Fatal("expected error for missing plugin dependency")
	}
}
