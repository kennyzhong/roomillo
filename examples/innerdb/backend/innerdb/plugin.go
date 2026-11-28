// Package innerdb 是"内置数据库"样例——等价于 cloudillo-rs 的 cloudillo-rtdb
// （Firebase 风格实时 JSON 库）的 PoC 子集：路径寻址的键值树，
// set/get/订阅变更。多端冲突合并、离线缓冲、权限规则等完整能力见仓 README。
//
// 存储：扁平 map，路径 "a/b/c" 为键——不建嵌套树结构，语义等价且可读。
package innerdb

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

var (
	errBadPath     = errors.New("innerdb: bad path")
	errInvalidJSON = errors.New("innerdb: payload is not valid json")
)

// Store 持久化接口（接口归使用方）。实现必须并发安全。
type Store interface {
	LoadAll(root string) (map[string]json.RawMessage, error)
	Set(root, p string, val json.RawMessage) error
}

type Plugin struct {
	store Store
	root  string                     // 本 Room 的命名空间根（Init 时确定）
	data  map[string]json.RawMessage // key = "root/path"
}

func New(store Store) *Plugin { return &Plugin{store: store, data: map[string]json.RawMessage{}} }

func (p *Plugin) Name() string { return PluginName }

// Init 确定本 Room 的命名空间根并从 store 水合（重启恢复语义：进程重启后数据回读）。
// 仅在 store 支持 LoadAll 时水合；Room 内数据随后为读缓存 + 写穿。
func (p *Plugin) Init(ctx types.RoomContext) error {
	p.root = ctx.RoomID()
	loaded, err := p.store.LoadAll(p.root)
	if err != nil {
		return err
	}
	for k, v := range loaded {
		p.data[p.root+"/"+k] = v
	}
	return nil
}

func (p *Plugin) Close() error { return nil }

// normalize 校验并规整路径：非空、不含 ".."、无首尾斜杠。
// 数据规则属于插件：路径是 innerdb 的"地址"，合法性在这里把关。
func normalize(p string) (string, error) {
	if strings.Contains(p, "..") {
		return "", errBadPath // Clean 会悄悄吃掉 ".."，必须在清洗前拒绝
	}
	p = strings.Trim(path.Clean("/"+strings.Trim(p, "/")), "/")
	if p == "" {
		return "", errBadPath
	}
	return p, nil
}

// Set 写入一个路径。val 必须是合法 JSON 值。
func (p *Plugin) Set(root, pth string, val json.RawMessage) error {
	key, err := normalize(pth)
	if err != nil {
		return err
	}
	if !json.Valid(val) {
		return errInvalidJSON
	}
	full := root + "/" + key
	if err := p.store.Set(root, key, val); err != nil {
		return err
	}
	p.data[full] = val
	return nil
}

// Get 读一个路径；路径不存在返回 nil, false。
func (p *Plugin) Get(root, pth string) (json.RawMessage, bool, error) {
	key, err := normalize(pth)
	if err != nil {
		return nil, false, err
	}
	v, ok := p.data[root+"/"+key]
	return v, ok, nil
}

// Collect 返回 root 下某前缀的全部键值（订阅初始同步用）。
func (p *Plugin) Collect(root, prefix string) (map[string]json.RawMessage, error) {
	prefix, err := normalize(prefix)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	prefix = root + "/" + prefix
	for k, v := range p.data {
		if strings.HasPrefix(k, prefix) {
			out[strings.TrimPrefix(k, root+"/")] = v
		}
	}
	return out, nil
}

// ---- 内存实现 ----

type MemoryStore struct {
	mu   sync.Mutex
	data map[string]json.RawMessage
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{data: map[string]json.RawMessage{}} }

func (s *MemoryStore) LoadAll(root string) (map[string]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]json.RawMessage{}
	for k, v := range s.data {
		if strings.HasPrefix(k, root+"/") {
			out[strings.TrimPrefix(k, root+"/")] = v
		}
	}
	return out, nil
}

func (s *MemoryStore) Set(root, p string, val json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[root+"/"+p] = val
	return nil
}
