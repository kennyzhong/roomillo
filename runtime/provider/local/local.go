// Package local 是 Local Provider：插件与 Room 同进程，调用为普通函数调用。
// 等价于设计文档 7.2。gRPC Provider（Phase D）实现同一 Provider 接口，
// 用 hashicorp go-plugin 启动子进程——Room/Feature 不感知差异。
package local

import (
	"fmt"
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

type Local struct {
	mu        sync.RWMutex
	factories map[string]types.PluginFactory
}

func New() *Local {
	return &Local{factories: map[string]types.PluginFactory{}}
}

// Register 注册插件工厂。工厂闭包负责装配插件的外部依赖（如适配器）。
func (l *Local) Register(name string, ff types.PluginFactory) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.factories[name] = ff
}

func (l *Local) Instantiate(name string) (types.Plugin, error) {
	l.mu.RLock()
	ff, ok := l.factories[name]
	l.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("local provider: unknown plugin %q", name)
	}
	return ff()
}

func (l *Local) Close() error { return nil }
