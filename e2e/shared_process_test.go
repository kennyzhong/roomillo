package e2e

// TestSharedProcessP0 — v3 一进程多 Room 的核心防线 e2e（PLAN-SHARED-PROCESS
// §3 阶段 2 验收）：
//  1. 同类型两房间 → **同一子进程 pid**（refcount 共享，不再每 Room 一进程）
//  2. 状态互不串（kit：example_crud records；自持 rpc：diwansheets overlays）
//  3. 一房间断开 → 另一房间存活、pid 不变（detach 语义）
//  4. 杀进程 → 房间 rebind 到**同一个新 pid**（代际仲裁，无重复进程）
//
// 服务器未起或未装配自动 Skip；pid 断言依赖 /api/plugins/<type>（installer
// 列表含该类型时可用，否则跳过 pid 部分、保留隔离断言）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// pluginPids 查某类型当前子进程 pid 集合（installer 未收录 → ok=false）。
func pluginPids(t *testing.T, cookie, typ string) ([]int, bool) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		baseURL+"/api/plugins/"+typ, nil)
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Skipf("服务器未启动：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var body struct {
		Data struct {
			Processes []struct {
				Pid int `json:"pid"`
			} `json:"processes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, false
	}
	pids := []int{}
	for _, p := range body.Data.Processes {
		if p.Pid > 0 {
			pids = append(pids, p.Pid)
		}
	}
	return pids, true
}

func crudCall(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	if err := wsjson.Write(context.Background(), ws, map[string]any{
		"v": 1, "flags": 1, "feature": "example_crud", "op": op, "reqId": 1, "payload": payload,
	}); err != nil {
		t.Fatal(err)
	}
	return envRead(t, ws)
}

// TestSharedProcessCrudIsolation kit 插件（example_crud）的同进程隔离 + pid 共享。
func TestSharedProcessCrudIsolation(t *testing.T) {
	cookie := loginCookie(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	roomA, roomB := "p0-crud-a-"+suffix, "p0-crud-b-"+suffix

	wsA := dialWSWithCookie(t, cookie)
	defer wsA.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsA, roomA, "example_crud")
	wsB := dialWSWithCookie(t, cookie)
	defer wsB.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsB, roomB, "example_crud")

	// 1) 同一子进程
	pids, ok := pluginPids(t, cookie, "example_crud")
	if ok {
		if len(pids) != 1 {
			t.Fatalf("两房间应共享一个子进程，pids=%v", pids)
		}
		t.Logf("shared pid=%d", pids[0])
	}

	// 2) 状态互不串：A 写、B 看不到
	m := crudCall(t, wsA, "add", map[string]any{"name": "P0-A-secret"})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("A add 失败: %v", m)
	}
	listItems := func(ws *websocket.Conn) []any {
		m := crudCall(t, ws, "list", map[string]any{})
		if code, _ := m["errCode"].(float64); code != 0 {
			t.Fatalf("list 失败: %v", m)
		}
		pm, _ := m["payload"].(map[string]any)
		items, _ := pm["items"].([]any)
		return items
	}
	if items := listItems(wsB); len(items) != 0 {
		t.Fatalf("B 房间不应看到 A 的 records（P0 串房！）: %v", items)
	}
	if items := listItems(wsA); len(items) != 1 {
		t.Fatalf("A 房间应有 1 条 record: %v", items)
	}

	// 3) A 断开（detach）→ B 存活、pid 不变
	_ = wsA.Close(websocket.StatusNormalClosure, "")
	time.Sleep(300 * time.Millisecond)
	m = crudCall(t, wsB, "list", map[string]any{})
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("A 断开后 B list 失败: %v", m)
	}
	if ok {
		pids2, _ := pluginPids(t, cookie, "example_crud")
		if len(pids2) != 1 || pids2[0] != pids[0] {
			t.Fatalf("detach 后进程应存活不变: before=%v after=%v", pids, pids2)
		}
	}

	// 4) 杀进程 → B 房间 rebind（下一次 op 自动重试）→ 单一新 pid
	//    （taskkill 是 Windows 语法；其他平台此门由 devhost 测试覆盖，e2e 跳过）
	if runtime.GOOS != "windows" {
		t.Log("非 windows：跳过 taskkill rebind 门")
		return
	}
	if ok && len(pids) == 1 {
		if err := exec.Command("taskkill", "/F", "/PID", fmt.Sprint(pids[0])).Run(); err != nil {
			t.Fatalf("taskkill 插件进程: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
		m = crudCall(t, wsB, "list", map[string]any{}) // rebind 重试后成功
		if code, _ := m["errCode"].(float64); code != 0 {
			t.Fatalf("rebind 后 B list 失败: %v", m)
		}
		pids3, _ := pluginPids(t, cookie, "example_crud")
		if len(pids3) != 1 {
			t.Fatalf("rebind 后应恰好一个子进程（代际仲裁）: %v", pids3)
		}
		if pids3[0] == pids[0] {
			t.Fatalf("rebind 后应是新进程: old=%d new=%d", pids[0], pids3[0])
		}
		t.Logf("rebind: %d -> %d", pids[0], pids3[0])
	}
}

// TestSharedProcessDiwanIsolation 自持 rpc 插件（diwansheets）的同进程隔离：
// overlays 是 v2 时代进程全局的死角（现 per-room），必须互不可见。
func TestSharedProcessDiwanIsolation(t *testing.T) {
	cookie := loginCookie(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	roomA, roomB := "p0-dw-a-"+suffix, "p0-dw-b-"+suffix

	wsA := dialWSWithCookie(t, cookie)
	defer wsA.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsA, roomA, "diwansheets")
	wsB := dialWSWithCookie(t, cookie)
	defer wsB.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, wsB, roomB, "diwansheets")

	if pids, ok := pluginPids(t, cookie, "diwansheets"); ok && len(pids) != 1 {
		t.Fatalf("两房间应共享一个子进程，pids=%v", pids)
	}

	chartItem := map[string]any{"id": "cht_p0", "type": "column", "range": "A1:B2"}
	ovWrite(t, wsA, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 1,
		"payload": map[string]any{"kind": "chart", "key": "cht_p0", "item": chartItem},
	})
	mA := envRead(t, wsA)
	if code, _ := mA["errCode"].(float64); code != 0 {
		t.Fatalf("A ov_set 失败: %v", mA)
	}

	// B 的快照不应含 A 的 overlay（持久层与内存双重 room 维度）
	for _, c := range []struct {
		name string
		ws   *websocket.Conn
		want bool
	}{{"A", wsA, true}, {"B", wsB, false}} {
		ovWrite(t, c.ws, map[string]any{
			"v": 1, "flags": 1, "feature": "diwansheets", "op": "get_snapshot", "reqId": 2,
			"payload": map[string]any{"book": "bk"},
		})
		m := envRead(t, c.ws)
		if code, _ := m["errCode"].(float64); code != 0 {
			t.Fatalf("%s get_snapshot 失败: %v", c.name, m)
		}
		snapPayload, _ := m["payload"].(map[string]any)
		overlays, _ := snapPayload["overlays"].(map[string]any)
		has := overlays != nil && overlays["chart/cht_p0"] != nil
		if has != c.want {
			t.Fatalf("%s overlay 可见性错误: want=%v got overlays=%v", c.name, c.want, overlays)
		}
	}
}
