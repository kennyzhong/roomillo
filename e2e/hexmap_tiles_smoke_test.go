package e2e

// TestHexMapTilesSmoke：slg_hex_map 瓦片控制端（S3）端到端——
// 登录 → WS join → tiles_stats/tileq_add/tileq_status 全链路（宿主 gate →
// gRPC 子进程流 → 队列 worker 真渲染落盘）→ /legacy-tiles/ 伺服生成产物 →
// API 面 tiles_zip（[type=0][JSON] 请求 → [type=2][zip] 应答）。
// 服务器未启动自动 Skip。跑真实渲染（z=0 整级已存在时为扫描跳过，秒级）。

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func hexmapCall(t *testing.T, ws *websocket.Conn, op string, payload map[string]any) map[string]any {
	t.Helper()
	if err := wsjson.Write(context.Background(), ws, map[string]any{
		"v": 1, "flags": 1, "feature": "slg_hex_map", "op": op, "payload": payload,
	}); err != nil {
		t.Fatalf("%s 写帧失败: %v", op, err)
	}
	var reply map[string]any
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err := wsjson.Read(ctx, ws, &reply)
		cancel()
		if err != nil {
			t.Fatalf("%s 读应答失败: %v", op, err)
		}
		// 跳过推送帧（tileq_update/tile_ready 等，flags=4），只结算应答帧（FlagResponse=2）
		if reply["op"] == op {
			if flags, ok := reply["flags"].(float64); !ok || int(flags)&2 != 0 {
				break
			}
		}
	}
	if code, _ := reply["errCode"].(float64); code != 0 {
		t.Fatalf("%s errCode=%d: %v", op, int(code), reply["payload"])
	}
	payloadMap, _ := reply["payload"].(map[string]any)
	return payloadMap
}

func TestHexMapTilesSmoke(t *testing.T) {
	cookie := loginCookie(t)
	ws := dialWS(t)
	joinRoom(t, ws, "slg-hex-1", "slg_hex_map")

	// 1) tiles_stats：两层 × 6 zoom，字段齐全
	stats := hexmapCall(t, ws, "tiles_stats", map[string]any{})
	layers, _ := stats["layers"].([]any)
	if len(layers) != 2 {
		t.Fatalf("tiles_stats 应 2 层: %v", stats)
	}
	l1, _ := layers[0].(map[string]any)
	if l1["layer"] != "L1" {
		t.Fatalf("第一层应 L1: %v", l1)
	}
	zooms, _ := l1["zooms"].([]any)
	if len(zooms) != 6 {
		t.Fatalf("zoom 数应 6: %v", l1)
	}

	// 2) tileq_add L1 z=0 → 等队列跑完（已有瓦片=扫描跳过秒级；空目录=真渲染 ≤90s）
	added := hexmapCall(t, ws, "tileq_add", map[string]any{"layers": []string{"L1"}, "zooms": []int{0}})
	if n, _ := added["added"].(float64); n != 1 {
		t.Fatalf("tileq_add added 应 1: %v", added)
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		st := hexmapCall(t, ws, "tileq_status", map[string]any{})
		if running, _ := st["running"].(bool); !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("队列 90s 未跑完")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// 3) /legacy-tiles/ 伺服生成产物（z=0 首格必有）
	res, err := http.Get(baseURL + "/legacy-tiles/L1/0/0/0.png")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("生成瓦片应 200, got %d", res.StatusCode)
	}
	ct := res.Header.Get("Content-Type")
	if !strings.Contains(ct, "image/png") {
		t.Fatalf("Content-Type 应 image/png, got %s", ct)
	}

	// 4) API 面 tiles_zip：[type=0][JSON] 请求 → 200 + [type=2][PK…]
	req, _ := http.NewRequest("POST", baseURL+"/api/plugin/slg_hex_map/slg-hex-1", nil)
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	j, _ := json.Marshal(map[string]any{"op": "tiles_zip", "layer": "L1", "zoom": 0})
	body := append([]byte{0, 0}, j...)
	req.Body = io.NopCloser(bytes.NewReader(body))
	res2, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	zipBody, err := io.ReadAll(res2.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res2.StatusCode != 200 {
		t.Fatalf("tiles_zip 应 200, got %d(%s)", res2.StatusCode, zipBody)
	}
	if typ := binary.BigEndian.Uint16(zipBody[:2]); typ != 2 {
		t.Fatalf("zip 应答前缀应 type=2, got %d", typ)
	}
	if !bytes.HasPrefix(zipBody[2:], []byte("PK\x03\x04")) {
		t.Fatal("剥前缀后不是 zip 魔数")
	}
	t.Logf("tiles_zip L1 z=0: %dKB", len(zipBody)>>10)

	// 5) 控制面快路径（空队列 pause/resume 不炸、状态翻转）
	paused := hexmapCall(t, ws, "tileq_control", map[string]any{"action": "pause"})
	if v, _ := paused["paused"].(bool); !v {
		t.Fatalf("pause 后 paused 应 true: %v", paused)
	}
	resumed := hexmapCall(t, ws, "tileq_control", map[string]any{"action": "resume"})
	if v, _ := resumed["paused"].(bool); v {
		t.Fatalf("resume 后 paused 应 false: %v", resumed)
	}
}
