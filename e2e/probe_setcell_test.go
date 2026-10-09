package e2e

// 临时探针：向已打开的 diwansheets 编辑器（room=d1）注入 set_cell，
// 验证远端 op 走 setData 粒度渲染（自动化输入进不了网格编辑态）。
import (
	"testing"

	"github.com/coder/websocket"
)

func TestProbeSetCell(t *testing.T) {
	cookie := loginCookie(t)
	ws := dialWSWithCookie(t, cookie)
	defer ws.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, ws, "d1", "diwansheets")
	envWrite(t, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 1,
		"payload": map[string]any{
			"book": "d1", "key": "0:0:0", "v": "PROBE", "ts": 9999999999999, "by": "probe",
		},
	})
	m := envRead(t, ws)
	if code, _ := m["errCode"].(float64); code != 0 {
		t.Fatalf("set_cell 失败: %v", m)
	}
}

// websocket import placeholder（与其它 smoke 一致）
var _ = websocket.StatusNormalClosure
