// Package channel：plugin.v1 常驻双向流（sdk/proto/plugin.proto）两侧的通用管道。
//
// 并发契约（契约全文见 plugin.proto 头注释）：流给有序，单消费者给互斥——
// 宿主侧全部发送经写泵（grpc-go 禁止同流并发 SendMsg）；插件侧 recv loop
// 内联处理、是唯一状态访问者，故插件数据状态不需要 mutex。
package channel

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	pluginv1 "roomillo/sdk/proto"
)

// Frame.type 的取值（plugin.proto）。
const (
	FrameInit      = "INIT"
	FrameSyncReq   = "SYNC_REQ"
	FrameSyncResp  = "SYNC_RESP"
	FrameUpdate    = "UPDATE"
	FrameBroadcast = "BROADCAST"
	FramePing      = "PING"
	FramePong      = "PONG"

	// D1b 插件 API 面（payload = [2字节 type][protobuf]，见 ARCHITECTURE §4.5）。
	FrameAPIReq  = "API_REQ"
	FrameAPIResp = "API_RESP"

	// C1 跨进程对应物（dynamic kit）：定向单播帧。
	// payload = JSON {"members":[成员ID…],"env":{…Envelope JSON}}——
	// 宿主解出后经 ctx.Notify 只投列出的成员；旧宿主遇未知帧型忽略（前向兼容）。
	FrameNotify = "NOTIFY"

	// v3（一进程多 Room 批次）：进程级优雅停机帧（宿主→插件，任意流上有效）。
	// 插件收到后执行生命周期 Stop（全 Room 收尾/存档/关资源）随即退出进程；
	// 宿主侧等待进程退出带超时，超时 Kill 兜底（go-plugin Kill 是强杀，
	// 这是 end 存档窗口的唯一通道）。无 room 语义——进程级控制帧。
	FrameShutdown = "SHUTDOWN"
)

// sendBuf 写泵队列深度。Room Actor 串行调用下在途 ≤1；D1b API 面并发后
// 满队列说明流阻塞，按 Subscriber 语义丢弃并让上层靠超时/重试兜底。
const sendBuf = 256

// Session 宿主侧流会话：单写泵 + pending 应答表 + recv 分发。
type Session struct {
	stream   pluginv1.PluginChannel_ChannelClient
	sendCh   chan *pluginv1.Frame
	pending  sync.Map // uint64 req_id -> chan *pluginv1.Frame
	next     atomic.Uint64
	onFrame  func(*pluginv1.Frame) // 非应答帧回调（UPDATE/BROADCAST），可为 nil
	done     chan struct{}
	closeOne sync.Once
}

// Start 打开宿主侧会话：启动写泵与 recv 分发。onFrame 可为 nil。
// 流断开时会话 shutdown，所有在途 Call 返回错误。
func Start(stream pluginv1.PluginChannel_ChannelClient, onFrame func(*pluginv1.Frame)) *Session {
	s := &Session{
		stream:  stream,
		sendCh:  make(chan *pluginv1.Frame, sendBuf),
		onFrame: onFrame,
		done:    make(chan struct{}),
	}
	go s.writePump()
	go s.recvLoop()
	return s
}

// Send 非阻塞入写泵（不等待、不阻塞调用者）。
func (s *Session) Send(f *pluginv1.Frame) {
	select {
	case s.sendCh <- f:
	default:
	}
}

// Call 请求-应答：分配 req_id → 注册 pending → 经写泵发送 → 等待应答帧。
// 传输失败/会话关闭返回 error；插件业务错误以应答帧 ErrCode 表达（本函数
// 不解释 ErrCode，由调用方按 types 的错误码区间处理）。
func (s *Session) Call(ctx context.Context, f *pluginv1.Frame) (*pluginv1.Frame, error) {
	id := s.next.Add(1)
	f.ReqId = uint32(id)
	ch := make(chan *pluginv1.Frame, 1)
	s.pending.Store(id, ch)
	defer s.pending.Delete(id)
	select {
	case s.sendCh <- f:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrClosed
	}
	select {
	case r := <-ch:
		return r, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrClosed
	}
}

// Close 关闭会话（流由连接关闭收尾，这里只停泵、惊醒在途 Call）。
func (s *Session) Close() {
	s.closeOne.Do(func() {
		close(s.done)
		_ = s.stream.CloseSend()
	})
}

// ApiCall 插件 API 面往返（D1b）：把 [2字节 type][protobuf] 请求体作为
// API_REQ 帧 payload 发送（id = 文档 ID，identity = 主干服务端注入的身份），
// 返回 API_RESP 帧。业务状态在 resp.ErrCode（HTTP 状态码，0=200），
// resp.Payload = [2字节 type][protobuf 应答]——本函数不解释内容（透明）。
func (s *Session) ApiCall(ctx context.Context, plugin, id, identity string, body []byte) (*pluginv1.Frame, error) {
	return s.Call(ctx, &pluginv1.Frame{
		Plugin:   plugin,
		Type:     FrameAPIReq,
		Id:       id,
		Identity: identity,
		Payload:  body,
	})
}

func (s *Session) writePump() {
	for {
		select {
		case f := <-s.sendCh:
			if err := s.stream.Send(f); err != nil {
				s.Close()
				return
			}
		case <-s.done:
			return
		}
	}
}

func (s *Session) recvLoop() {
	for {
		f, err := s.stream.Recv()
		if err != nil {
			s.Close()
			return
		}
		if f.ReqId != 0 {
			if v, ok := s.pending.LoadAndDelete(uint64(f.ReqId)); ok {
				v.(chan *pluginv1.Frame) <- f
				continue
			}
		}
		if s.onFrame != nil {
			s.onFrame(f)
		}
	}
}

// ErrClosed 会话已关闭。
var ErrClosed = errors.New("channel: session closed")

// Handler 插件侧帧处理。HandleFrame 在 recv loop goroutine 内联调用——
// 它是唯一状态访问者（并发契约）；send 只允许在 HandleFrame 调用栈内使用
// （recv loop 是插件侧单写者）。
type Handler interface {
	HandleFrame(f *pluginv1.Frame, send func(*pluginv1.Frame))
}

// Serve 插件侧 recv loop：内联分发（actor 循环）。阻塞至流关闭。
func Serve(stream pluginv1.PluginChannel_ChannelServer, h Handler) error {
	for {
		f, err := stream.Recv()
		if err != nil {
			return err
		}
		h.HandleFrame(f, func(r *pluginv1.Frame) { _ = stream.Send(r) })
	}
}
