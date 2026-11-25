package e2e

// 订阅 Console 总线，捞 goplugin/slg_big_perf 的 stderr（pull/seq 切换日志）——排障用。
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestBigPerfConsoleProbe(t *testing.T) {
	cookie := loginCookie(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://127.0.0.1:8090/api/console/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{"roomillo_session=" + cookie}},
	})
	if err != nil {
		t.Skipf("console ws: %v", err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	if err := ws.Write(ctx, websocket.MessageText,
		[]byte(`{"op":"subscribe","level":"INFO","sources":[],"lastEventId":0}`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	n := 0
	for time.Now().Before(deadline) {
		rctx, cctx := context.WithDeadline(context.Background(), deadline)
		_, raw, err := ws.Read(rctx)
		cctx()
		if err != nil {
			break
		}
		var msg struct {
			Op string `json:"op"`
			E  struct {
				Level  string `json:"level"`
				Source string `json:"source"`
				Msg    string `json:"msg"`
			} `json:"e"`
		}
		if json.Unmarshal(raw, &msg) != nil || msg.Op != "entry" {
			continue
		}
		if strings.Contains(msg.E.Source, "slg_big_perf") || strings.Contains(msg.E.Msg, "slg_big_perf") {
			n++
			fmt.Printf("[%s] %s\n", msg.E.Source, msg.E.Msg)
		}
	}
	fmt.Printf("== 共 %d 条 ==\n", n)
}
