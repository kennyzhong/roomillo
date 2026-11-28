package innerdb_test

// SQLiteStore 往返 + Plugin 水合单测（重启恢复语义）。

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"roomillo/plugin/exampleinnerdb/innerdb"
	"github.com/kennyzhong/roomillo-sdk/types"
)

func mustSQLite(t *testing.T, path string) *innerdb.SQLiteStore {
	t.Helper()
	store, err := innerdb.NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestSQLiteStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := mustSQLite(t, filepath.Join(dir, "test.db"))
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Set("room1", "maps/d1/units/1", json.RawMessage(`{"hp":3}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("room1", "maps/d1/meta", json.RawMessage(`{"name":"测试"}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("room2", "other", json.RawMessage(`"x"`)); err != nil {
		t.Fatal(err)
	}

	got, err := store.LoadAll("room1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("room1 应有 2 键，got %v", got)
	}
	if string(got["maps/d1/units/1"]) != `{"hp":3}` {
		t.Fatalf("units/1 值不符: %v", got["maps/d1/units/1"])
	}
	if string(got["maps/d1/meta"]) != `{"name":"测试"}` {
		t.Fatalf("meta 值不符: %v", got["maps/d1/meta"])
	}
	if _, ok := got["other"]; ok {
		t.Fatal("room2 的键不应出现在 room1")
	}

	// upsert：同路径覆盖
	if err := store.Set("room1", "maps/d1/units/1", json.RawMessage(`{"hp":9}`)); err != nil {
		t.Fatal(err)
	}
	got, _ = store.LoadAll("room1")
	if string(got["maps/d1/units/1"]) != `{"hp":9}` {
		t.Fatalf("upsert 后值不符: %v", got["maps/d1/units/1"])
	}
}

// fakeCtx 满足 types.RoomContext（innerdb 只用 RoomID）。
type fakeCtx struct{ id string }

func (c fakeCtx) RoomID() string                       { return c.id }
func (c fakeCtx) Logger() *slog.Logger                 { return slog.Default() }
func (c fakeCtx) Broadcast(_ types.Envelope, _ string) {}
func (c fakeCtx) Notify(_ []string, _ types.Envelope)  {}
func (c fakeCtx) After(_ time.Duration, _ func())      {}
func (c fakeCtx) IdentityOf(_ string) string           { return "" }
func (c fakeCtx) Owner() string                        { return "" }
func (c fakeCtx) Deadline() (time.Time, bool)          { return time.Time{}, false }
func (c fakeCtx) Done() <-chan struct{}                { return nil }
func (c fakeCtx) Err() error                           { return nil }
func (c fakeCtx) Value(_ any) any                      { return nil }

var _ types.RoomContext = fakeCtx{}
var _ context.Context = fakeCtx{}

// TestPluginSQLiteHydration：Plugin.Init 从 SQLite 水合（重启恢复语义）。
func TestPluginSQLiteHydration(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "innerdb.db")

	// "第一个进程"：写两个值（roomX）+ 邻 Room 一个值
	store1 := mustSQLite(t, db)
	t.Cleanup(func() { _ = store1.Close() })
	p1 := innerdb.New(store1)
	if err := p1.Set("roomX", "a/b", json.RawMessage(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := p1.Set("roomX", "a/c", json.RawMessage(`[1,2]`)); err != nil {
		t.Fatal(err)
	}
	if err := p1.Set("roomY", "z", json.RawMessage(`"other-room"`)); err != nil {
		t.Fatal(err)
	}

	// "第二个进程"：新 Plugin（同一 store 文件）→ Init 水合 roomX → 读回
	store2 := mustSQLite(t, db)
	t.Cleanup(func() { _ = store2.Close() })
	p2 := innerdb.New(store2)
	if err := p2.Init(fakeCtx{id: "roomX"}); err != nil {
		t.Fatal(err)
	}
	v, ok, err := p2.Get("roomX", "a/b")
	if err != nil || !ok || string(v) != `{"v":1}` {
		t.Fatalf("水合后 a/b 应为 {\"v\":1}，got %v ok=%v err=%v", v, ok, err)
	}
	v, ok, _ = p2.Get("roomX", "a/c")
	if !ok || string(v) != `[1,2]` {
		t.Fatalf("水合后 a/c 应为 [1,2]，got %v ok=%v", v, ok)
	}
	// roomY 未水合（本 Room 只见自己的子树）
	if _, ok, _ := p2.Get("roomX", "z"); ok {
		t.Fatal("roomY 的键不应出现在 roomX")
	}

	// 水合后写穿继续工作；第三个实例能读到
	if err := p2.Set("roomX", "a/d", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	store3 := mustSQLite(t, db)
	t.Cleanup(func() { _ = store3.Close() })
	p3 := innerdb.New(store3)
	if err := p3.Init(fakeCtx{id: "roomX"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := p3.Get("roomX", "a/d"); !ok {
		t.Fatal("写穿后新实例应能读到 a/d")
	}
}
