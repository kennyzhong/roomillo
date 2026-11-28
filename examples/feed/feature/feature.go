// Package feed 是动态 Feature——编排 feed 插件：post 广播给房间内所有人
// （时间线是共享的），list 只回给发送者。author 用连接 ID 占位，
// 接入 auth feature 后应替换为真实身份。
package feed

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	feedplugin "roomillo/examples/feed/feed"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "feed"

type Feature struct {
	ctx  types.RoomContext
	feed *feedplugin.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"feed"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["feed"].(*feedplugin.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin feed missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.feed = p
	return nil
}

func (f *Feature) Close() error { return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "post":
		var req struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Text == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "post: need {text}")
		}
		post, err := f.feed.Post(from, req.Text, time.Now().UnixMilli())
		if errors.Is(err, feedplugin.ErrEmptyText) {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "empty text")
		}
		if err != nil {
			return nil, err
		}
		// 时间线广播：所有人（含发送者）都收到新帖 push
		f.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "new",
			Payload: mustJSON(post),
		}, "")
		return f.reply(env, mustJSON(post)), nil

	case "list":
		var req struct {
			Limit int `json:"limit"`
		}
		_ = json.Unmarshal(env.Payload, &req)
		return f.reply(env, mustJSON(map[string]any{"posts": f.feed.List(req.Limit)})), nil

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
		Type:        "feed",
		DisplayName: "动态",
		PluginName:  "feed",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return feedplugin.New(feedplugin.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
