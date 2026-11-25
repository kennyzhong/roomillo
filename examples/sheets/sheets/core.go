package sheets

import (
	"sort"
)

// Core 是 sheets 数据面的能力接口。Feature 只依赖它——进程内实现与
// go-plugin 子进程的 RPC 代理都满足此接口，Provider 决定实际运行位置。
type Core interface {
	SetCell(book, key string, c Cell) (bool, error)
	GetRegion(book string, sheet, r0, c0, r1, c1 int) (map[string]Cell, error)
}

// core 是数据逻辑的唯一实现（进程内与子进程共用这一份——等价实现的保证）。
type core struct {
	store SheetStore
	books map[string]map[string]Cell
}

func newCore(store SheetStore) *core {
	return &core{store: store, books: map[string]map[string]Cell{}}
}

func (c *core) ensure(book string) (map[string]Cell, error) {
	if b, ok := c.books[book]; ok {
		return b, nil
	}
	cells, err := c.store.Load(book)
	if err != nil {
		return nil, err
	}
	if cells == nil {
		cells = map[string]Cell{}
	}
	c.books[book] = cells
	return cells, nil
}

// SetCell 按 LWW 写入：仅当 (ts,by) 严格更新于现有值时生效。
// 返回是否实际生效（旧写入被丢弃，广播也可省略）。
func (c *core) SetCell(book, key string, cell Cell) (bool, error) {
	cells, err := c.ensure(book)
	if err != nil {
		return false, err
	}
	if old, ok := cells[key]; ok && (cell.Ts < old.Ts || (cell.Ts == old.Ts && cell.By <= old.By)) {
		return false, nil
	}
	cells[key] = cell
	return true, c.store.Save(book, cells)
}

// GetRegion 返回矩形区域内全部非空单元格，行优先排序。
func (c *core) GetRegion(book string, sheet, r0, c0, r1, c1 int) (map[string]Cell, error) {
	cells, err := c.ensure(book)
	if err != nil {
		return nil, err
	}
	out := map[string]Cell{}
	var keys []string
	for k := range cells {
		sh, r, col, ok := ParseCellKey(k)
		if !ok || sh != sheet || r < r0 || r > r1 || col < c0 || col > c1 {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = cells[k]
	}
	return out, nil
}

// 编译期保证。
var (
	_ Core = (*core)(nil)
)
