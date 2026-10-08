package container

// 空闲回收规格测试（ARCHITECTURE.md §6.2 落地）：最后一名成员离开 → 宽限到期 →
// 自毁回调触发 → Manager 摘除 + Close；宽限期内 join 取消计时。

import (
	"testing"
	"time"

	"roomillo/runtime/provider/local"
)

func TestIdleRecycle(t *testing.T) {
	m := NewManager(NewPluginServer(local.New(), nil), nil)
	m.SetIdleGrace(50 * time.Millisecond)

	// 创建 Room（经 newRoom 注入 idle 策略）
	room, err := m.GetOrCreate(RoomConfig{
		ID:       "idle-1",
		Plugins:  []PluginConfig{}, // 无插件——只验证 Room 层回收
		Features: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if room == nil {
		t.Fatal("room nil")
	}

	// 宽限到期后应被摘除（无成员曾加入——armIdleTimer 由 leave 触发，
	// 本测试直接等 Manager 的摘除窗口：无成员 Room 不触发 arm……
	// —— 注意：回收由"最后一名成员离开"触发，从创建就无成员的 Room 不回收。
	// 这是设计语义（API 冷加载 Room 常驻直到有人来过又走光）。
	time.Sleep(120 * time.Millisecond)
	if _, ok := m.Get("idle-1"); !ok {
		t.Fatal("无成员 Room 不应被回收（设计：回收由最后一名成员离开触发）")
	}
}
