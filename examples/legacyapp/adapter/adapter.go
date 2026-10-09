// Package adapter 是壳的适配层：core（零 sdk 依赖）↔ roomillo 协议（dynamic kit）。
// 全仓只有本包与 cmd/legacyapp-plugin import roomillo——这就是"插件是个壳"的边界。
package adapter

import (
	"fmt"

	"roomillo/examples/legacyapp/internal/core"
	"roomillo/sdk/dynamic"
	"roomillo/sdk/types"
)

// Adapter 实现 dynamic.Handler：Envelope op → core 调用；core 事件 → Push 广播。
type Adapter struct {
	core *core.Counter
	srv  *dynamic.Server // Push 通道（Bind 后可用）
}

func New(c *core.Counter) *Adapter { return &Adapter{core: c} }

// Bind 接通核心事件 → 插件推送（存量事件总线 → BROADCAST 帧）。
func (a *Adapter) Bind(srv *dynamic.Server) {
	a.srv = srv
	a.core.OnEvent(func(e core.Event) {
		srv.Push(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush,
			Feature: "legacyapp", Op: "changed",
			Payload: mustJSON(map[string]any{"kind": e.Kind, "n": e.N}),
		})
	})
}

// HandleRoom op 面（PoC 三条：add / value / ping）。
func (a *Adapter) HandleRoom(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "add":
		var req struct {
			Delta int `json:"delta"`
		}
		if err := jsonUnmarshal(env.Payload, &req); err != nil {
			return nil, fmt.Errorf("add: need {delta}")
		}
		n := a.core.Add(req.Delta)
		return reply(env, mustJSON(map[string]any{"n": n})), nil
	case "value":
		return reply(env, mustJSON(map[string]any{"n": a.core.Value()})), nil
	case "ping":
		return reply(env, mustJSON(map[string]any{"pong": true})), nil
	default:
		return nil, fmt.Errorf("unknown op %q", env.Op)
	}
}

// HandleAPI API 面演示：GET 语义（body 为空）返回当前值。
func (a *Adapter) HandleAPI(id, identity string, body []byte) (int32, []byte) {
	return 200, mustJSON(map[string]any{"id": id, "n": a.core.Value()})
}

func reply(req types.Envelope, payload []byte) *types.Envelope {
	return &types.Envelope{
		Ver: types.Ver1, Flags: types.FlagResponse,
		Feature: req.Feature, Op: req.Op, ReqID: req.ReqID, Payload: payload,
	}
}
