package gate_test

// T3（FILE-TOKEN-DESIGN §3）：scoped room token 数据面 e2e——
// token 只开它被铸造的那扇门：对房 ack、错房拒绝、非 room 族 scope 拒升级、
// 成员真实身份（token sub）进入房间摘要（管理页 Names）。

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"roomillo/runtime/auth"
	"roomillo/runtime/container"
	"roomillo/runtime/gate"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestGateScopedRoomToken(t *testing.T) {
	cs := container.NewContainerRoom(spi.NewProvider(), nil)
	am := auth.New(auth.NewMemoryStore())
	if _, err := am.Login("bob"); err != nil {
		t.Fatal(err)
	}
	tokA, err := am.MintToken("bob", "room:room-a:id", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gate.New(cs, nil, am).Handler())
	t.Cleanup(srv.Close)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	ctx := context.Background()

	join := func(c *websocket.Conn, room string) types.Envelope {
		t.Helper()
		joinEnv := types.Envelope{
			Ver: types.Ver1, Flags: types.FlagRequest,
			Feature: "container", Op: "join",
			Payload: []byte(`{"room":"` + room + `"}`),
		}
		if err := wsjson.Write(ctx, c, joinEnv); err != nil {
			t.Fatal(err)
		}
		var ack types.Envelope
		if err := wsjson.Read(ctx, c, &ack); err != nil {
			t.Fatal(err)
		}
		return ack
	}

	// 1) 对房：token 铸的是 room-a → join room-a 应 ack
	c1 := dial(t, wsURL+"?token="+tokA)
	defer c1.Close(websocket.StatusNormalClosure, "")
	if ack := join(c1, "room-a"); ack.ErrCode != 0 {
		t.Fatalf("对房 join 被拒: %+v", ack)
	}

	// 2) 错房：同一 token join room-b → error frame（不覆盖这扇门）
	c2 := dial(t, wsURL+"?token="+tokA)
	defer c2.Close(websocket.StatusNormalClosure, "")
	if ack := join(c2, "room-b"); ack.ErrCode == 0 {
		t.Fatal("错房 join 竟然成功")
	}

	// 3) 非 room 族 scope（host:console）进数据面 → 升级直接 401
	tokBad, _ := am.MintToken("bob", "host:console", time.Hour)
	if _, _, err := websocket.Dial(ctx, wsURL+"?token="+tokBad, nil); err == nil {
		t.Fatal("host:console scope 竟然进了数据面")
	}

	// 4) 成员身份进房间摘要（Names，排序快照）
	sums := cs.Rooms.RoomSummaries("doc")
	found := false
	for _, s := range sums {
		if s.ID == "room-a" {
			found = true
			if s.Members != 1 {
				t.Fatalf("room-a 成员数 = %d，期望 1", s.Members)
			}
			if len(s.Names) != 1 || s.Names[0] != "bob" {
				t.Fatalf("room-a 身份 = %v，期望 [bob]", s.Names)
			}
		}
	}
	if !found {
		t.Fatal("room-a 不在摘要中")
	}
	_ = json.Marshal // 保持 json 引用（ack 结构直接用 Envelope）
}
