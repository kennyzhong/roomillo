package blob

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

var ErrNotFound = errors.New("blob not found")

// MemoryStore 内存实现（PoC / 测试用）。
type MemoryStore struct {
	mu    sync.RWMutex
	blobs map[string][]byte
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{blobs: map[string][]byte{}} }

func (s *MemoryStore) Put(data []byte) (string, error) {
	hash := HashOf(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	b := make([]byte, len(data))
	copy(b, data)
	s.blobs[hash] = b
	return hash, nil
}

func (s *MemoryStore) Get(hash string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.blobs[hash]
	if !ok {
		return nil, ErrNotFound
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out, nil
}

// FSStore 文件系统实现（等价 blob-adapter-fs）：内容寻址文件
// <root>/<hash 前 2 位>/<hash>，并发安全靠"同哈希内容相同"的不可变性。
type FSStore struct {
	root string
}

func NewFSStore(root string) (*FSStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &FSStore{root: root}, nil
}

func (s *FSStore) path(hash string) string {
	return filepath.Join(s.root, hash[:2], hash)
}

func (s *FSStore) Put(data []byte) (string, error) {
	hash := HashOf(data)
	p := s.path(hash)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	// 不可变内容：存在即跳过（同哈希 = 同内容，无需重写）
	if _, err := os.Stat(p); err == nil {
		return hash, nil
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	return hash, os.Rename(tmp, p) // 原子落盘，避免读到半截文件
}

func (s *FSStore) Get(hash string) ([]byte, error) {
	data, err := os.ReadFile(s.path(hash))
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return data, err
}
