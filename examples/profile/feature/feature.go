// Package profile 是用户资料 Feature——编排 profile 插件：get/set/all。
// user 取自请求载荷（PoC 简化；接入 auth feature 后应从令牌解析，防越权）。
package profile

import (
	"encoding/json"
	"fmt"

	profileplugin "roomillo/examples/profile/profile"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "profile"

type Feature struct {
	ctx     types.RoomContext
	profile *profileplugin.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"profile"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["profile"].(*profileplugin.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin profile missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.profile = p
	return nil
}

func (f *Feature) Close() error { return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "get":
		var req struct {
			User string `json:"user"`
			Key  string `json:"key"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.User == "" || req.Key == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "get: need {user,key}")
		}
		v, ok, err := f.profile.Get(req.User, req.Key)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, types.NewStatusError(types.ErrCodeNotFound, "key not found")
		}
		return f.reply(env, mustJSON(map[string]string{"value": v})), nil

	case "set":
		var req struct {
			User  string `json:"user"`
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.User == "" || req.Key == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "set: need {user,key,value}")
		}
		if err := f.profile.Set(req.User, req.Key, req.Value); err != nil {
			return nil, err
		}
		return f.reply(env, nil), nil

	case "all":
		var req struct {
			User string `json:"user"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.User == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "all: need {user}")
		}
		kv, err := f.profile.All(req.User)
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

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func init() {
	spi.Register(spi.Recipe{
		Type:        "profile",
		DisplayName: "资料",
		PluginName:  "profile",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return profileplugin.New(profileplugin.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
