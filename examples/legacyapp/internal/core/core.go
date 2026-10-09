// Package core 是存量业务核心 —— **零 roomillo 依赖**。
// 传统的 Go 写法：自己的锁、自己的事件总线。被包成插件时原样保留。
package core

import "sync"

// Event 是核心业务事件（存量事件总线的载荷）。
type Event struct {
	Kind string `json:"kind"` // "changed"
	N    int    `json:"n"`
}

// Counter 是一个内存计数器服务（代表任意存量业务：CRUD 表、报表引擎…）。
type Counter struct {
	mu        sync.Mutex
	n         int
	listeners []func(Event)
}

func New() *Counter { return &Counter{} }

// Add 业务操作：加增量并广播事件（存量事件总线惯例）。
func (c *Counter) Add(delta int) int {
	c.mu.Lock()
	c.n += delta
	n := c.n
	ls := append([]func(Event){}, c.listeners...)
	c.mu.Unlock()
	for _, fn := range ls {
		fn(Event{Kind: "changed", N: n})
	}
	return n
}

// Value 业务查询。
func (c *Counter) Value() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// OnEvent 订阅核心事件（返回取消函数）。
func (c *Counter) OnEvent(fn func(Event)) func() {
	c.mu.Lock()
	c.listeners = append(c.listeners, fn)
	i := len(c.listeners) - 1
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.listeners = append(c.listeners[:i], c.listeners[i+1:]...)
		c.mu.Unlock()
	}
}
