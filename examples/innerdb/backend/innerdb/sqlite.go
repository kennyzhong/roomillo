// SQLiteStore：Store 接口的 SQLite 持久化实现。纯 Go 驱动 modernc.org/sqlite
// （无 cgo，Windows 可用）。写穿（write-through）：Plugin 的内存 map 是读缓存，
// Set 落库；Room 创建时经 Init→LoadAll 水合。
//
// 表形状：rtdb(root, path, val)——root = Room ID（每 Room 一棵子树，天然隔离）；
// path = 规整后的路径；val = JSON 文本。删除语义 PoC 尚无（只有 set），
// 故无需 tombstone。（表名沿用 rtdb：与既有 rtdb.db 数据文件兼容。）
package innerdb

import (
	"database/sql"
	"encoding/json"
	"sync"

	_ "modernc.org/sqlite"
)

type SQLiteStore struct {
	mu sync.Mutex // 写串行；LoadAll 走同一把锁（PoC 量级足够）
	db *sql.DB
}

// NewSQLiteStore 打开（必要时创建）SQLite 文件并建表。
func NewSQLiteStore(path string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// modernc/sqlite 写并发受限——单连接 + 应用层互斥最稳
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS rtdb (
		root TEXT NOT NULL,
		path TEXT NOT NULL,
		val  TEXT NOT NULL,
		PRIMARY KEY (root, path)
	)`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLiteStore{db: db}, nil
}

// Close 释放底层连接（宿主退出/测试清理用）。
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) LoadAll(root string) (map[string]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT path, val FROM rtdb WHERE root = ?`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var pth, val string
		if err := rows.Scan(&pth, &val); err != nil {
			return nil, err
		}
		out[pth] = json.RawMessage(val)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) Set(root, p string, val json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO rtdb (root, path, val) VALUES (?, ?, ?)
		ON CONFLICT(root, path) DO UPDATE SET val = excluded.val`, root, p, string(val))
	return err
}
