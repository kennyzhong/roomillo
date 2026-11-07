package e2e

// TestPerfCatchConsoleProbe：订阅 Console 总线，捞 goplugin/slg_perf_catch 的
// 插件侧 stderr（log.Printf 都落这里）——排障插件子进程早夭死因。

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

func TestPerfCatchConsoleProbe(t *testing.T) {
	cookie := loginCookie(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://127.0.0.1:8090/api/console/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{"roomillo_session=" + cookie}},
	})
	if err != nil {
		t.Skipf("console ws 未启动：%v", err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "")

	// 订阅：全源 INFO（不筛源，goplugin 前缀在条目里再筛），回放 ring 全量
	if err := ws.Write(ctx, websocket.MessageText,
		[]byte(`{"op":"subscribe","level":"INFO","sources":[],"lastEventId":0}`)); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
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
				ID     uint64 `json:"id"`
				Level  string `json:"level"`
				Source string `json:"source"`
				Msg    string `json:"msg"`
				TS     string `json:"ts"`
			} `json:"e"`
		}
		if json.Unmarshal(raw, &msg) != nil || msg.Op != "entry" {
			continue
		}
		if strings.Contains(msg.E.Source, "slg_perf_catch") || strings.Contains(msg.E.Msg, "slg_perf_catch") ||
			strings.Contains(msg.E.Msg, "goplugin") || strings.Contains(msg.E.Source, "goplugin") {
			n++
			fmt.Printf("  [%s] %s | %s | %.200s\n", msg.E.TS, msg.E.Source, msg.E.Level, msg.E.Msg)
		}
	}
	fmt.Printf("  [probe] 共 %d 条相关条目\n", n)
}
