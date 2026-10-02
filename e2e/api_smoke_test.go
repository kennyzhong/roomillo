package e2e

// TestPluginApiSmoke：插件 API 面（D1b）——POST /api/plugin/{type}/{id}。
// 断言：未登录 401、未知 type 404、登录后 snapshot 往返（[2字节 type][protobuf]
// 透明二进制，宿主不解码）。服务器未起自动 Skip。

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// dialWSWithCookie 用既有会话 cookie 拨 WS（写路径测试与 API 读共用同一身份）。
func dialWSWithCookie(t *testing.T, cookie string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, baseURL+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": []string{"roomillo_session=" + cookie}},
	})
	if err != nil {
		t.Skipf("服务器未启动（先 bin/roomillo-server.exe）：%v", err)
	}
	return ws
}

// 手写 protobuf 编码 GetSnapshotReq{book=1}——e2e 对账用最小实现，
// 与前端 src/room/apiProto.ts、Go 侧 google.golang.org/protobuf 互为三角验证。
func getSnapshotReqBody(book string) []byte {
	var payload []byte
	payload = append(payload, 0x0a) // field 1, wire type 2
	payload = append(payload, byte(len(book)))
	payload = append(payload, book...)
	out := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(out[:2], 0x0001)
	copy(out[2:], payload)
	return out
}

func TestPluginApiSmoke(t *testing.T) {
	base := "http://127.0.0.1:8090"

	// 未登录 → 401
	res, err := http.Post(base+"/api/plugin/diwansheets/d1", "application/octet-stream",
		bytes.NewReader(getSnapshotReqBody("d1")))
	if err != nil {
		t.Skipf("服务器未起：%v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，got %d", res.StatusCode)
	}

	// 登录拿 cookie
	cookie := loginCookie(t)
	client := &http.Client{}
	req, _ := http.NewRequest("POST", base+"/api/plugin/diwansheets/d1",
		bytes.NewReader(getSnapshotReqBody("d1")))
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	req.Header.Set("Content-Type", "application/octet-stream")

	// 未知 type → 404
	req404, _ := http.NewRequest("POST", base+"/api/plugin/nosuchtype/d1",
		bytes.NewReader(getSnapshotReqBody("d1")))
	req404.Header.Set("Cookie", "roomillo_session="+cookie)
	res, err = client.Do(req404)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("未知 type 应 404，got %d", res.StatusCode)
	}

	// snapshot 往返：登录 → POST → 200 + [0x0001][GetSnapshotResp]
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("snapshot 应 200，got %d", res.StatusCode)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("读应答体: %v", err)
	}
	if len(body) < 2 {
		t.Fatalf("应答体过短: %d 字节", len(body))
	}
	if typ := binary.BigEndian.Uint16(body[:2]); typ != 0x0001 {
		t.Fatalf("应答类型码应 0x0001，got 0x%04x", typ)
	}
}

// TestDiwanSheetsWriteSmoke：Room 面写路径（D2）——set_cell 经 WS → mailbox →
// gRPC 子进程流 → 服务端 (ts,by) LWW；再经 API 面 snapshot 读回，读到的值
// 必须等于写入值（跨两层数据面的一致性）。
func TestDiwanSheetsWriteSmoke(t *testing.T) {
	base := "http://127.0.0.1:8090"
	cookie := loginCookie(t)

	ws := dialWSWithCookie(t, cookie)
	defer ws.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, ws, "d1", "diwansheets")

	// 写 B3 = "D2写入"
	if err := wsjson.Write(context.Background(), ws, map[string]any{
		"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 1,
		"payload": map[string]any{"book": "d1", "key": "0:2:1", "v": "D2写入", "ts": 1759000000000, "by": "e2e"},
	}); err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := wsjson.Read(context.Background(), ws, &reply); err != nil {
		t.Fatal(err)
	}
	if code, _ := reply["errCode"].(float64); code != 0 {
		t.Fatalf("set_cell 失败: %v", reply)
	}

	// API 面读回：snapshot 必含 "0:2:1" = "D2写入"
	req, _ := http.NewRequest("POST", base+"/api/plugin/diwansheets/d1",
		bytes.NewReader(getSnapshotReqBody("d1")))
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte("D2写入")) {
		t.Fatalf("snapshot 应含写入值，got %q", body)
	}
}
