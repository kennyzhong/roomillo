// Package dynamic 是动态插件的通用契约与两侧通用件（DYNAMIC-PLUGINS-PLAN §13/D22）。
//
// 宿主零知识的关键：动态子进程插件与宿主之间没有各自的 Core 接口，一切走
// **通用透传约定**（单条 gRPC 常驻双向流，sdk/proto/plugin.proto）：
//
//	INIT       握手：宿主首帧 → 子进程原样 ack（req_id 关联）
//	SYNC_REQ   payload = Room 面 Envelope JSON 原文；Frame.Identity = 房间成员 ID（发起者）
//	SYNC_RESP  payload = 应答 Envelope JSON 原文；ErrCode≠0 = 传输/插件级失败
//	           （业务错误在应答 Envelope.ErrCode 内表达）
//	BROADCAST  payload = Envelope JSON（插件主动推送，全员扇出；宿主 ctx.Broadcast）
//	NOTIFY     payload = {"members":[成员ID…],"env":{…Envelope}}（定向单播；
//	           宿主 ctx.Notify——C1 原语跨进程形态的对应物）
//	API_REQ/RESP  [2字节 type][protobuf] 字节透传（D1b 契约，宿主不解释）
//
// 并发契约（plugin.proto 头注释）不变：Handler.HandleRoom/HandleAPI 在 recv loop
// 内联调用——唯一状态访问者，插件数据状态不需要 mutex。
//
// 两侧分工：
//   - 插件进程内：Serve(name, handler) 跑 go-plugin 主循环（cmd/plugin/main.go 的壳）
//   - 宿主进程内：Stub（Dispense stub）+ RemotePlugin（types.Plugin+APIHandler）+
//     RemoteFeature（types.Feature）——由 plugininstall 组装成动态 Recipe
package dynamic

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/go-plugin"

	pluginv1 "roomillo/sdk/proto"
	"roomillo/sdk/channel"
	"roomillo/sdk/types"
)

// 并发契约补充（kit 级）：插件侧发送纪律从"帧只从 recv loop 发出"扩展为
// **每流单写泵**（recv loop 应答 + Server.Push 事件汇入同一队列）——与宿主侧
// channel.Session 写泵同构，流内有序与单写者语义等价。

// Handshake 是动态插件的通用握手配置（宿主 Recipe.Handshake 与子进程必须一致；
// 变协议必须升 ProtocolVersion——PLUGIN-GUIDE 坑 #2）。
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  2,
	MagicCookieKey:   "ROOMILLO_DYNAMIC_PLUGIN",
	MagicCookieValue: "roomillo-dynamic-v1",
}

// Handler 是动态插件的业务处理面（recv loop 内联调用——唯一状态访问者）。
type Handler interface {
	// HandleRoom 处理一条 Room 面 Envelope（from = 发起成员 ID），返回应答
	// Envelope（nil = 无应答，纯 push 型）；error = 插件级失败（宿主转为
	// ErrCodeBadRequest 的错误信封回给发起者）。
	HandleRoom(from string, env types.Envelope) (*types.Envelope, error)
	// HandleAPI 处理 API 面请求（[2字节 type][protobuf] 透传，id = 文档 ID，
	// identity = 主干注入身份），返回 (应答体, HTTP 状态码)。
	HandleAPI(id, identity string, body []byte) (int32, []byte)
}

// Server 是插件侧服务器：包装 go-plugin 主循环并提供 Push（核心事件 →
// BROADCAST 帧推送，供存量应用的事件总线适配）。
//
// 发送纪律：与宿主侧同款单写泵结构——全部帧（recv loop 应答 + Push 事件）
// 汇入每流一条写泵队列，流内有序与"单写者"语义等价（plugin.proto 契约的
// 写泵形态，sdk/channel.Session 同款）。
type Server struct {
	name string
	h    Handler
	mu   sync.Mutex
	send chan *pluginv1.Frame // 当前流的写泵队列（无活跃流为 nil）
}

// NewServer 建插件侧服务器（name 必须与 Recipe.PluginName 一致）。
func NewServer(name string, h Handler) *Server {
	return &Server{name: name, h: h}
}

// Push 非阻塞投递一条全员广播（payload = Envelope JSON）。无活跃流或队列满
// 即丢弃（PoC 语义：推送是尽力而为，客户端经 watch/轮询兜底）。
func (s *Server) Push(env types.Envelope) {
	s.mu.Lock()
	ch := s.send
	s.mu.Unlock()
	if ch == nil {
		return
	}
	if payload, err := marshalEnv(env); err == nil {
		select {
		case ch <- &pluginv1.Frame{Plugin: s.name, Type: channel.FrameBroadcast, Payload: payload}:
		default:
		}
	}
}

// Notify 定向单播（NOTIFY 帧）：宿主侧 ctx.Notify 只投给列出的成员。
// 无活跃流或队列满即丢弃。这是 C1 定向单播原语在子进程形态的对应物。
func (s *Server) Notify(memberIDs []string, env types.Envelope) {
	s.mu.Lock()
	ch := s.send
	s.mu.Unlock()
	if ch == nil {
		return
	}
	payload, err := json.Marshal(map[string]any{"members": memberIDs, "env": env})
	if err != nil {
		return
	}
	select {
	case ch <- &pluginv1.Frame{Plugin: s.name, Type: channel.FrameNotify, Payload: payload}:
	default:
	}
}

// After 子进程侧定时器：time.AfterFunc 到点回调（回调里可 Push/Notify——写泵
// 保证与流有序，无需互斥）。这是宿主 ctx.After 在子进程形态的对应物：
// 子进程拥有自己的时钟，定时回调不再需要转投宿主 mailbox。
func (s *Server) After(d time.Duration, fn func()) {
	time.AfterFunc(d, fn)
}

// Serve 阻塞运行子进程插件主循环（cmd/plugin/main.go 一行调用）。
// name 必须与 Recipe.PluginName（= Type）一致——宿主 Dispense 按名查找。
func (s *Server) Serve() {
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         map[string]plugin.Plugin{s.name: newChannelPlugin(s)},
		GRPCServer:      plugin.DefaultGRPCServer,
	})
}

// ---- 帧编解码（两侧共用，契约不漂移） ----

func marshalEnv(env types.Envelope) ([]byte, error) { return json.Marshal(env) }

func unmarshalEnv(b []byte) (types.Envelope, error) {
	var env types.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return env, fmt.Errorf("dynamic: Envelope 解码失败: %w", err)
	}
	return env, nil
}
