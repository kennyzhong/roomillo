// Package dynamic 是动态插件的通用契约与两侧通用件（DYNAMIC-PLUGINS-PLAN §13/D22）。
//
// 宿主零知识的关键：动态子进程插件与宿主之间没有各自的 Core 接口，一切走
// **通用透传约定**（gRPC 双向流，sdk/proto/plugin.proto）：
//
//	INIT       握手：宿主首帧 → 子进程原样 ack（req_id 关联）；id = Room id
//	           （流=房间，一进程多 Room）；id 为空串 = 控制流（只承载 SHUTDOWN）
//	SYNC_REQ   payload = Room 面 Envelope JSON 原文；Frame.Identity = 房间成员 ID（发起者）
//	SYNC_RESP  payload = 应答 Envelope JSON 原文；ErrCode≠0 = 传输/插件级失败
//	           （业务错误在应答 Envelope.ErrCode 内表达）
//	BROADCAST  payload = Envelope JSON（插件主动推送，本房间全员扇出；宿主 ctx.Broadcast）
//	NOTIFY     payload = {"members":[成员ID…],"env":{…Envelope}}（定向单播；
//	           宿主 ctx.Notify——C1 原语跨进程形态的对应物）
//	API_REQ/RESP  [2字节 type][protobuf] 字节透传（D1b 契约，宿主不解释）
//	SHUTDOWN   进程级优雅停机（宿主→插件）：插件执行 Lifecycle.Stop（全 Room
//	           收尾/存档/关资源）后退出进程；宿主等待带超时，超时 Kill 兜底
//
// 并发契约（plugin.proto 头注释，v3 扩展）：**每流一个 recv loop、每流一个
// Handler 实例**——流即房间，该实例是本房间状态的唯一访问者（无 mutex）；
// 跨房间状态互不可见由 HandlerFactory 结构保证，不靠插件自觉。进程级服务
// （DB/worker/缓存）由插件自行装配，可共享但必须自带并发安全或 room 键控。
//
// 两侧分工：
//   - 插件进程内：Server（HandlerFactory + Lifecycle）跑 go-plugin 主循环
//   - 宿主进程内：Stub（Dispense stub）+ RemotePlugin（types.Plugin+APIHandler）+
//     RemoteFeature（types.Feature）——由 plugininstall 组装成动态 Recipe
package dynamic

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/hashicorp/go-plugin"

	pluginv1 "roomillo/sdk/proto"
	"roomillo/sdk/channel"
	"roomillo/sdk/types"
)

// Handshake 是动态插件的通用握手配置（宿主 Recipe.Handshake 与子进程必须一致；
// 变协议必须升 ProtocolVersion——PLUGIN-GUIDE 坑 #2）。
// v3（2026-11-07 一进程多 Room 批次）：INIT 带 room id + SHUTDOWN 帧 + 每流
// Handler 实例。旧 exe 与新宿主在握手期响亮失配（fail-loud，防静默串房）。
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  3,
	MagicCookieKey:   "ROOMILLO_DYNAMIC_PLUGIN",
	MagicCookieValue: "roomillo-dynamic-v1",
}

// Handler 是动态插件的业务处理面（每流一个实例——本房间状态的唯一访问者）。
type Handler interface {
	// HandleRoom 处理一条 Room 面 Envelope（from = 发起成员 ID），返回应答
	// Envelope（nil = 无应答，纯 push 型）；error = 插件级失败（宿主转为
	// ErrCodeBadRequest 的错误信封回给发起者）。
	HandleRoom(from string, env types.Envelope) (*types.Envelope, error)
	// HandleAPI 处理 API 面请求（[2字节 type][protobuf] 透传，id = 文档 ID
	// == 房间 ID，identity = 主干注入身份），返回 (应答体, HTTP 状态码)。
	HandleAPI(id, identity string, body []byte) (int32, []byte)
}

// RoomCloser 是 Handler 可选实现的流收尾钩子：流关闭（Room 结束）时在recv
// loop goroutine 内联调用——这是 per-Room 的存档/清理窗口（此刻推送通道仍
// 可用，收尾推送可达；进程级 SHUTDOWN 不保证走到这里，进程级存档用 Lifecycle.Stop）。
type RoomCloser interface {
	CloseRoom()
}

// RoomPusher 是房间作用域的推送句柄：HandlerFactory 在建实例时注入，后台
// goroutine 捕获它推送——帧只进本房间的流（v3 多 Room 的推送定向原语）。
// 流关闭后 Push/Notify 静默丢弃、After 不再触发（防 goroutine/timer 泄漏）。
type RoomPusher interface {
	// Push 本房间全员广播（BROADCAST 帧）。
	Push(env types.Envelope)
	// Notify 本房间定向单播（NOTIFY 帧；members = 房间内成员 ID）。
	Notify(memberIDs []string, env types.Envelope)
	// After 房间作用域定时器：到点回调（仅当流仍存活）；回调内可再 After
	// 自续期——流关闭后链条自动停止。这是宿主 ctx.After 在子进程形态的
	// per-Room 对应物。
	After(d time.Duration, fn func())
}

// HandlerFactory 每 Room 建一个 Handler 实例（I2 结构保证：房间状态随实例
// 诞生/销毁，插件代码拿不到别的房间的状态——P0"数据串房"无法写出）。
type HandlerFactory interface {
	// NewRoom 流建立（INIT 带 room id）时调用；返回该房间的 Handler。
	// 返回 nil 视为协议错误（流被拒）。
	NewRoom(roomID string, push RoomPusher) Handler
}

// HandlerFactoryFunc 函数适配器。
type HandlerFactoryFunc func(roomID string, push RoomPusher) Handler

func (f HandlerFactoryFunc) NewRoom(roomID string, push RoomPusher) Handler {
	return f(roomID, push)
}

// StaticHandler 兼容桥：单实例服务所有房间（= 旧 v2 单 Room 语义）。
// ⚠ 仅限无 Room 级状态的 Handler；有状态 Handler 必须走真工厂（结构隔离）。
func StaticHandler(h Handler) HandlerFactory { return staticFactory{h: h} }

type staticFactory struct{ h Handler }

func (s staticFactory) NewRoom(string, RoomPusher) Handler { return s.h }

// Lifecycle 是进程级生命周期钩子（可选）：配置读/开资源 → 起 worker → 收尾。
// Serve 装配后自动编排：Init（ROOMILLO_PLUGIN_CONFIG 注入）→ Start → 主循环；
// SHUTDOWN 帧 → Stop → 退出进程。无 Lifecycle 的插件收到 SHUTDOWN 直接退出。
//
// 存档哲学（D6 写穿为准）：Stop 只做 flush + 关资源——写穿型插件（diwansheets/
// chunkstore 等）进程被强杀也不丢数据；内存态插件才需要在 Stop 里做全量存档。
type Lifecycle interface {
	Init(cfg *Config) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Config 是宿主注入的进程级配置（ROOMILLO_PLUGIN_CONFIG env 指向的文件路径；
// 文件可能不存在——插件自行处理缺省）。旧 env 散件继续兼容。
type Config struct {
	ConfigPath string
}

// Server 是插件侧服务器：每流一条写泵 + 每 Room 一个 Handler 实例，包装
// go-plugin 主循环。Push/Notify（进程级）扇出到全部活跃房间——仅供进程级
// 服务（如 tail_log 全局监视引擎）使用；房间级推送一律走 RoomPusher。
type Server struct {
	name    string
	factory HandlerFactory
	lc      Lifecycle

	mu    sync.Mutex
	rooms map[string]*roomStream
	stop  sync.Once
}

// NewServer 建插件侧服务器（单实例兼容形态；有 Room 级状态请用 NewServerFactory）。
func NewServer(name string, h Handler) *Server {
	return NewServerFactory(name, StaticHandler(h))
}

// NewServerFactory 建工厂形态服务器（v3 推荐：每 Room 一个 Handler 实例）。
func NewServerFactory(name string, f HandlerFactory) *Server {
	return &Server{name: name, factory: f, rooms: map[string]*roomStream{}}
}

// SetLifecycle 挂进程级生命周期（Serve 前调用）。
func (s *Server) SetLifecycle(lc Lifecycle) { s.lc = lc }

// Push 进程级全员扇出（全部活跃房间各一份）。无活跃房间或单房间队列满即丢弃。
// ⚠ 房间归属明确的推送不要用这个——用工厂注入的 RoomPusher。
func (s *Server) Push(env types.Envelope) {
	payload, err := marshalEnv(env)
	if err != nil {
		return
	}
	for _, rs := range s.snapshot() {
		s.sendTo(rs, &pluginv1.Frame{Plugin: s.name, Type: channel.FrameBroadcast, Payload: payload})
	}
}

// Notify 进程级定向单播扇出：members 是房间内成员 ID，每房间各投一份（宿主
// 侧按房间成员过滤）。仅供进程级服务使用；房间级单播走 RoomPusher.Notify。
func (s *Server) Notify(memberIDs []string, env types.Envelope) {
	payload, err := json.Marshal(map[string]any{"members": memberIDs, "env": env})
	if err != nil {
		return
	}
	for _, rs := range s.snapshot() {
		s.sendTo(rs, &pluginv1.Frame{Plugin: s.name, Type: channel.FrameNotify, Payload: payload})
	}
}

// After 进程级定时器（time.AfterFunc 到点回调）。房间级定时用 RoomPusher.After
//（流关闭自停）。保留兼容：main 装配期的进程级驱动。
func (s *Server) After(d time.Duration, fn func()) {
	time.AfterFunc(d, fn)
}

// Serve 阻塞运行子进程插件主循环（cmd/*/main.go 一行调用）。
// Lifecycle 编排：Init(ROOMILLO_PLUGIN_CONFIG) → Start → 主循环；
// SHUTDOWN → Stop → 进程退出。Init/Start 失败 = fail-closed（stderr + exit 1）。
func (s *Server) Serve() {
	if s.lc != nil {
		cfg := &Config{ConfigPath: os.Getenv("ROOMILLO_PLUGIN_CONFIG")}
		if err := s.lc.Init(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "dynamic %s: lifecycle init 失败(fail-closed): %v\n", s.name, err)
			os.Exit(1)
		}
		if err := s.lc.Start(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "dynamic %s: lifecycle start 失败(fail-closed): %v\n", s.name, err)
			os.Exit(1)
		}
	}
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         map[string]plugin.Plugin{s.name: newChannelPlugin(s)},
		GRPCServer:      plugin.DefaultGRPCServer,
	})
}

// shutdown SHUTDOWN 帧的唯一处理：Stop（全进程收尾窗口）→ 退出。
// go-plugin v1.8 无优雅主循环退出——存档完成后退出是唯一通道（fail-closed
// 哲学：收尾失败也要退，宿主侧超时 Kill 兜底）。
func (s *Server) shutdown() {
	s.stop.Do(func() {
		if s.lc != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.lc.Stop(ctx)
		}
		osExit(0)
	})
}

// osExit 注入点（单测捕获，真进程 = os.Exit）。
var osExit = os.Exit

// ---- 每房间流上下文 ----

// sendBuf 每流写泵队列深度。recv loop 串行调用下在途 ≤1；后台推送洪峰满队
// 即丢弃（推送尽力而为，客户端轮询兜底——与 v2 语义一致）。
const sendBuf = 256

type roomStream struct {
	roomID   string
	h        Handler // 控制流（roomID==""）为 nil
	send     chan *pluginv1.Frame
	done     chan struct{} // closeRoom 末尾关闭——After 守卫用
	pumpDone chan struct{}
	mu       sync.Mutex
	closed   bool
}

func (s *Server) snapshot() []*roomStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*roomStream, 0, len(s.rooms))
	for _, rs := range s.rooms {
		out = append(out, rs)
	}
	return out
}

// sendTo 单房间投递（closed 后静默丢弃；send chan 只在持 mu 且未 closed 时
// close——发送方无 panic 竞态）。
func (s *Server) sendTo(rs *roomStream, f *pluginv1.Frame) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.closed {
		return
	}
	select {
	case rs.send <- f:
	default:
	}
}

// openRoom 注册房间流（同 ID 残留旧流先标关闭——rebind 重复注册的防御）。
func (s *Server) openRoom(rs *roomStream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.rooms[rs.roomID]; old != nil && old != rs {
		old.mu.Lock()
		old.closed = true
		close(old.send)
		old.mu.Unlock()
		close(old.done)
	}
	s.rooms[rs.roomID] = rs
}

// closeRoom 流收尾（Channel goroutine 内调用）：先 CloseRoom（存档窗口，推送
// 仍可用）→ 注销 → 关泵 → 等泵排空 → 关 done（After 链自停）。
func (s *Server) closeRoom(rs *roomStream) {
	if rs.h != nil {
		if rc, ok := rs.h.(RoomCloser); ok {
			rc.CloseRoom()
		}
	}
	s.mu.Lock()
	if s.rooms[rs.roomID] == rs {
		delete(s.rooms, rs.roomID)
	}
	s.mu.Unlock()
	rs.mu.Lock()
	rs.closed = true
	close(rs.send)
	rs.mu.Unlock()
	select {
	case <-rs.pumpDone:
	case <-time.After(2 * time.Second): // 泵被网络 Send 卡住的兜底
	}
	close(rs.done)
}

// roomPusher 是 RoomPusher 的实现（绑定单房间流）。
type roomPusher struct {
	s  *Server
	rs *roomStream
}

func (p *roomPusher) Push(env types.Envelope) {
	payload, err := marshalEnv(env)
	if err != nil {
		return
	}
	p.s.sendTo(p.rs, &pluginv1.Frame{Plugin: p.s.name, Type: channel.FrameBroadcast, Payload: payload})
}

func (p *roomPusher) Notify(memberIDs []string, env types.Envelope) {
	payload, err := json.Marshal(map[string]any{"members": memberIDs, "env": env})
	if err != nil {
		return
	}
	p.s.sendTo(p.rs, &pluginv1.Frame{Plugin: p.s.name, Type: channel.FrameNotify, Payload: payload})
}

// After 房间作用域定时：流关闭（done closed）后回调链自然停止——fn 仍会执行
// 一次判空检查，自续期链条到此为止，goroutine/timer 无泄漏。
func (p *roomPusher) After(d time.Duration, fn func()) {
	time.AfterFunc(d, func() {
		select {
		case <-p.rs.done:
			return
		default:
			fn()
		}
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
