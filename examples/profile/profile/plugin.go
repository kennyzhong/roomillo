// Package profile 是用户资料插件——等价 cloudillo-profile 的 PoC 子集：
// 按用户存取键值资料。头像/blob 关联、联邦资料同步见 README。
package profile

import (
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// ProfileStore 持久化接口（接口归使用方）。实现必须并发安全。
type ProfileStore interface {
	Load(user string) (map[string]string, error)
	Save(user string, kv map[string]string) error
}

type Plugin struct {
	store ProfileStore
	data  map[string]map[string]string
}

func New(store ProfileStore) *Plugin {
	return &Plugin{store: store, data: map[string]map[string]string{}}
}

func (p *Plugin) Name() string { return "profile" }

func (p *Plugin) Init(_ types.RoomContext) error { return nil }

func (p *Plugin) Close() error { return nil }

func (p *Plugin) ensure(user string) (map[string]string, error) {
	if kv, ok := p.data[user]; ok {
		return kv, nil
	}
	kv, err := p.store.Load(user)
	if err != nil {
		return nil, err
	}
	if kv == nil {
		kv = map[string]string{}
	}
	p.data[user] = kv
	return kv, nil
}

func (p *Plugin) Get(user, key string) (string, bool, error) {
	kv, err := p.ensure(user)
	if err != nil {
		return "", false, err
	}
	v, ok := kv[key]
	return v, ok, nil
}

// Set 写入一个资料键。
func (p *Plugin) Set(user, key, value string) error {
	kv, err := p.ensure(user)
	if err != nil {
		return err
	}
	kv[key] = value
	return p.store.Save(user, kv)
}

// All 返回用户的全部资料。
func (p *Plugin) All(user string) (map[string]string, error) {
	kv, err := p.ensure(user)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(kv))
	for k, v := range kv {
		out[k] = v
	}
	return out, nil
}

// MemoryStore 内存实现。
type MemoryStore struct {
	mu   sync.Mutex
	users map[string]map[string]string
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{users: map[string]map[string]string{}}
}

func (s *MemoryStore) Load(user string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kv, ok := s.users[user]
	if !ok {
		return nil, nil
	}
	out := make(map[string]string, len(kv))
	for k, v := range kv {
		out[k] = v
	}
	return out, nil
}

func (s *MemoryStore) Save(user string, kv map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(kv))
	for k, v := range kv {
		out[k] = v
	}
	s.users[user] = out
	return nil
}
