// Package sheets 是表格数据插件——LWW（last-write-wins）单元格存储。
// 数据规则属于插件：单元格按 (客户端时间戳, 客户端ID) 仲裁，后写者胜。
// 运行位置由 Provider 决定：进程内（默认）或 go-plugin 子进程（进程隔离），
// Feature 只依赖 Core 接口，不感知差异。
package sheets

import (
	"strconv"
	"strings"
	"sync"
)

// Cell 是一个单元格的 LWW 状态。
type Cell struct {
	Val string `json:"v"`
	Ts  int64  `json:"ts"` // 客户端毫秒时间戳
	By  string `json:"by"` // 写者（并发同毫秒时按 By 字典序，保证全序确定）
}

// SheetStore 持久化接口（接口归使用方）。实现必须并发安全。
type SheetStore interface {
	Load(book string) (map[string]Cell, error)
	Save(book string, cells map[string]Cell) error
}

// CellKey 拼单元格坐标键："0:3:5" = 表0 行3 列5。
func CellKey(sheet, row, col int) string {
	return strconv.Itoa(sheet) + ":" + strconv.Itoa(row) + ":" + strconv.Itoa(col)
}

// ParseCellKey 拆键；非法返回 false。
func ParseCellKey(key string) (sheet, row, col int, ok bool) {
	parts := strings.Split(key, ":")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var err error
	if sheet, err = strconv.Atoi(parts[0]); err != nil {
		return 0, 0, 0, false
	}
	if row, err = strconv.Atoi(parts[1]); err != nil {
		return 0, 0, 0, false
	}
	if col, err = strconv.Atoi(parts[2]); err != nil {
		return 0, 0, 0, false
	}
	return sheet, row, col, true
}

// MemoryStore 内存实现（PoC）。
type MemoryStore struct {
	mu    sync.Mutex
	books map[string]map[string]Cell
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{books: map[string]map[string]Cell{}}
}

func (s *MemoryStore) Load(book string) (map[string]Cell, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cells, ok := s.books[book]
	if !ok {
		return nil, nil
	}
	out := make(map[string]Cell, len(cells))
	for k, v := range cells {
		out[k] = v
	}
	return out, nil
}

func (s *MemoryStore) Save(book string, cells map[string]Cell) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Cell, len(cells))
	for k, v := range cells {
		out[k] = v
	}
	s.books[book] = out
	return nil
}
