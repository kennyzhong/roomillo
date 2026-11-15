package e2e

// TestBigPerfProbe：slg_big_perf 推送链路探针（2026-11-06 排障用，perfcatch 同型）。
// join bigperf-1 → state.get → 收 15s 帧；判定 state.get 回执 + state.update 推送都到。

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
)

func TestBigPerfProbe(t *testing.T) {
	ws := dialWS(t)
	ws.SetReadLimit(8 << 20) // 全量快照 ≈700KB，远超 coder/websocket 默认 32KB 读限
	joinReply := joinRoom(t, ws, "bigperf-1", "slg_big_perf")
	if code, _ := joinReply["errCode"].(float64); code != 0 {
		t.Skipf("slg_big_perf 未装配（errCode=%v）：%v", code, joinReply)
	}
	fmt.Printf("  [bigperf] join 应答: %v\n", joinReply)

	ctx := context.Background()
	if err := wsjson.Write(ctx, ws, map[string]any{
		"v": 1, "flags": 1, "feature": "slg_big_perf", "op": "state.get",
		"payload": map[string]any{},
	}); err != nil {
		t.Fatalf("state.get 写失败: %v", err)
	}

	deadline := time.Now().Add(15 * time.Second)
	gotStateGet, updates := 0, 0
	var lastRev float64
	var lastSizes string
	for time.Now().Before(deadline) {
		rctx, cancel := context.WithDeadline(context.Background(), deadline)
		_, raw, err := ws.Read(rctx)
		cancel()
		if err != nil {
			fmt.Printf("  [bigperf] Read 退出: %v\n", err)
			break
		}
		var env struct {
			Feature string          `json:"feature"`
			Op      string          `json:"op"`
			Flags   int             `json:"flags"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(raw, &env) != nil {
			fmt.Printf("  [bigperf] 非 Envelope 帧: %.80s\n", string(raw))
			continue
		}
		if env.Feature != "slg_big_perf" {
			continue
		}
		var snap struct {
			Rev     int64  `json:"rev"`
			TickAt  string `json:"tickAt"`
			Servers []struct {
				ServerId   int    `json:"serverId"`
				Registered int    `json:"registered"`
				Status     string `json:"status"`
				Clients    int    `json:"clients"`
				History    []int  `json:"history"`
			} `json:"servers"`
			States     []struct {
				Name string `json:"name"`
			} `json:"states"`
			Players    []json.RawMessage `json:"players"`
			RegBuckets []int             `json:"regBuckets"`
			TpsBuckets []int             `json:"tpsBuckets"`
		}
		if json.Unmarshal(env.Payload, &snap) == nil {
			firstClients, firstHistory := -1, -1
			if len(snap.Servers) > 0 {
				firstClients = snap.Servers[0].Clients
				firstHistory = len(snap.Servers[0].History)
			}
			fmt.Printf("  [bigperf] op=%s flags=%d rev=%d tickAt=%s servers=%d(states0.clients=%d,history=%d) states=%d players=%d regBuckets=%d tpsBuckets=%d bytes=%d\n",
				env.Op, env.Flags, snap.Rev, snap.TickAt, len(snap.Servers), firstClients, firstHistory,
				len(snap.States), len(snap.Players), len(snap.RegBuckets), len(snap.TpsBuckets), len(raw))
			lastRev = float64(snap.Rev)
			lastSizes = fmt.Sprintf("servers=%d players=%d", len(snap.Servers), len(snap.Players))
		} else {
			fmt.Printf("  [bigperf] op=%s payload≈%.80s\n", env.Op, string(env.Payload))
		}
		if env.Op == "state.get" {
			gotStateGet++
		}
		if env.Op == "state.update" {
			updates++
		}
	}

	if gotStateGet == 0 {
		t.Fatalf("state.get 零回执（join 应答=%v）——Room 面请求没到插件或回执被吞", joinReply)
	}
	if updates == 0 {
		t.Fatalf("15s 内零 state.update 推送（state.get 回执 %d，最后 %s rev=%.0f）——tick 推送链路断", gotStateGet, lastSizes, lastRev)
	}
	fmt.Printf("  [bigperf] OK：state.get 回执 ×%d，state.update ×%d，rev=%.0f\n", gotStateGet, updates, lastRev)
}
