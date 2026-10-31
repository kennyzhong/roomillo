package e2e

// TestXlsxApiSmoke：D4 XLSX 两端 I/O——API 面 0x0010 导出 / 0x0011 导入。
// 链路：WS set_cell + ov_set(gauge=非原生图) → POST 0x0010（excelize 导出，真
// chart part + Vulos 隐藏表）→ fidelity=degraded + 告警（proto 字段承载）→
// POST 0x0011 导入回读 → cells 与 charts 经隐藏表回环。服务器未起自动 Skip。

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ---- 最小 protobuf 编解码（与前端 apiProto.ts、Go 侧 google.golang.org/protobuf
// 三角对账；只覆盖本测试用到的字段形状）----

func pbString(fieldNo int, s string) []byte {
	b := []byte(s)
	out := appendUvarint(nil, uint64(fieldNo)<<3|2)
	out = appendUvarint(out, uint64(len(b)))
	return append(out, b...)
}

func pbBytes(fieldNo int, b []byte) []byte {
	out := appendUvarint(nil, uint64(fieldNo)<<3|2)
	out = appendUvarint(out, uint64(len(b)))
	return append(out, b...)
}

func appendUvarint(out []byte, v uint64) []byte {
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

type pbField struct {
	no   int
	data []byte // len-delimited 载荷
	vari uint64 // wire type 0 值（data 为 nil 时）
}

func pbParse(t *testing.T, buf []byte) []pbField {
	t.Helper()
	var out []pbField
	for len(buf) > 0 {
		key, n := binary.Uvarint(buf)
		if n <= 0 {
			t.Fatalf("pbParse: bad key at %d", len(buf))
		}
		buf = buf[n:]
		no := int(key >> 3)
		switch wt := key & 7; wt {
		case 0:
			v, n := binary.Uvarint(buf)
			if n <= 0 {
				t.Fatalf("pbParse: bad varint field %d", no)
			}
			buf = buf[n:]
			out = append(out, pbField{no: no, vari: v})
		case 2:
			l, n := binary.Uvarint(buf)
			if n <= 0 || int(l) > len(buf[n:]) {
				t.Fatalf("pbParse: bad len field %d", no)
			}
			buf = buf[n:]
			out = append(out, pbField{no: no, data: buf[:l]})
			buf = buf[l:]
		default:
			t.Fatalf("pbParse: unsupported wire type %d (field %d)", wt, no)
		}
	}
	return out
}

func pbGetBytes(fs []pbField, no int) []byte {
	for _, f := range fs {
		if f.no == no {
			return f.data
		}
	}
	return nil
}

func pbGetVarint(fs []pbField, no int) uint64 {
	for _, f := range fs {
		if f.no == no {
			return f.vari
		}
	}
	return 0
}

func apiFrame(typ uint16, payload []byte) []byte {
	out := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(out[:2], typ)
	copy(out[2:], payload)
	return out
}

func TestXlsxApiSmoke(t *testing.T) {
	base := "http://127.0.0.1:8090"
	cookie := loginCookie(t)
	client := &http.Client{}
	room := "d4xlsx"

	// 未登录 → 401
	res, err := http.Post(base+"/api/plugin/diwansheets/"+room, "application/octet-stream",
		bytes.NewReader(apiFrame(0x0010, pbString(1, room))))
	if err != nil {
		t.Skipf("服务器未启动（先 bin/roomillo-server.exe）：%v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，got %d", res.StatusCode)
	}

	// 写路径：两个 cell + 一张 gauge 图（无 Excel 等价物 → 导出必 degraded）
	ws := dialWSWithCookie(t, cookie)
	defer ws.Close(websocket.StatusNormalClosure, "")
	joinRoom(t, ws, room, "diwansheets")
	writes := []map[string]any{
		{"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 1,
			"payload": map[string]any{"book": room, "key": "0:0:0", "v": "E2E-A", "ts": 1759100000001, "by": "e2e"}},
		{"v": 1, "flags": 1, "feature": "diwansheets", "op": "set_cell", "reqId": 2,
			"payload": map[string]any{"book": room, "key": "0:1:1", "v": "E2E-B", "ts": 1759100000002, "by": "e2e"}},
		{"v": 1, "flags": 1, "feature": "diwansheets", "op": "ov_set", "reqId": 3,
			"payload": map[string]any{"kind": "chart", "key": "e2egauge",
				"item": map[string]any{"id": "e2egauge", "type": "gauge", "range": "A1:B2", "title": "Gauge",
					"x": 0, "y": 0, "w": 480, "h": 300, "options": map[string]any{"legend": true}}}},
	}
	for _, w := range writes {
		if err := wsjson.Write(context.Background(), ws, w); err != nil {
			t.Fatal(err)
		}
		var reply map[string]any
		if err := wsjson.Read(context.Background(), ws, &reply); err != nil {
			t.Fatal(err)
		}
		if code, _ := reply["errCode"].(float64); code != 0 {
			t.Fatalf("写路径失败: %v", reply)
		}
	}

	// ---- 0x0010 导出 ----
	req, _ := http.NewRequest("POST", base+"/api/plugin/diwansheets/"+room,
		bytes.NewReader(apiFrame(0x0010, pbString(1, room))))
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("导出应 200，got %d: %s", res.StatusCode, body)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if typ := binary.BigEndian.Uint16(body[:2]); typ != 0x0010 {
		t.Fatalf("导出应答类型码应 0x0010，got 0x%04x", typ)
	}
	exp := pbParse(t, body[2:])
	data := pbGetBytes(exp, 1)
	fidelity := string(pbGetBytes(exp, 2))
	warnings := string(pbGetBytes(exp, 3))
	if len(data) < 4 || string(data[:2]) != "PK" {
		t.Fatalf("导出应答非 zip 容器（len=%d head=%q）", len(data), data[:min(4, len(data))])
	}
	if fidelity != "degraded" || warnings == "" || !strings.Contains(warnings, "Gauge") {
		t.Fatalf("gauge 图应 degraded：fidelity=%q warnings=%q", fidelity, warnings)
	}

	// ---- 0x0011 导入回读（不落库；cells + charts 经隐藏表回环）----
	imp := apiFrame(0x0011, pbString(1, room))
	imp = append(imp, pbString(2, "e2e.xlsx")...)
	imp = append(imp, pbBytes(3, data)...)
	req, _ = http.NewRequest("POST", base+"/api/plugin/diwansheets/"+room, bytes.NewReader(imp))
	req.Header.Set("Cookie", "roomillo_session="+cookie)
	res2, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("导入应 200，got %d", res2.StatusCode)
	}
	body2, _ := io.ReadAll(res2.Body)
	if typ := binary.BigEndian.Uint16(body2[:2]); typ != 0x0011 {
		t.Fatalf("导入应答类型码应 0x0011，got 0x%04x", typ)
	}
	impF := pbParse(t, body2[2:])
	workbook := string(pbGetBytes(impF, 1))
	if !strings.Contains(workbook, "E2E-A") || !strings.Contains(workbook, "E2E-B") {
		t.Fatalf("导入回读应含写入值，got %.400s", workbook)
	}
	var wb []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(workbook), &wb); err != nil {
		t.Fatalf("workbook 非 Fortune JSON: %v", err)
	}
	if len(wb) == 0 || !strings.Contains(string(wb[0]["charts"]), "gauge") {
		t.Fatalf("charts 应经 Vulos 隐藏表回环，got %s", wb[0]["charts"])
	}
}
