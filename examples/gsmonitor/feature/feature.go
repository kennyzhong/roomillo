// Package gsmonitor 是 GS 指标监控 Feature——设计文档 6.3：处理 GS 指标上报、
// 查询、历史。report 会广播给其他监控者（实时曲线），查询类只回给发送者。
package gsmonitor

import (
	"encoding/json"
	"fmt"

	"roomillo/examples/gsmonitor/gsstat"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "stat"

type Feature struct {
	ctx    types.RoomContext
	gsstat *gsstat.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"gsstat"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["gsstat"].(*gsstat.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin gsstat missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.gsstat = p
	return nil
}

func (f *Feature) Close() error { return nil }

type reportReq struct {
	GS     string  `json:"gs"`
	Metric string  `json:"metric"`
	Ts     int64   `json:"ts"`
	Val    float64 `json:"val"`
}

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "report":
		var req reportReq
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.GS == "" || req.Metric == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "report: need {gs,metric,ts,val}")
		}
		if err := f.gsstat.Report(req.GS, req.Metric, gsstat.Point{Ts: req.Ts, Val: req.Val}); err != nil {
			return nil, err
		}
		// 实时曲线：广播给其他监控者
		f.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "sample",
			Payload: env.Payload, // 载荷同构，原样转发
		}, from)
		return f.reply(env, nil), nil

	case "latest":
		var req struct {
			GS     string `json:"gs"`
			Metric string `json:"metric"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.GS == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "latest: need {gs,metric}")
		}
		pt, ok := f.gsstat.Latest(req.GS, req.Metric)
		if !ok {
			return f.reply(env, []byte("null")), nil
		}
		return f.reply(env, mustJSON(pt)), nil

	case "history":
		var req struct {
			GS     string `json:"gs"`
			Metric string `json:"metric"`
			Limit  int    `json:"limit"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.GS == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "history: need {gs,metric,limit}")
		}
		return f.reply(env, mustJSON(f.gsstat.History(req.GS, req.Metric, req.Limit))), nil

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
		Type:        "stat",
		DisplayName: "监控",
		PluginName:  "gsstat",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return gsstat.New(gsstat.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
