// Package gsstat 是 GS 指标插件——设计文档 5.2：上报指标、查询最新、查询历史。
// 只懂数值序列，不知道指标代表在线人数还是延迟。
package gsstat

import (
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// StatStore 持久化接口（接口归使用方）。实现必须并发安全。
type StatStore interface {
	Append(seriesID string, p Point) error
	Load(seriesID string) ([]Point, error)
}

// Point 是一个指标采样。
type Point struct {
	Ts  int64   `json:"ts"`  // unix 毫秒
	Val float64 `json:"val"`
}

const maxHistory = 4096 // 每序列内存上限，超出丢最旧（PoC 策略）

type Plugin struct {
	store   StatStore
	series  map[string][]Point
	latestT map[string]int64 // 最新写入时间戳，用于乱序丢弃
}

func New(store StatStore) *Plugin {
	return &Plugin{
		store:   store,
		series:  map[string][]Point{},
		latestT: map[string]int64{},
	}
}

func (p *Plugin) Name() string { return "gsstat" }

func (p *Plugin) Init(_ types.RoomContext) error { return nil }

func (p *Plugin) Close() error { return nil }

// SeriesID 由 GS 标识与指标名组成（数据规则属于插件）。
func SeriesID(gs, metric string) string { return gs + "/" + metric }

// Report 上报一个采样。时间戳回退的采样直接丢弃（乱序保护）。
func (p *Plugin) Report(gs, metric string, pt Point) error {
	id := SeriesID(gs, metric)
	if pt.Ts <= p.latestT[id] {
		return nil // 乱序/重复采样静默忽略
	}
	p.latestT[id] = pt.Ts
	if err := p.store.Append(id, pt); err != nil {
		return err
	}
	p.series[id] = append(p.series[id], pt)
	if len(p.series[id]) > maxHistory {
		p.series[id] = p.series[id][len(p.series[id])-maxHistory:]
	}
	return nil
}

// Latest 返回最新一个采样。
func (p *Plugin) Latest(gs, metric string) (Point, bool) {
	id := SeriesID(gs, metric)
	s := p.series[id]
	if len(s) == 0 {
		return Point{}, false
	}
	return s[len(s)-1], true
}

// History 返回最近 limit 个采样（时间升序）。
func (p *Plugin) History(gs, metric string, limit int) []Point {
	id := SeriesID(gs, metric)
	s := p.series[id]
	if limit <= 0 || limit > len(s) {
		limit = len(s)
	}
	out := make([]Point, limit)
	copy(out, s[len(s)-limit:])
	return out
}

// MemoryStore 内存实现。
type MemoryStore struct {
	mu      sync.Mutex
	series  map[string][]Point
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{series: map[string][]Point{}} }

func (s *MemoryStore) Append(seriesID string, pt Point) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series[seriesID] = append(s.series[seriesID], pt)
	return nil
}

func (s *MemoryStore) Load(seriesID string) ([]Point, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Point, len(s.series[seriesID]))
	copy(out, s.series[seriesID])
	return out, nil
}
