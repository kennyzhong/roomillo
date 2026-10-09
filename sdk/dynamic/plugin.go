package dynamic

// 插件侧（子进程内）通用件：recv loop 即 actor，SYNC_REQ 按 Envelope 透传给
// Handler；API 面字节透传。发送走每流单写泵（recv loop 应答与 Server.Push 事件
// 汇入同一队列——流内有序与单写者语义等价，见 dynamic.go 契约补充）。
// 结构参照已验证的 diwansheets/diwansheets/rpc.go 提炼。

import (
	"context"

	"google.golang.org/grpc"

	"github.com/hashicorp/go-plugin"

	"roomillo/sdk/channel"
	pluginv1 "roomillo/sdk/proto"
)

// 插件级错误码（types 约定：≥1000 归插件）。
const (
	errCodeBadRequest = 1001
	errCodeInternal   = 1002
)

// streamServer 是一条流的帧处理（recv loop 内联调用）。
type streamServer struct {
	s *Server
}

// sendFunc 返回"入写泵"函数（非阻塞；泵是当前流唯一 Send 调用者）。
// 无活跃写泵（流已切换/关闭）返回 nil，调用方静默丢弃。
func (ss *streamServer) sendFunc() func(*pluginv1.Frame) {
	ss.s.mu.Lock()
	ch := ss.s.send
	ss.s.mu.Unlock()
	if ch == nil {
		return nil
	}
	return func(r *pluginv1.Frame) {
		select {
		case ch <- r:
		default: // 泵满 = 流阻塞，按 Subscriber 语义丢弃
		}
	}
}

func (ss *streamServer) reply(f *pluginv1.Frame, code int32, payload []byte) {
	if send := ss.sendFunc(); send != nil {
		send(&pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameSyncResp, ReqId: f.ReqId, ErrCode: code, Payload: payload})
	}
}

func (ss *streamServer) HandleFrame(f *pluginv1.Frame, _ func(*pluginv1.Frame)) {
	switch f.Type {
	case channel.FrameInit:
		if send := ss.sendFunc(); send != nil {
			send(&pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameInit, ReqId: f.ReqId})
		}
	case channel.FrameSyncReq:
		env, err := unmarshalEnv(f.Payload)
		if err != nil {
			ss.reply(f, errCodeBadRequest, []byte(err.Error()))
			return
		}
		reply, herr := ss.s.h.HandleRoom(f.Identity, env)
		if herr != nil {
			ss.reply(f, errCodeBadRequest, []byte(herr.Error()))
			return
		}
		var payload []byte
		if reply != nil {
			if payload, err = marshalEnv(*reply); err != nil {
				ss.reply(f, errCodeInternal, []byte(err.Error()))
				return
			}
		}
		ss.reply(f, 0, payload)
	case channel.FrameAPIReq:
		code, body := ss.s.h.HandleAPI(f.Id, f.Identity, f.Payload)
		if send := ss.sendFunc(); send != nil {
			send(&pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameAPIResp, ReqId: f.ReqId, ErrCode: code, Payload: body})
		}
	default:
		// 未知帧型：忽略（前向兼容）
	}
}

// channelServer 是 plugin.v1 服务的子进程半边。
type channelServer struct {
	pluginv1.UnimplementedPluginChannelServer
	s *Server
}

func (cs *channelServer) Channel(stream pluginv1.PluginChannel_ChannelServer) error {
	// 每流写泵：recv loop 应答与 Server.Push 事件汇入同一队列，单 goroutine Send。
	send := make(chan *pluginv1.Frame, 256)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for f := range send {
			if err := stream.Send(f); err != nil {
				return
			}
		}
	}()

	cs.s.mu.Lock()
	cs.s.send = send
	cs.s.mu.Unlock()
	defer func() {
		cs.s.mu.Lock()
		if cs.s.send == send { // 仅清理自己的写泵（rebind 换流后不动新流）
			cs.s.send = nil
		}
		cs.s.mu.Unlock()
		close(send)
		<-done
	}()

	for {
		f, err := stream.Recv()
		if err != nil {
			return err
		}
		(&streamServer{s: cs.s}).HandleFrame(f, nil)
	}
}

// ChannelPlugin 实现 hashicorp go-plugin 的 gRPC 插件形态（子进程半边）。
type ChannelPlugin struct {
	plugin.NetRPCUnsupportedPlugin
	s *Server
}

func newChannelPlugin(s *Server) *ChannelPlugin { return &ChannelPlugin{s: s} }

func (p *ChannelPlugin) GRPCServer(b *plugin.GRPCBroker, s *grpc.Server) error {
	pluginv1.RegisterPluginChannelServer(s, &channelServer{s: p.s})
	return nil
}

func (p *ChannelPlugin) GRPCClient(ctx context.Context, b *plugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return pluginv1.NewPluginChannelClient(c), nil
}
