// innerdb 样例 Feature——编排 innerdb 引擎：set 广播变更、get 单点读、
// sync 前缀初始同步（订阅者的"补齐"入口）。
// 订阅状态（哪个成员关注哪个前缀）是编排层内部状态，只在 Actor 循环内触碰。
//
// 命名空间模型：roomID = 引擎子树根——每个 Room 一棵子树，天然隔离；
// "给应用分配 app 空间" = 应用以自己的 Type 建房，一个文档一个 Room。
package innerdb

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const (
	PluginName  = "innerdb"
	FeatureName = "innerdb"
	RoomType    = "innerdb"
	DisplayName = "内置数据库样例"
)

type Feature struct {
	ctx  types.RoomContext
	db   *Plugin
	subs map[string][]string // memberID → 关注的路径前缀列表
}

func NewFeature() *Feature { return &Feature{subs: map[string][]string{}} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{PluginName} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins[PluginName].(*Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.db = p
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
		if err := f.db.Set(roomID(f.ctx), req.Path, req.Val); err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, err.Error())
		}
		// 变更广播：载荷与请求同构，关心该路径的成员自行过滤（PoC 简化，
		// 订阅前缀过滤在客户端做；服务端过滤是后续优化）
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
		val, ok, err := f.db.Get(roomID(f.ctx), req.Path)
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
		kv, err := f.db.Collect(roomID(f.ctx), req.Prefix)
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

// roomID 取 Room 标识作为引擎的命名空间根——每个 Room 一棵子树，天然隔离。
func roomID(ctx types.RoomContext) string { return ctx.RoomID() }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// init 自注册：装配（genregistry -plugins）后 import 本包即完成接入。
func init() {
	spi.Register(spi.Recipe{
		Type:        RoomType,
		DisplayName: DisplayName,
		PluginName:  PluginName,
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			// 持久化存储（缺省 ./rtdb.db = 服务器工作目录，RTDB_DB 可覆盖）。
			// 测试用 NewMemoryStore()。
			dbPath := os.Getenv("RTDB_DB")
			if dbPath == "" {
				dbPath = "rtdb.db"
			}
			store, err := NewSQLiteStore(dbPath)
			if err != nil {
				return nil, err
			}
			return New(store), nil
		},
		NewFeature: func() types.Feature { return NewFeature() },
	})
}
