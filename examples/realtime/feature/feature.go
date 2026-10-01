// Package realtime 是实时数据库 Feature——编排 rtdb 插件：set 广播变更、
// get 单点读、sync 前缀初始同步（订阅者的"补齐"入口）。
// 订阅状态（哪个成员关注哪个前缀）是编排层的内部状态，只在 Actor 循环内触碰。
package realtime

import (
	"encoding/json"
	"fmt"

	"roomillo/examples/realtime/rtdb"
	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

const FeatureName = "rt"

type Feature struct {
	ctx   types.RoomContext
	rtdb  *rtdb.Plugin
	subs  map[string][]string // memberID → 关注的路径前缀列表
}

func New() *Feature { return &Feature{subs: map[string][]string{}} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"rtdb"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["rtdb"].(*rtdb.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin rtdb missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.rtdb = p
	return nil
}

// Close 清理订阅状态。
func (f *Feature) Close() error { f.subs = map[string][]string{}; return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "set":
		var req struct {
			Path string          `json:"path"`
			Val  json.RawMessage `json:"val"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Path == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "set: need {path,val}")
		}
		if err := f.rtdb.Set(roomID(f.ctx), req.Path, req.Val); err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, err.Error())
		}
		// 变更广播：载荷与请求同构，关心该路径的成员自行过滤（PoC 简化，
		// 订阅前缀过滤在客户端做；服务端过滤是 Phase C 优化）
		f.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "change",
			Payload: mustJSON(map[string]any{"path": req.Path, "val": req.Val}),
		}, from)
		return f.reply(env, nil), nil

	case "get":
		var req struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Path == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "get: need {path}")
		}
		val, ok, err := f.rtdb.Get(roomID(f.ctx), req.Path)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, types.NewStatusError(types.ErrCodeNotFound, "path not found")
		}
		return f.reply(env, val), nil

	case "sync":
		// 声明关注前缀 + 返回该前缀下全部现有键值（初始补齐）
		var req struct {
			Prefix string `json:"prefix"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "sync: need {prefix}")
		}
		f.subs[from] = append(f.subs[from], req.Prefix)
		kv, err := f.rtdb.Collect(roomID(f.ctx), req.Prefix)
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string]any{"items": kv})), nil

	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, fmt.Sprintf("unknown op %q", env.Op))
	}
}

func (f *Feature) reply(req types.Envelope, payload []byte) *types.Envelope {
	return &types.Envelope{
		Ver: types.Ver1, Flags: types.FlagResponse,
		Feature: FeatureName, Op: req.Op, ReqID: req.ReqID, Payload: payload,
	}
}

// roomID 取 Room 标识作为 rtdb 的命名空间根——每个 Room 一棵子树，天然隔离。
func roomID(ctx types.RoomContext) string { return ctx.RoomID() }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func init() {
	spi.Register(spi.Recipe{
		Type:        "rt",
		DisplayName: "实时数据",
		PluginName:  "rtdb",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return rtdb.New(rtdb.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
