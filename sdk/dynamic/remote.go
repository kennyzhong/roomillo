package dynamic

// 宿主侧通用件（D2 通用外挂件）：plugininstall 把动态子进程 manifest 组装成
// Recipe{NewRPCStub: Stub, NewRemote: NewRemote(...), NewFeature: NewFeature(...)}，
// 宿主对插件业务零感知——Room 面信封原样透传进子进程，由插件 Handler 内联分发。

import (
	"context"
	"encoding/json"
	"fmt"

	pluginv1 "roomillo/sdk/proto"

	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"roomillo/sdk/channel"
	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

// Stub 是宿主侧 Dispense stub（GRPCClient 返回泛化通道客户端；
// GRPCServer 在宿主侧永不调用）。
type Stub struct {
	plugin.NetRPCUnsupportedPlugin
}

func (p *Stub) GRPCServer(b *plugin.GRPCBroker, s *grpc.Server) error {
	return nil
}

func (p *Stub) GRPCClient(ctx context.Context, b *plugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return pluginv1.NewPluginChannelClient(c), nil
}

// RemotePlugin 是动态子进程插件的宿主侧 types.Plugin（含 types.APIHandler）：
// 流会话 + INIT 握手在 Init 建立（INIT 带 Room id——v3 一进程多 Room，每 Room
// 一条流）；推送帧（BROADCAST/UPDATE，payload=Envelope JSON）经 ctx.Broadcast
// 全员扇出；崩溃 rebind 后重开会话重握手。Close = 断流 + ctl.Close（detach——
// 共享进程 refcount--，不再杀进程）。
type RemotePlugin struct {
	name   string
	raw    any // Dispense 结果（泛化通道客户端，多 Room 共享同一子进程连接）
	sess   *channel.Session
	ctl    spi.RemoteControl
	ctx    types.RoomContext
	roomID string
}

// NewRemote 供 Recipe.NewRemote 装配（name = Type = PluginName）。
func NewRemote(raw any, ctl spi.RemoteControl, name string) types.Plugin {
	return &RemotePlugin{raw: raw, ctl: ctl, name: name}
}

func (r *RemotePlugin) Name() string { return r.name }

// Init 建立流会话并完成 INIT 握手（容器装配时调用一次；每 Room 一个实例）。
func (r *RemotePlugin) Init(ctx types.RoomContext) error {
	r.ctx = ctx
	r.roomID = ctx.RoomID()
	s, err := r.open()
	if err != nil {
		return err
	}
	r.sess = s
	return nil
}

func (r *RemotePlugin) open() (*channel.Session, error) {
	client, ok := r.raw.(pluginv1.PluginChannelClient)
	if !ok {
		return nil, fmt.Errorf("dynamic: dispense 结果不是通道客户端（%T）", r.raw)
	}
	stream, err := client.Channel(context.Background())
	if err != nil {
		return nil, fmt.Errorf("dynamic: 打开通道流: %w", err)
	}
	s := channel.Start(stream, func(f *pluginv1.Frame) {
		if r.ctx == nil {
			return
		}
		switch f.Type {
		case channel.FrameBroadcast, channel.FrameUpdate:
			if env, err := unmarshalEnv(f.Payload); err == nil {
				r.ctx.Broadcast(env, "") // 全员扇出（含发起者；插件侧按事件语义自行去重）
			}
		case channel.FrameNotify:
			// C1 跨进程对应物：{members, env} → ctx.Notify 定向单播
			var n struct {
				Members []string       `json:"members"`
				Env     types.Envelope `json:"env"`
			}
			if err := json.Unmarshal(f.Payload, &n); err == nil && len(n.Members) > 0 {
				r.ctx.Notify(n.Members, n.Env)
			}
		}
	})
	if _, err := s.Call(context.Background(), &pluginv1.Frame{Plugin: r.name, Type: channel.FrameInit, Id: r.roomID}); err != nil {
		s.Close()
		return nil, fmt.Errorf("dynamic: INIT 握手失败: %w", err)
	}
	return s, nil
}

func (r *RemotePlugin) Close() error {
	if r.sess != nil {
		r.sess.Close()
	}
	return r.ctl.Close()
}

// rebind 崩溃重启并重开会话重握手。
func (r *RemotePlugin) rebind() bool {
	nd, err := r.ctl.Rebind()
	if err != nil {
		return false
	}
	r.raw = nd
	s, err := r.open()
	if err != nil {
		return false
	}
	r.sess = s
	return true
}

// call SYNC_REQ 往返（带 rebind 重试一次）；ErrCode≠0 视为插件级失败。
func (r *RemotePlugin) call(identity string, env types.Envelope) (*types.Envelope, error) {
	payload, err := marshalEnv(env)
	if err != nil {
		return nil, err
	}
	resp, err := r.sess.Call(context.Background(), &pluginv1.Frame{
		Plugin: r.name, Type: channel.FrameSyncReq, Identity: identity, Payload: payload,
	})
	if err != nil && r.ctl.Exited() && r.rebind() {
		resp, err = r.sess.Call(context.Background(), &pluginv1.Frame{
			Plugin: r.name, Type: channel.FrameSyncReq, Identity: identity, Payload: payload,
		})
	}
	if err != nil {
		return nil, err
	}
	if resp.ErrCode != 0 {
		return nil, fmt.Errorf("dynamic %s: errCode=%d %s", r.name, resp.ErrCode, string(resp.Payload))
	}
	if len(resp.Payload) == 0 {
		return nil, nil
	}
	reply, err := unmarshalEnv(resp.Payload)
	if err != nil {
		return nil, err
	}
	return &reply, nil
}

// Api 实现 types.APIHandler（API 面字节透传；err 仅传输层）。
func (r *RemotePlugin) Api(ctx context.Context, id, identity string, body []byte) (int32, []byte, error) {
	if r.sess == nil {
		return 0, nil, fmt.Errorf("dynamic %s: session not ready", r.name)
	}
	resp, err := r.sess.ApiCall(ctx, r.name, id, identity, body)
	if err != nil && r.ctl.Exited() && r.rebind() {
		resp, err = r.sess.ApiCall(ctx, r.name, id, identity, body)
	}
	if err != nil {
		return 0, nil, err
	}
	return resp.ErrCode, resp.Payload, nil
}

var _ types.Plugin = (*RemotePlugin)(nil)
var _ types.APIHandler = (*RemotePlugin)(nil)

// RemoteFeature 是动态插件的宿主侧 types.Feature：Room 面信封原样透传。
type RemoteFeature struct {
	name string
	rp   *RemotePlugin
}

// NewFeature 供 Recipe.NewFeature 装配（name = Type）。
func NewFeature(name string) types.Feature { return &RemoteFeature{name: name} }

func (f *RemoteFeature) Name() string       { return f.name }
func (f *RemoteFeature) Requires() []string { return []string{f.name} }
func (f *RemoteFeature) Close() error       { return nil }

func (f *RemoteFeature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins[f.name].(*RemotePlugin)
	if !ok {
		return fmt.Errorf("dynamic feature %q: plugin missing or wrong type", f.name)
	}
	f.rp = p
	return nil
}

// Handle 把信封原样透传进子进程（Frame.Identity = 发起成员），应答信封原样返回。
// 业务错误已在应答信封 ErrCode 内（容器按信封语义回给发起者）。
func (f *RemoteFeature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	if f.rp == nil || f.rp.sess == nil {
		return nil, fmt.Errorf("dynamic %s: session not ready", f.name)
	}
	return f.rp.call(from, env)
}

var _ types.Feature = (*RemoteFeature)(nil)


// SubprocessRecipe 返回动态子进程插件的通用 Recipe（编译期装配与
// plugininstall 动态装配共用同一构造）。ExePath 留空 = 宿主 exeDir/<name>.exe
// （bin/plugins/ 平铺惯例）；动态安装路径由 plugininstall 填 ExePath。
func SubprocessRecipe(typeName, displayName string) spi.Recipe {
	return spi.Recipe{
		Type: typeName, DisplayName: displayName,
		PluginName: typeName, FeatureName: typeName,
		Subprocess: true,
		Handshake:  Handshake,
		NewRPCStub: func() any { return &Stub{} },
		NewRemote: func(raw any, ctl spi.RemoteControl) types.Plugin {
			return NewRemote(raw, ctl, typeName)
		},
		NewFeature: func() types.Feature { return NewFeature(typeName) },
	}
}
