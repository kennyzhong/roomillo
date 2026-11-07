package dynamic

// 插件侧（子进程内）通用件：**每流一个 recv loop、每流一个 Handler 实例**
// （v3 一进程多 Room），SYNC_REQ 按 Envelope 透传给本房间 Handler；API 面字节
// 透传。发送走每流单写泵（recv loop 应答与 RoomPusher/进程级 Push 事件汇入
// 同一队列——流内有序与单写者语义等价，见 dynamic.go 契约补充）。
// 首帧必须是 INIT（id = room id，空串 = 控制流）——v3 协议，宿主侧 RemotePlugin
// 保证。结构参照已验证的 diwansheets/diwansheets/rpc.go 提炼。

import (
	"context"
	"errors"
	"fmt"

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

// streamServer 是一条流的帧处理（recv loop goroutine 内联调用；rs.h 是本
// 房间 Handler 实例——唯一状态访问者）。控制流（h==nil）只认 SHUTDOWN。
type streamServer struct {
	s  *Server
	rs *roomStream
}

func (ss *streamServer) reply(f *pluginv1.Frame, code int32, payload []byte) {
	ss.s.sendTo(ss.rs, &pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameSyncResp, ReqId: f.ReqId, ErrCode: code, Payload: payload})
}

func (ss *streamServer) HandleFrame(f *pluginv1.Frame) {
	switch f.Type {
	case channel.FrameShutdown:
		ss.s.shutdown() // 进程级：Stop → os.Exit，不返回
	case channel.FrameSyncReq:
		if ss.rs.h == nil {
			return // 控制流无业务
		}
		env, err := unmarshalEnv(f.Payload)
		if err != nil {
			ss.reply(f, errCodeBadRequest, []byte(err.Error()))
			return
		}
		reply, herr := ss.rs.h.HandleRoom(f.Identity, env)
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
		if ss.rs.h == nil {
			return
		}
		code, body := ss.rs.h.HandleAPI(f.Id, f.Identity, f.Payload)
		ss.s.sendTo(ss.rs, &pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameAPIResp, ReqId: f.ReqId, ErrCode: code, Payload: body})
	default:
		// 未知帧型：忽略（前向兼容）；INIT 重复到达同此。
	}
}

// channelServer 是 plugin.v1 服务的子进程半边：每次 Channel() 调用 = 一个
// 房间的流（宿主每 Room 开一条）。首帧必须是 INIT——id 为空 = 控制流
//（不建 Handler，只等 SHUTDOWN），否则经 HandlerFactory 建本房间实例。
type channelServer struct {
	pluginv1.UnimplementedPluginChannelServer
	s *Server
}

func (cs *channelServer) Channel(stream pluginv1.PluginChannel_ChannelServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if first.Type != channel.FrameInit {
		return fmt.Errorf("dynamic: 首帧必须是 INIT（got %s；v3 协议）", first.Type)
	}
	roomID := first.Id

	rs := &roomStream{
		roomID:   roomID,
		send:     make(chan *pluginv1.Frame, sendBuf),
		done:     make(chan struct{}),
		pumpDone: make(chan struct{}),
	}
	if roomID != "" {
		h := cs.s.factory.NewRoom(roomID, &roomPusher{s: cs.s, rs: rs})
		if h == nil {
			return errors.New("dynamic: HandlerFactory 返回空 Handler（协议错误）")
		}
		rs.h = h
	}
	cs.s.openRoom(rs)

	// 每流写泵：recv loop 应答 + RoomPusher/进程级 Push 事件汇入同一队列。
	go func() {
		defer close(rs.pumpDone)
		for f := range rs.send {
			if err := stream.Send(f); err != nil {
				return
			}
		}
	}()

	// INIT ack（req_id 关联）。
	cs.s.sendTo(rs, &pluginv1.Frame{Plugin: first.Plugin, Type: channel.FrameInit, ReqId: first.ReqId})

	defer cs.s.closeRoom(rs) // CloseRoom（存档窗口）→ 注销 → 关泵 → done
	for {
		f, err := stream.Recv()
		if err != nil {
			return err
		}
		(&streamServer{s: cs.s, rs: rs}).HandleFrame(f)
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
