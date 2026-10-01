package ydoc

import "sync"

// CrdtAdapter 是 ydoc 插件私有的持久化接口。
// 等价于 cloudillo-rs 的 crdt-adapter trait，但按 Go 惯例定义在使用方
// （插件包内），而不是集中式 types——types 只放跨插件共享的协议
// （信封、错误码、Room/Plugin/Feature 接口）。这修正了设计文档 5.3 的位置。
// 未来 gsmap/gsstat 各自定义自己的适配器接口，互不牵连。
//
// 并发约定：适配器必须自己保证并发安全——多个 Room 的 Actor 都会调用。
type CrdtAdapter interface {
	// LoadDoc 返回该文档的快照与快照之后的全部 update（按序）。
	LoadDoc(docID string) (snapshot []byte, updates [][]byte, err error)
	// AppendUpdate 追加一条 update，返回序号（从 1 开始，单调递增）。
	// 序号即 Room 内全局顺序——广播顺序与之严格一致。
	AppendUpdate(docID string, update []byte) (seq int, err error)
	// StoreSnapshot 存储合并后的快照（由客户端上传，服务端不做 CRDT 合并）。
	StoreSnapshot(docID string, snapshot []byte) error
	Close() error
}

// MemoryStore 是 CrdtAdapter 的内存实现（PoC 用）。
// 生产替换为 SQLite/redb 实现时只动这里，插件与 Room 零改动——
// 这就是适配器接口要验证的可替换性。
type MemoryStore struct {
	mu   sync.Mutex
	docs map[string]*memDoc
}

type memDoc struct {
	snapshot []byte
	updates  [][]byte
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{docs: map[string]*memDoc{}}
}

func (s *MemoryStore) LoadDoc(docID string) ([]byte, [][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.docs[docID]
	if !ok {
		return nil, nil, nil // 新文档：空快照、零 update
	}
	return cloneBytes(d.snapshot), cloneUpdates(d.updates), nil
}

func (s *MemoryStore) AppendUpdate(docID string, update []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.docs[docID]
	if !ok {
		d = &memDoc{}
		s.docs[docID] = d
	}
	d.updates = append(d.updates, cloneBytes(update))
	return len(d.updates), nil
}

func (s *MemoryStore) StoreSnapshot(docID string, snapshot []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.docs[docID]
	if !ok {
		d = &memDoc{}
		s.docs[docID] = d
	}
	d.snapshot = cloneBytes(snapshot)
	return nil
}

func (s *MemoryStore) Close() error { return nil }

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func cloneUpdates(in [][]byte) [][]byte {
	out := make([][]byte, len(in))
	for i, b := range in {
		out[i] = cloneBytes(b)
	}
	return out
}
