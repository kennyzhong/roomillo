package e2e

// TestLegacyAppSmoke：动态安装的存量应用样例（F2，backend=subprocess，通用透传 kit）——
// join → add（reqId 应答）→ changed 事件推送。
// 时序注：事件在插件 HandleRoom 内同步入写泵，可能先于应答帧到达——两个都要收全，
// 不假设先后。dynamic kit BROADCAST 含发起者。房间 id 带时间戳防跨次残留。
// 服务器未起或未安装该插件自动 Skip。
import (
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLegacyAppSmoke(t *testing.T) {
	cookie := loginCookie(t)
	room := fmt.Sprintf("smoke-legacy-%d", time.Now().UnixNano())
	ws := dialWSWithCookie(t, cookie)
	defer ws.Close(websocket.StatusNormalClosure, "")
	if reply := joinRoom(t, ws, room, "legacy_app"); reply["errCode"] != nil {
		// v3 批次：legacy_app v2 样例 exe 无法在 v3 宿主运行（握手 fail-loud，
		// 源码已不在工作区）——已退役至 installed_retired/，未装配即跳过。
		t.Skipf("legacy_app 未装配（样例已退役）：%v", reply)
	}

	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "legacy_app", "op": "add", "reqId": 1,
		"payload": map[string]any{"delta": 5},
	})
	var replyN float64 = -1
	var gotChanged bool
	for i := 0; i < 2 && (!gotChanged || replyN < 0); i++ {
		m := envRead(t, ws)
		switch m["op"] {
		case "changed":
			gotChanged = true
		default:
			if code, _ := m["errCode"].(float64); code != 0 {
				t.Fatalf("add 失败: %v", m)
			}
			pm, _ := m["payload"].(map[string]any)
			replyN = pm["n"].(float64)
		}
	}
	if !gotChanged || replyN != 5 {
		t.Fatalf("应答(n=%v)与事件推送(%v)都须到达", replyN, gotChanged)
	}

	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "legacy_app", "op": "value", "reqId": 2,
	})
	m := envRead(t, ws)
	pm, _ := m["payload"].(map[string]any)
	if pm["n"].(float64) != 5 {
		t.Fatalf("value 应读回 5: %v", m)
	}
}

// TestDataAppSmoke：动态安装的 F1+引擎形态（backend=innerdb）——join 后走
// 内置数据库 op 面（set/get），验证 D12 内置引擎绑定 wiring。
func TestDataAppSmoke(t *testing.T) {
	cookie := loginCookie(t)
	room := fmt.Sprintf("smoke-dataapp-%d", time.Now().UnixNano())
	ws := dialWSWithCookie(t, cookie)
	defer ws.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, ws, room, "data_app")

	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "innerdb", "op": "set", "reqId": 1,
		"payload": map[string]any{"path": "records/1", "val": map[string]any{"k": "v"}},
	})
	m := envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("set 失败: %v", m)
	}
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "innerdb", "op": "get", "reqId": 2,
		"payload": map[string]any{"path": "records/1"},
	})
	m = envRead(t, ws)
	pm, _ := m["payload"].(map[string]any)
	if pm == nil || pm["k"] != "v" {
		t.Fatalf("get 应读回写入值: %v", m)
	}
}
