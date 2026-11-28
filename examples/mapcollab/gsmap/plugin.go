// Package gsmap 是地图数据插件——设计文档 5.2：设置图块、查询区域、序列化。
// 每种数据类型对应一个插件：gsmap 只懂图块和区域，不知道"编辑会话"或
// "渲染"的存在（那是前端 deck.gl 的事，编排是 map_collab feature 的事）。
package gsmap

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// MapStore 是 gsmap 的持久化接口（接口归使用方，与 ydoc.CrdtAdapter 同思路）。
// 实现必须并发安全：多个 Room 的 Actor 都会调用。
type MapStore interface {
	LoadMap(mapID string) (*MapData, error)
	SaveMap(mapID string, data *MapData) error
}

// MapData 是一张地图的全部数据。TileKey 形如 "z/x/y"。
type MapData struct {
	Tiles map[string][]byte `json:"tiles"`
}

func NewMapData() *MapData { return &MapData{Tiles: map[string][]byte{}} }

// TileKey 拼接图块坐标键，坐标合法性在这里校验（数据规则属于插件）。
func TileKey(z, x, y int) (string, error) {
	if z < 0 || z > 24 {
		return "", fmt.Errorf("zoom out of range: %d", z)
	}
	if x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return "", fmt.Errorf("tile out of range z=%d x=%d y=%d", z, x, y)
	}
	return fmt.Sprintf("%d/%d/%d", z, x, y), nil
}

type Plugin struct {
	store MapStore
	maps  map[string]*MapData
}

func New(store MapStore) *Plugin { return &Plugin{store: store, maps: map[string]*MapData{}} }

func (p *Plugin) Name() string { return "gsmap" }

// Init/Close 满足 types.Plugin；gsmap 暂不需要 Room 能力（无定时任务/广播需求，
// 广播由 feature 编排），ctx 存着备用。
func (p *Plugin) Init(_ types.RoomContext) error { return nil }

func (p *Plugin) Close() error { return nil }

// ensure 惰性加载。只在 Actor 循环内调用。
func (p *Plugin) ensure(mapID string) (*MapData, error) {
	if m, ok := p.maps[mapID]; ok {
		return m, nil
	}
	m, err := p.store.LoadMap(mapID)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = NewMapData()
	}
	p.maps[mapID] = m
	return m, nil
}

// SetTile 设置一个图块。返回是否为新图块。
func (p *Plugin) SetTile(mapID string, z, x, y int, data []byte) (bool, error) {
	key, err := TileKey(z, x, y)
	if err != nil {
		return false, err
	}
	m, err := p.ensure(mapID)
	if err != nil {
		return false, err
	}
	_, existed := m.Tiles[key]
	m.Tiles[key] = data
	return !existed, p.store.SaveMap(mapID, m)
}

// Region 查询一层内矩形区域 [x0,y0]-[x1,y1] 的图块，按 key 排序返回。
func (p *Plugin) Region(mapID string, z, x0, y0, x1, y1 int) ([][2]int, [][]byte, error) {
	m, err := p.ensure(mapID)
	if err != nil {
		return nil, nil, err
	}
	type hit struct {
		x, y int
		data []byte
	}
	var hits []hit
	for key, data := range m.Tiles {
		var tz, tx, ty int
		if _, err := fmt.Sscanf(key, "%d/%d/%d", &tz, &tx, &ty); err != nil || tz != z {
			continue
		}
		if tx < x0 || tx > x1 || ty < y0 || ty > y1 {
			continue
		}
		hits = append(hits, hit{tx, ty, data})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].x != hits[j].x {
			return hits[i].x < hits[j].x
		}
		return hits[i].y < hits[j].y
	})
	coords := make([][2]int, len(hits))
	datas := make([][]byte, len(hits))
	for i, h := range hits {
		coords[i] = [2]int{h.x, h.y}
		datas[i] = h.data
	}
	return coords, datas, nil
}

// Serialize 整图序列化（JSON，PoC 可读）。
func (p *Plugin) Serialize(mapID string) ([]byte, error) {
	m, err := p.ensure(mapID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}
