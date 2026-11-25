package innerdb_test

import (
	"encoding/json"
	"testing"

	"roomillo/plugin/exampleinnerdb/innerdb"
)

func TestSetGetCollect(t *testing.T) {
	p := innerdb.New(innerdb.NewMemoryStore())

	if err := p.Set("room1", "presence/alice", json.RawMessage(`{"x":1,"y":2}`)); err != nil {
		t.Fatal(err)
	}
	if err := p.Set("room1", "presence/bob", json.RawMessage(`{"x":3,"y":4}`)); err != nil {
		t.Fatal(err)
	}
	if err := p.Set("room2", "presence/carol", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}

	// 单点读 + 命名空间隔离
	v, ok, err := p.Get("room1", "presence/alice")
	if err != nil || !ok || !json.Valid(v) {
		t.Fatalf("bad get: %v %v", ok, err)
	}
	if _, ok, _ := p.Get("room1", "presence/carol"); ok {
		t.Fatal("room2 data leaked into room1")
	}

	// 前缀收集（订阅初始同步）
	kv, err := p.Collect("room1", "presence")
	if err != nil || len(kv) != 2 {
		t.Fatalf("bad collect: %v", kv)
	}

	// 非法路径拒绝
	if err := p.Set("room1", "../escape", json.RawMessage(`1`)); err == nil {
		t.Fatal("path traversal accepted")
	}
	// 非法 JSON 拒绝
	if err := p.Set("room1", "bad", json.RawMessage(`{nope`)); err == nil {
		t.Fatal("invalid json accepted")
	}
}
