package e2e

// TestCrudSmoke：example_crud（COLLAB-DESIGN C2 hub 场景）——
// A/B 双成员：watch records 定向推送（hub.Publish→Notify，非全房广播）、
// 页面在场（here→page 事件推给其他 watcher）、1对1 notify。
// 服务器未起自动 Skip。
import (
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCrudSmoke(t *testing.T) {
	cookie := loginCookie(t)
	room := fmt.Sprintf("smoke-crud-%d", time.Now().UnixNano())

	// A：join + watch records + watch page/crud + here
	wsA := dialWSWithCookie(t, cookie)
	defer wsA.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsA, room, "example_crud")
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "watch", "reqId": 1,
		"payload": map[string]any{"uri": "records"},
	})
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "watch", "reqId": 2,
		"payload": map[string]any{"uri": "page/crud"},
	})
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "here", "reqId": 3,
		"payload": map[string]any{"page": "crud", "mode": "edit"},
	})
	// A 的三个回执
	for i := 0; i < 3; i++ {
		if m := envRead(t, wsA); m["errCode"] != nil && m["errCode"].(float64) != 0 {
			t.Fatalf("A watch/here 失败: %v", m)
		}
	}

	// B：join + here（同一页）→ A 应收到 B 的 presence join 推送
	wsB := dialWSWithCookie(t, cookie)
	defer wsB.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsB, room, "example_crud")
	envWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "here", "reqId": 1,
		"payload": map[string]any{"page": "crud", "mode": "view"},
	})
	// B 的 here 回执
	m := envRead(t, wsB)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("B here 失败: %v", m)
	}
	// A 收到 B join 的 presence 事件（payload.data.member = B 的成员 ID）
	m = envRead(t, wsA)
	if op, _ := m["op"].(string); op != "pub" {
		t.Fatalf("A 应收到 presence pub，got %v", m)
	}
	pm, _ := m["payload"].(map[string]any)
	pdata, _ := pm["data"].(map[string]any)
	lastJoinedMember, _ := pdata["member"].(string)
	if lastJoinedMember == "" {
		t.Fatalf("presence 事件应含成员 ID: %v", m)
	}

	// B watch records 后，A add → B 收到 added 定向推送
	envWrite(t, wsB, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "watch", "reqId": 2,
		"payload": map[string]any{"uri": "records"},
	})
	envRead(t, wsB) // watch 回执
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "add", "reqId": 4,
		"payload": map[string]any{"name": "审批样例记录"},
	})
	// A 的 add 应答
	m = envRead(t, wsA)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("add 失败: %v", m)
	}
	// B 收到 added（定向）
	m = envRead(t, wsB)
	if op, _ := m["op"].(string); op != "pub" {
		t.Fatalf("B 应收到 records added，got %v", m)
	}

	// A notify B（1对1）：A 先拿 B 的成员 ID——B here 事件里带 member
	envWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": "notify", "reqId": 5,
		"payload": map[string]any{"member": lastJoinedMember, "text": "1对1 提醒"},
	})
	_ = envRead(t, wsA) // notify 回执
}
