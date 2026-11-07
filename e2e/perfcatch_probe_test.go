package e2e

// TestPerfCatchPushProbe：slg_perf_catch 推送链路探针（2026-11-05 联调排障用）。
// join perf-1 → state.get → 收 30s 帧；若零推送，30s 后二次 state.get 看 rev：
// rev>0 = poller 在跑（广播路径断）；rev 仍 0 = poller 没跑。

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
)

func TestPerfCatchPushProbe(t *testing.T) {
	ws := dialWS(t)
	ws.SetReadLimit(8 << 20) // 回执含 rows/events 可超 coder/websocket 默认 32KB 读限
	joinRoom(t, ws, "perf-1", "slg_perf_catch")

	// state.get：不带 apis
	ctx := context.Background()
	if err := wsjson.Write(ctx, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "slg_perf_catch", "op": "state.get",
		"payload": map[string]any{"withApis": false},
	}); err != nil {
		t.Fatalf("state.get 写失败: %v", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	updates := 0
	var lastRev float64
	var lastTickAt string
	for time.Now().Before(deadline) {
		rctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, raw, err := ws.Read(rctx)
		cancel()
		if err != nil {
			fmt.Printf("  [probe] Read 退出: %v\n", err)
			break
		}
		var env struct {
			Feature string          `json:"feature"`
			Op      string          `json:"op"`
			Flags   int             `json:"flags"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(raw, &env) != nil {
			fmt.Printf("  [probe] 非 Envelope 帧: %.80s\n", string(raw))
			continue
		}
		if env.Feature != "slg_perf_catch" {
			continue
		}
		var snap struct {
			Rev       int64  `json:"rev"`
			TickAt    string `json:"tickAt"`
			Scheduler struct {
				State    string `json:"state"`
				LastErr  string `json:"lastError"`
				Total    int    `json:"total"`
			} `json:"scheduler"`
			Settings struct {
				PollMS int64 `json:"pollMs"`
			} `json:"settings"`
		}
		if json.Unmarshal(env.Payload, &snap) == nil {
			fmt.Printf("  [probe] op=%s rev=%d tickAt=%s state=%s total=%d pollMs=%d lastError=%q\n",
				env.Op, snap.Rev, snap.TickAt, snap.Scheduler.State, snap.Scheduler.Total, snap.Settings.PollMS, snap.Scheduler.LastErr)
			lastRev = float64(snap.Rev)
			lastTickAt = snap.TickAt
		} else {
			fmt.Printf("  [probe] op=%s payload≈%.80s\n", env.Op, string(env.Payload))
		}
		if env.Op == "state.update" {
			updates++
		}
	}

	// 判定：收到 ≥1 帧 state.update 且 tickAt 非 zero = 后端 poll→推送链路通。
	// 注：deadline 到期会把 coder/websocket 连接一并关闭，收帧循环自然结束即正常路径。
	if updates == 0 {
		t.Fatalf("30s 内零 state.update 推送（最后 rev=%.0f tickAt=%q）——推送链路断", lastRev, lastTickAt)
	}
	if lastTickAt == "" || lastTickAt[:4] == "0001" {
		t.Fatalf("收到 %d 帧推送但 tickAt 为零值——poll 从未成功", updates)
	}
	fmt.Printf("  [probe] OK：state.update ×%d，rev=%.0f，tickAt=%s\n", updates, lastRev, lastTickAt)
}
