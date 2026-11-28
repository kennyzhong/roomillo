package sheets

// Handler 是 sheets 子进程形态的房间处理面（dynamic 通用件，2026-11-23 迁移自
// 自研 rpc 通道 v2）：每房一个实例，持有 LWW core。Envelope JSON 原样透传，
// 这里只做 op 编排（set_cell/get_region）→ core 调用 → push 广播/定向应答。
// 并发契约：HandleRoom 在 recv loop 内联执行（唯一状态访问者），core 无需 mutex。

import (
	"encoding/json"
	"fmt"

	"github.com/kennyzhong/roomillo-sdk/dynamic"
	"github.com/kennyzhong/roomillo-sdk/types"
)

// 注册契约常量（feature 包 init 注册时引用）。
const (
	PluginName  = "sheets"
	FeatureName = "sheets"
	RoomType    = "sheets"
	DisplayName = "表格"
)

type Handler struct {
	push dynamic.RoomPusher
	core *core
}

type cellMsg struct {
	Book string `json:"book"`
	Key  string `json:"key"` // "sheet:row:col"
	Val  string `json:"v"`
	Ts   int64  `json:"ts"`
	By   string `json:"by"`
}

func (h *Handler) HandleRoom(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "set_cell":
		var m cellMsg
		if err := json.Unmarshal(env.Payload, &m); err != nil || m.Book == "" || m.Key == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "set_cell: need {book,key,v,ts,by}")
		}
		applied, err := h.core.SetCell(m.Book, m.Key, Cell{Val: m.Val, Ts: m.Ts, By: m.By})
		if err != nil {
			return nil, err
		}
		if applied {
			// 广播含发起者（dynamic RoomPusher 全员扇出）；core 的 LWW 幂等
			// （同 ts/by 判旧丢弃）使回声安全——发起者重放自己的写返回 applied=false。
			h.push.Push(types.Envelope{
				Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "cell",
				Payload: mustJSON(m),
			})
		}
		return reply(env, mustJSON(map[string]bool{"applied": applied})), nil

	case "get_region":
		var req struct {
			Book  string `json:"book"`
			Sheet int    `json:"sheet"`
			R0    int    `json:"r0"`
			C0    int    `json:"c0"`
			R1    int    `json:"r1"`
			C1    int    `json:"c1"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Book == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "get_region: need {book,sheet,r0,c0,r1,c1}")
		}
		cells, err := h.core.GetRegion(req.Book, req.Sheet, req.R0, req.C0, req.R1, req.C1)
		if err != nil {
			return nil, err
		}
		return reply(env, mustJSON(map[string]any{"cells": cells})), nil

	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, fmt.Sprintf("unknown op %q", env.Op))
	}
}

// HandleAPI 无 API 面（数据面全走 Room 面 WS）。
func (h *Handler) HandleAPI(id, identity string, body []byte) (int32, []byte) {
	return 404, nil
}

// Factory 每房建一个 Handler（内存 core 随流生灭——PoC 语义，持久化版换
// SQLite SheetStore 即可，接口已就位）。
type Factory struct{}

func (Factory) NewRoom(roomID string, push dynamic.RoomPusher) dynamic.Handler {
	return &Handler{push: push, core: newCore(NewMemoryStore())}
}

func reply(req types.Envelope, payload []byte) *types.Envelope {
	return &types.Envelope{
		Ver: types.Ver1, Flags: types.FlagResponse,
		Feature: FeatureName, Op: req.Op, ReqID: req.ReqID, Payload: payload,
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}