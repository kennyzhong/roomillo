// Package container 是容器抽象：Room Actor、RoomManager、PluginServer。
// 等价于设计文档第 8 章的结构。
package container

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync/atomic"
	"time"

	"github.com/kennyzhong/roomillo-sdk/types"
)

var ErrMailboxFull = errors.New("mailbox full")

// messageKind 区分 mailbox 里的消息类别。
// join/leave/定时回调与业务消息走同一个队列——这是无锁模型的结构保证。
type messageKind int

const (
	msgEnvelope messageKind = iota
	msgJoin
	msgLeave
	msgTick
)

type message struct {
	kind messageKind
	from string           // 业务消息的发送者 connID
	env  types.Envelope   // 业务消息
	sub  types.Subscriber // join/leave 的目标成员
	fn   func()           // 定时回调（Actor 循环内执行）
}

type room struct {
	id         string
	typeName   string // Recipe.Type（管理页按类型聚类观测用）
	mailbox    chan message
	quit       chan struct{}
	done       chan struct{}
	closed     atomic.Bool
	members    map[string]types.Subscriber
	memberN    atomic.Int64 // 成员数（join/leave 在 mailbox 内维护——读安全）
	identities atomic.Value // []string 排序后的成员身份快照（join/leave 维护，T3 审计/展示口径）
	owner      atomic.Value // string：首个以非空身份进入的成员（D5 属主，粘滞不改选）；零值=空串未定
	plugins    map[string]types.Plugin
	features   map[string]types.Feature
	log        *slog.Logger

	// 空闲回收（ARCHITECTURE.md §6.2，cloudillo 对应：实例上限 + 逐出）：
	// 最后一个成员离开后起宽限计时（Manager 注入 grace 与销毁回调）；宽限期内
	// 有人 join 则取消。计时器经 mailbox（msgTick）触发——回收动作仍在 Actor
	// 循环内执行，"Room 是唯一写作者"不变。
	idleGrace     time.Duration
	onIdleTimeout func(roomID string) // Manager 注入；在 Actor 循环内调用
	idleTimerC    <-chan time.Time    // nil = 无待触发计时
	idleTimerStop chan struct{}       // 非 nil = 有待取消的计时器
}

func newRoom(id, typeName string, mailboxSize int, log *slog.Logger) *room {
	if mailboxSize <= 0 {
		mailboxSize = 256
	}
	if log == nil {
		log = slog.Default()
	}
	return &room{
		id:       id,
		typeName: typeName,
		mailbox:  make(chan message, mailboxSize),
		quit:     make(chan struct{}),
		done:     make(chan struct{}),
		members:  map[string]types.Subscriber{},
		plugins:  map[string]types.Plugin{},
		features: map[string]types.Feature{},
		log:      log.With("room", id),
	}
}

// ctx 返回递给 Plugin/Feature 的能力句柄。
// MemberCount 当前成员数（原子计数，跨 goroutine 读安全）。
func (r *room) MemberCount() int64 { return r.memberN.Load() }

// refreshIdentities 在 mailbox goroutine 内重建身份快照（join/leave 调用）。
// 身份来自成员的 Identity()（T3：WSMember 携带会话/token 身份；cN 是连接流水号，
// identity 才是审计/定向/展示口径）。
func (r *room) refreshIdentities() {
	out := make([]string, 0, len(r.members))
	for _, sub := range r.members {
		if im, ok := sub.(interface{ Identity() string }); ok {
			if id := im.Identity(); id != "" {
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	r.identities.Store(out)
}

// claimOwner 记录首个以非空身份进入的成员为属主（Actor 循环内调用）。
// 粘滞：属主离开不改选（diwan fileacl owner 语义——保护不因创建者离线失效）。
func (r *room) claimOwner(sub types.Subscriber) {
	if im, ok := sub.(interface{ Identity() string }); ok {
		if id := im.Identity(); id != "" {
			// 仅 Actor 循环内调用（串行），Load-or-Store 即粘滞；atomic.Value
			// 首存要求 Store/CAS(nil)，零值无法作 CAS 目标。
			if _, has := r.owner.Load().(string); !has {
				r.owner.Store(id)
			}
		}
	}
}

// identityOf 解析成员真实身份（Actor 循环内调用；跨 goroutine 场景走 mail化路径，
// 不做无锁读）。duck-typing 同 refreshIdentities——Subscriber 接口不带 Identity。
func (r *room) identityOf(memberID string) string {
	if sub, ok := r.members[memberID]; ok {
		if im, ok := sub.(interface{ Identity() string }); ok {
			return im.Identity()
		}
	}
	return ""
}

// MemberIdentities 当前成员真实身份快照（原子读，跨 goroutine 安全）。
func (r *room) MemberIdentities() []string {
	if v, ok := r.identities.Load().([]string); ok {
		return v
	}
	return nil
}

func (r *room) ctx() types.RoomContext { return roomCtx{r: r} }

// ctxForPlugin 返回带插件归属的上下文副本——Logger() 的日志带 plugin=<name> 字段
// （Console 总线按此归源）。
func (r *room) ctxForPlugin(plugin string) types.RoomContext { return roomCtx{r: r, plugin: plugin} }

type roomCtx struct {
	r      *room
	plugin string
}

func (c roomCtx) RoomID() string { return c.r.id }
func (c roomCtx) Logger() *slog.Logger {
	if c.plugin != "" {
		return c.r.log.With("room", c.r.id, "plugin", c.plugin)
	}
	return c.r.log.With("room", c.r.id)
}
func (c roomCtx) Broadcast(env types.Envelope, exceptID string) { c.r.broadcast(env, exceptID) }
func (c roomCtx) Notify(ids []string, env types.Envelope)       { c.r.notify(ids, env) }

// IdentityOf/Owner（D5 fail-closed 执法的身份源）：见 types.RoomContext 契约。
func (c roomCtx) IdentityOf(memberID string) string { return c.r.identityOf(memberID) }

func (c roomCtx) Owner() string {
	if v, ok := c.r.owner.Load().(string); ok {
		return v
	}
	return ""
}

func (c roomCtx) After(d time.Duration, fn func()) {
	// 定时器到点后把回调作为消息投回 mailbox——回调在 Actor 循环内执行，
	// 这是"禁止插件起 goroutine"的合法替代路径。
	time.AfterFunc(d, func() { _ = c.r.pushMsg(message{kind: msgTick, fn: fn}) })
}

// ---- Room 接口实现（gate/manager 调用的公开面） ----

func (r *room) ID() string { return r.id }

func (r *room) Join(sub types.Subscriber) error {
	return r.pushMsg(message{kind: msgJoin, sub: sub})
}

func (r *room) Leave(connID string) error {
	return r.pushMsg(message{kind: msgLeave, from: connID})
}

func (r *room) Submit(from string, env types.Envelope) error {
	return r.pushMsg(message{kind: msgEnvelope, from: from, env: env})
}

func (r *room) Close() error {
	if r.closed.CompareAndSwap(false, true) {
		close(r.quit)
	}
	<-r.done // 等清理完成，调用方（Manager.Destroy）随后才能安全移除
	return nil
}

func (r *room) Done() <-chan struct{} { return r.done }

// ---- 内部：投递与主循环 ----

func (r *room) pushMsg(m message) error {
	if r.closed.Load() {
		return types.ErrRoomClosed
	}
	select {
	case r.mailbox <- m:
		return nil
	default:
		return ErrMailboxFull // 背压信号：由 gate 决定限流/拒绝
	}
}

// run 是 Room 的唯一 goroutine。所有状态变更都发生在这里。
func (r *room) run() {
	defer close(r.done)
	for {
		// 优先检查 quit，保证关闭后不再处理残留业务消息
		select {
		case <-r.quit:
			r.shutdown()
			return
		default:
		}
		select {
		case <-r.quit:
			r.shutdown()
			return
		case m := <-r.mailbox:
			r.handle(m)
		}
	}
}

func (r *room) handle(m message) {
	switch m.kind {
	case msgJoin:
		r.members[m.sub.ID()] = m.sub
		r.memberN.Store(int64(len(r.members)))
		r.claimOwner(m.sub)
		r.refreshIdentities()
		r.cancelIdleTimer()
		r.log.Info("member joined", "member", m.sub.ID(), "total", len(r.members))
	case msgLeave:
		if sub, ok := r.members[m.from]; ok {
			delete(r.members, m.from)
			r.memberN.Store(int64(len(r.members)))
			r.refreshIdentities()
			_ = sub.Close()
			r.log.Info("member left", "member", m.from, "total", len(r.members))
			if len(r.members) == 0 {
				r.armIdleTimer()
			}
		}
	case msgTick:
		m.fn()
		if m.fn != nil && r.idleTimerC != nil {
			// 由 armIdleTimer 装入的回调已把 idleTimerC 置位——回调执行后清理状态
			r.idleTimerC = nil
			r.idleTimerStop = nil
		}
	case msgEnvelope:
		r.dispatch(m)
	}
}

func (r *room) dispatch(m message) {
	f, ok := r.features[m.env.Feature]
	if !ok {
		r.replyErr(m.from, m.env, types.ErrCodeUnknownFeature,
			fmt.Sprintf("unknown feature %q", m.env.Feature))
		return
	}
	reply, err := f.Handle(m.from, m.env)
	if err != nil {
		code := types.ErrCodeInternal
		var se *types.StatusError
		if errors.As(err, &se) {
			code = se.Code
		}
		r.replyErr(m.from, m.env, code, err.Error())
		return
	}
	if reply != nil {
		r.reply(m.from, *reply)
	}
}

// notify 定向单播（C1）：命中的成员入出站队列，未命中静默跳过。
func (r *room) notify(ids []string, env types.Envelope) {
	for _, id := range ids {
		if sub, ok := r.members[id]; ok {
			_ = sub.Send(env)
		}
	}
}

// broadcast 异步扇出：只入各成员出站队列。慢消费者的丢弃策略在 Subscriber 实现里。
// 注意：同一个 Envelope 值会发给多个成员，Subscriber 实现不得修改它。
func (r *room) broadcast(env types.Envelope, exceptID string) {
	for id, sub := range r.members {
		if id == exceptID {
			continue
		}
		_ = sub.Send(env)
	}
}

func (r *room) reply(from string, env types.Envelope) {
	if sub, ok := r.members[from]; ok {
		_ = sub.Send(env)
	}
}

func (r *room) replyErr(from string, req types.Envelope, code int, msg string) {
	r.reply(from, types.Envelope{
		Ver:     types.Ver1,
		Flags:   types.FlagResponse,
		Feature: req.Feature,
		Op:      req.Op,
		ReqID:   req.ReqID,
		ErrCode: code,
		Payload: []byte(msg),
	})
}

// armIdleTimer 最后一名成员离开后起宽限计时（Actor 循环内调用）。
// 计时到点经 mailbox 回流（并发契约：销毁动作在 Actor 循环内执行）。
func (r *room) armIdleTimer() {
	if r.idleGrace <= 0 || r.onIdleTimeout == nil {
		return // 未启用回收（PoC 配置）——Room 常驻
	}
	r.cancelIdleTimer()
	stop := make(chan struct{})
	r.idleTimerStop = stop
	timer := time.NewTimer(r.idleGrace)
	go func() {
		select {
		case <-timer.C:
			// 回流 mailbox；若此时已 quit，投递失败即放弃（Room 在关闭中）
			r.submitTick(func() {
				if len(r.members) == 0 {
					r.log.Info("room idle timeout, self-destroying")
					r.onIdleTimeout(r.id)
				}
			})
		case <-stop:
			timer.Stop()
		}
	}()
}

func (r *room) cancelIdleTimer() {
	if r.idleTimerStop != nil {
		close(r.idleTimerStop)
		r.idleTimerStop = nil
	}
}

// submitTick 非阻塞投递定时回调（mailbox 满时放弃——回收不致命，下次触发再来）。
func (r *room) submitTick(fn func()) {
	select {
	case r.mailbox <- message{kind: msgTick, fn: fn}:
	default:
	}
}

// Quit 请求 Actor 退出（不等待）。供 idle 回调在 Actor 循环内调用——
// Close 的同步等待在 Actor 循环内会自等待死锁。
func (r *room) Quit() error {
	if r.closed.Swap(true) {
		return nil
	}
	close(r.quit)
	return nil
}

// WaitDone 阻塞至 Actor 退出（shutdown 完成）。
func (r *room) WaitDone() {
	<-r.done
}

// shutdown 顺序对齐设计文档 10.3：Feature → Plugin → Subscriber。
func (r *room) shutdown() {
	r.log.Info("room shutting down")
	for _, f := range r.features {
		_ = f.Close()
	}
	for _, p := range r.plugins {
		_ = p.Close()
	}
	for _, sub := range r.members {
		_ = sub.Close()
	}
	r.members = map[string]types.Subscriber{}
}
