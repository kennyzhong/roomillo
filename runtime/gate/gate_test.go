package gate_test

// 端到端走真实 WebSocket：连接 → join 选房 → 信封路由 → 广播/错误码。
// 这是 gate 层的可执行规格。配方为内联桩（引擎层不依赖任何 examples）。

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"roomillo/runtime/container"
	"roomillo/runtime/gate"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ---- 内联 doc 桩配方：apply {doc,data} → 回 ack 并向他人广播 update push ----

type stubDocPlugin struct {
	ctx  types.RoomContext
	seen int
}

func (p *stubDocPlugin) Name() string                    { return "stub-doc" }
func (p *stubDocPlugin) Init(ctx types.RoomContext) error { p.ctx = ctx; return nil }
func (p *stubDocPlugin) Close() error                    { return nil }

type stubDocFeature struct{ p *stubDocPlugin }

func (f *stubDocFeature) Name() string        { return "doc" }
func (f *stubDocFeature) Requires() []string  { return []string{"stub-doc"} }
func (f *stubDocFeature) Close() error        { return nil }
func (f *stubDocFeature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["stub-doc"].(*stubDocPlugin)
	if !ok {
		return types.NewStatusError(types.ErrCodeInternal, "stub-doc missing")
	}
	_ = ctx
	f.p = p
	return nil
}

func (f *stubDocFeature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "apply":
		var req struct {
			Doc  string `json:"doc"`
			Data []byte `json:"data"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "apply: need {doc,data}")
		}
		f.p.seen++
		f.p.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: "doc", Op: "update",
			Payload: []byte(`{"doc":"` + req.Doc + `","seq":` + itoa(f.p.seen) + `}`),
		}, from)
		return &types.Envelope{
			Ver: types.Ver1, Flags: types.FlagResponse,
			Feature: "doc", Op: env.Op, ReqID: env.ReqID,
		}, nil
	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, "unknown op")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func init() {
	spi.Register(spi.Recipe{
		Type: "doc", DisplayName: "doc(stub)", PluginName: "stub-doc", FeatureName: "doc",
		NewPlugin:  func() (types.Plugin, error) { return &stubDocPlugin{}, nil },
		NewFeature: func() types.Feature { return &stubDocFeature{} },
	})
}

// ---- 规格 ----

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	cs := container.NewContainerRoom(spi.NewProvider(), nil)
	srv := httptest.NewServer(gate.New(cs, nil, nil).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func dial(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGateEndToEnd(t *testing.T) {
	srv := newServer(t)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	ctx := context.Background()

	joinRoom := func(c *websocket.Conn, room string) {
		t.Helper()
		join := types.Envelope{
			Ver: types.Ver1, Flags: types.FlagRequest,
			Feature: "container", Op: "join",
			Payload: []byte(`{"room":"` + room + `"}`),
		}
		if err := wsjson.Write(ctx, c, join); err != nil {
			t.Fatal(err)
		}
		var ack types.Envelope
		if err := wsjson.Read(ctx, c, &ack); err != nil {
			t.Fatal(err)
		}
		if ack.ErrCode != 0 || ack.Op != "join" {
			t.Fatalf("bad join ack: %+v", ack)
		}
	}

	c1 := dial(t, wsURL)
	defer c1.Close(websocket.StatusNormalClosure, "")
	joinRoom(c1, "doc-room")

	c2 := dial(t, wsURL)
	defer c2.Close(websocket.StatusNormalClosure, "")
	joinRoom(c2, "doc-room")

	// c1 apply → c1 收 ack（ReqID 对应），c2 收 update push
	apply := types.Envelope{
		Ver: types.Ver1, Flags: types.FlagRequest,
		Feature: "doc", Op: "apply", ReqID: 7,
		Payload: []byte(`{"doc":"d1","data":"AAECAw=="}`),
	}
	if err := wsjson.Write(ctx, c1, apply); err != nil {
		t.Fatal(err)
	}
	var ack types.Envelope
	if err := wsjson.Read(ctx, c1, &ack); err != nil {
		t.Fatal(err)
	}
	if ack.ReqID != 7 || ack.ErrCode != 0 {
		t.Fatalf("bad apply ack: %+v", ack)
	}
	var push types.Envelope
	if err := wsjson.Read(ctx, c2, &push); err != nil {
		t.Fatal(err)
	}
	if push.Op != "update" || push.Flags != types.FlagPush {
		t.Fatalf("expected update push, got %+v", push)
	}

	// 未知 feature → 统一错误码回给发送者
	bad := types.Envelope{Ver: types.Ver1, Flags: types.FlagRequest, Feature: "nope", Op: "x", ReqID: 8}
	if err := wsjson.Write(ctx, c1, bad); err != nil {
		t.Fatal(err)
	}
	var errResp types.Envelope
	if err := wsjson.Read(ctx, c1, &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.ErrCode != types.ErrCodeUnknownFeature || errResp.ReqID != 8 {
		t.Fatalf("expected ErrCodeUnknownFeature, got %+v", errResp)
	}

	// 错误首帧：直接连一次发业务帧（不先 container/join）→ ErrCodeBadRequest
	c3 := dial(t, wsURL)
	defer c3.Close(websocket.StatusNormalClosure, "")
	if err := wsjson.Write(ctx, c3, types.Envelope{
		Ver: types.Ver1, Flags: types.FlagRequest, Feature: "doc", Op: "apply",
	}); err != nil {
		t.Fatal(err)
	}
	var badFirst types.Envelope
	if err := wsjson.Read(ctx, c3, &badFirst); err != nil {
		t.Fatal(err)
	}
	if badFirst.ErrCode != types.ErrCodeBadRequest {
		t.Fatalf("expected ErrCodeBadRequest for missing join, got %+v", badFirst)
	}
}
