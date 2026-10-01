// Package gsmap 的内存 MapStore——PoC 用，生产换 SQLite/文件实现。
package gsmap

import "sync"

type MemoryStore struct {
	mu   sync.Mutex
	maps map[string]*MapData
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{maps: map[string]*MapData{}} }

func (s *MemoryStore) LoadMap(mapID string) (*MapData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.maps[mapID]
	if !ok {
		return nil, nil // 新地图
	}
	return cloneMap(m), nil
}

func (s *MemoryStore) SaveMap(mapID string, data *MapData) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maps[mapID] = cloneMap(data)
	return nil
}

func cloneMap(m *MapData) *MapData {
	out := NewMapData()
	for k, v := range m.Tiles {
		b := make([]byte, len(v))
		copy(b, v)
		out.Tiles[k] = b
	}
	return out
}
