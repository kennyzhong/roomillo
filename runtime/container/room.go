// Package container 是容器抽象：Room Actor、RoomManager、PluginServer。
// 等价于设计文档第 8 章的结构。
package container

import (
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"roomillo/sdk/types"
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
	from string            // 业务消息的发送者 connID
	env  types.Envelope   // 业务消息
	sub  types.Subscriber // join/leave 的目标成员
	fn   func()           // 定时回调（Actor 循环内执行）
}

type room struct {
	id       string
	mailbox  chan message
	quit     chan struct{}
	done     chan struct{}
	closed   atomic.Bool
	members  map[string]types.Subscriber
	plugins  map[string]types.Plugin
	features map[string]types.Feature
	log      *slog.Logger
}

func newRoom(id string, mailboxSize int, log *slog.Logger) *room {
	if mailboxSize <= 0 {
		mailboxSize = 256
	}
	if log == nil {
		log = slog.Default()
	}
	return &room{
		id:       id,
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
func (r *room) ctx() types.RoomContext { return roomCtx{r} }

type roomCtx struct{ r *room }

func (c roomCtx) RoomID() string             { return c.r.id }
func (c roomCtx) Logger() *slog.Logger       { return c.r.log }
func (c roomCtx) Broadcast(env types.Envelope, exceptID string) { c.r.broadcast(env, exceptID) }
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
		r.log.Info("member joined", "member", m.sub.ID(), "total", len(r.members))
	case msgLeave:
		if sub, ok := r.members[m.from]; ok {
			delete(r.members, m.from)
			_ = sub.Close()
			r.log.Info("member left", "member", m.from, "total", len(r.members))
		}
	case msgTick:
		m.fn()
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
