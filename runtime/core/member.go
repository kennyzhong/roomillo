// Package core 是基础设施层（等价于 cloudillo-rs 的 cloudillo-core crate）。
//
// 职责红线（写死，防误用）：
//   - 这里的任何设施（工作池/调度器）不得用于执行 Room 的消息处理——
//     每 Room 一个 goroutine 的 Actor 语义不可被协程复用破坏；
//     工作池只服务 gate 的连接 I/O。
//
// 计划落点：pool.go（gate I/O）、scheduler.go（进程级定时任务与 Room 空闲回收，
// Room 内定时走 RoomContext.After）、auth.go（gate 的认证中间件）。
package core

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kennyzhong/roomillo-sdk/types"

	"github.com/coder/websocket"
)

// WSMember 是 types.Subscriber 的 WebSocket 实现：一个连接一个成员。
//
// Send 只入队（每成员独立出站队列 + 独立写 goroutine）——慢消费者绝不能
// 阻塞 Room Actor。队满丢弃并计数（生产实现应打点告警）。
type WSMember struct {
	id        string
	identity  string // 会话/token 身份（T3：cN 是连接流水号，identity 是审计/展示口径）
	conn      *websocket.Conn
	out       chan types.Envelope
	done      chan struct{}
	closeOnce sync.Once
	dropped   atomic.Uint64
}

func NewWSMember(id string, conn *websocket.Conn) *WSMember {
	return NewWSMemberWithIdentity(id, conn, "")
}

// NewWSMemberWithIdentity 携带真实身份建成员（cookie 会话或 scoped token sub）。
func NewWSMemberWithIdentity(id string, conn *websocket.Conn, identity string) *WSMember {
	m := &WSMember{
		id:       id,
		identity: identity,
		conn:     conn,
		out:      make(chan types.Envelope, 64),
		done:     make(chan struct{}),
	}
	go m.writePump()
	return m
}

func (m *WSMember) ID() string { return m.id }

// Identity 真实身份（空 = 未认证/匿名——PoC 不出现）。
func (m *WSMember) Identity() string { return m.identity }

// Dropped 返回慢消费者丢弃计数（观测用）。
func (m *WSMember) Dropped() uint64 { return m.dropped.Load() }

func (m *WSMember) Send(env types.Envelope) error {
	select {
	case m.out <- env:
		return nil
	case <-m.done:
		return nil // 已关闭，静默丢弃
	default:
		m.dropped.Add(1)
		return nil
	}
}

func (m *WSMember) Close() error {
	m.closeOnce.Do(func() {
		close(m.done)
		_ = m.conn.Close(websocket.StatusNormalClosure, "")
	})
	return nil
}

func (m *WSMember) writePump() {
	for {
		select {
		case <-m.done:
			return
		case env := <-m.out:
			b, err := json.Marshal(env)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = m.conn.Write(ctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
