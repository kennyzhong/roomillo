package dynamic

// v3 一进程多 Room 的核心单测：每流 Handler 实例隔离（P0 结构防线的 kit 层
// 证据）、每流写泵并发、RoomPusher 定向与流关闭自停、SHUTDOWN → Lifecycle.Stop。

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	pluginv1 "roomillo/sdk/proto"
	"roomillo/sdk/channel"
	"roomillo/sdk/types"
)

// testHandler 计数型 Handler（每房间独立实例；含 RoomCloser 与推送记录）。
type testHandler struct {
	mu       sync.Mutex
	roomID   string
	push     RoomPusher
	n        int
	pushed   []string
	closeAll bool // CloseRoom 置位（由测试翻转，验证推送窗口）
}

func (h *testHandler) HandleRoom(from string, env types.Envelope) (*types.Envelope, error) {
	h.mu.Lock()
	h.n++
	n := h.n
	h.mu.Unlock()
	if env.Op == "push-mine" && h.push != nil {
		h.push.Push(types.Envelope{Ver: types.Ver1, Feature: "t", Op: "mine", Payload: []byte(h.roomID)})
	}
	return &types.Envelope{Ver: types.Ver1, Flags: types.FlagResponse, Op: "count", Payload: []byte{byte(n)}}, nil
}

func (h *testHandler) HandleAPI(id, identity string, body []byte) (int32, []byte) { return 200, body }

func (h *testHandler) CloseRoom() {
	h.mu.Lock()
	h.closeAll = true
	h.mu.Unlock()
}

// startKit bufconn 上直接挂 kit 的 channelServer（绕过 go-plugin，测 kit 层）。
func startKit(t *testing.T, s *Server) *grpc.ClientConn {
	t.Helper()
	ln := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	pluginv1.RegisterPluginChannelServer(gs, &channelServer{s: s})
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return ln.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// openRoom 开一条流并完成 INIT 握手，返回流客户端。
func openRoom(t *testing.T, conn *grpc.ClientConn, roomID string) pluginv1.PluginChannel_ChannelClient {
	t.Helper()
	cli := pluginv1.NewPluginChannelClient(conn)
	stream, err := cli.Channel(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pluginv1.Frame{Plugin: "t", Type: channel.FrameInit, Id: roomID, ReqId: 7}); err != nil {
		t.Fatal(err)
	}
	ack, err := stream.Recv()
	if err != nil || ack.Type != channel.FrameInit || ack.ReqId != 7 {
		t.Fatalf("INIT ack 异常: ack=%v err=%v", ack, err)
	}
	return stream
}

func syncCall(t *testing.T, stream pluginv1.PluginChannel_ChannelClient, op string) *pluginv1.Frame {
	t.Helper()
	env, _ := marshalEnv(types.Envelope{Ver: types.Ver1, Feature: "t", Op: op})
	if err := stream.Send(&pluginv1.Frame{Plugin: "t", Type: channel.FrameSyncReq, Identity: "m1", Payload: env}); err != nil {
		t.Fatal(err)
	}
	f, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestRoomIsolation 每流 Handler 实例隔离 + RoomPusher 定向（P0 防线 kit 层证据）。
func TestRoomIsolation(t *testing.T) {
	var mu sync.Mutex
	handlers := map[string]*testHandler{}
	srv := NewServerFactory("t", HandlerFactoryFunc(func(roomID string, push RoomPusher) Handler {
		h := &testHandler{roomID: roomID, push: push}
		mu.Lock()
		handlers[roomID] = h
		mu.Unlock()
		return h
	}))
	conn := startKit(t, srv)

	sa := openRoom(t, conn, "roomA")
	sb := openRoom(t, conn, "roomB")

	fa := syncCall(t, sa, "any")
	fb := syncCall(t, sb, "any")
	if fa.ErrCode != 0 || fb.ErrCode != 0 {
		t.Fatalf("SYNC_REQ 失败: A=%d B=%d", fa.ErrCode, fb.ErrCode)
	}
	mu.Lock()
	ha, hb := handlers["roomA"], handlers["roomB"]
	mu.Unlock()
	if ha == nil || hb == nil || ha == hb {
		t.Fatalf("每流必须独立 Handler 实例: A=%p B=%p", ha, hb)
	}
	if ha.n != 1 || hb.n != 1 {
		t.Fatalf("计数应各自独立: A=%d B=%d", ha.n, hb.n)
	}

	// RoomPusher 定向：A 房间推送只进 A 的流（队列序 = 先 BROADCAST 后应答）。
	if f := syncCall(t, sa, "push-mine"); f.Type != channel.FrameBroadcast {
		t.Fatalf("期望 A 流收到定向 BROADCAST，got %s %q", f.Type, f.Payload)
	} else if env, err := unmarshalEnv(f.Payload); err != nil || string(env.Payload) != `"roomA"` {
		t.Fatalf("BROADCAST 内容应是 A 房间 Handler 产出: env=%v err=%v", env, err)
	}
	if f := syncCall(t, sa, "any"); f.Type != channel.FrameSyncResp {
		t.Fatalf("A 流第二帧应为应答，got %s", f.Type)
	}
	// B 房间连续两次任意调用都应是应答——若 A 的推送泄漏进 B 的队列，
	// B 的下一帧就会是 BROADCAST。
	if f := syncCall(t, sb, "any"); f.Type != channel.FrameSyncResp {
		t.Fatalf("B 流不应收到 A 的推送，got %s", f.Type)
	}
	if f := syncCall(t, sb, "any"); f.Type != channel.FrameSyncResp {
		t.Fatalf("B 流第二帧应为应答，got %s", f.Type)
	}
}

// TestPusherAfterStopsOnClose 流关闭后 RoomPusher.After 链自停（无泄漏）。
func TestPusherAfterStopsOnClose(t *testing.T) {
	fired := make(chan struct{}, 4)
	var mu sync.Mutex
	var savedPush RoomPusher
	srv := NewServerFactory("t", HandlerFactoryFunc(func(roomID string, push RoomPusher) Handler {
		mu.Lock()
		savedPush = push
		mu.Unlock()
		return &testHandler{roomID: roomID, push: push}
	}))
	conn := startKit(t, srv)
	stream := openRoom(t, conn, "roomX")

	// 30ms 后触发；60ms 时关流——回调应被 done 守卫拦下。
	mu.Lock()
	p := savedPush
	mu.Unlock()
	p.After(30*time.Millisecond, func() {
		select {
		case fired <- struct{}{}:
		default:
		}
	})
	time.Sleep(60 * time.Millisecond)
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	_, _ = stream.Recv() // 服务端流结束
	time.Sleep(80 * time.Millisecond)
	select {
	case <-fired:
		// 30ms < 60ms 关流前，允许触发一次；关键是链不再续期——再排一个验证
		p.After(30*time.Millisecond, func() {
			select {
			case fired <- struct{}{}:
			default:
			}
		})
		time.Sleep(80 * time.Millisecond)
		select {
		case <-fired:
			t.Fatal("流关闭后 After 仍触发（done 守卫失效）")
		default:
		}
	default:
	}
}

// TestShutdownLifecycle SHUTDOWN（控制流）→ Lifecycle.Stop → 退出请求。
func TestShutdownLifecycle(t *testing.T) {
	var stopCalls int
	prev := osExit
	exitCode := -1
	osExit = func(code int) { exitCode = code }
	t.Cleanup(func() { osExit = prev })

	srv := NewServerFactory("t", HandlerFactoryFunc(func(roomID string, push RoomPusher) Handler {
		return &testHandler{roomID: roomID, push: push}
	}))
	srv.SetLifecycle(lifecycleStub{stop: func() { stopCalls++ }})
	conn := startKit(t, srv)

	ctrl := openRoom(t, conn, "") // 控制流
	if err := ctrl.Send(&pluginv1.Frame{Plugin: "t", Type: channel.FrameShutdown}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && stopCalls == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if stopCalls != 1 {
		t.Fatalf("SHUTDOWN 未触发 Lifecycle.Stop（calls=%d）", stopCalls)
	}
	if exitCode != 0 {
		t.Fatalf("期望退出码 0，got %d", exitCode)
	}
}

type lifecycleStub struct {
	stop func()
}

func (l lifecycleStub) Init(*Config) error                { return nil }
func (l lifecycleStub) Start(context.Context) error       { return nil }
func (l lifecycleStub) Stop(context.Context) error        { l.stop(); return nil }
