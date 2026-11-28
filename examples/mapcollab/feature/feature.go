// Package mapcollab 是地图协作 Feature——设计文档 6.3：处理地图图块更新、区域查询。
// 编排 gsmap 插件；广播顺序 = 插件应用顺序（Actor 串行保证）。
package mapcollab

import (
	"encoding/json"
	"fmt"

	"roomillo/examples/mapcollab/gsmap"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "map"

type Feature struct {
	ctx   types.RoomContext
	gsmap *gsmap.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"gsmap"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["gsmap"].(*gsmap.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin gsmap missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.gsmap = p
	return nil
}

func (f *Feature) Close() error { return nil }

type tileReq struct {
	Map  string `json:"map"`
	Z    int    `json:"z"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Data []byte `json:"data"`
}

type tilePush struct {
	Map  string `json:"map"`
	Z    int    `json:"z"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Data []byte `json:"data"`
}

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "set_tile":
		var req tileReq
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Map == "" || len(req.Data) == 0 {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "set_tile: need {map,z,x,y,data}")
		}
		if _, err := f.gsmap.SetTile(req.Map, req.Z, req.X, req.Y, req.Data); err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, err.Error())
		}
		f.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "tile",
			Payload: mustJSON(tilePush{Map: req.Map, Z: req.Z, X: req.X, Y: req.Y, Data: req.Data}),
		}, from)
		return f.reply(env, nil), nil

	case "region":
		var req struct {
			Map string `json:"map"`
			Z   int    `json:"z"`
			X0  int    `json:"x0"`
			Y0  int    `json:"y0"`
			X1  int    `json:"x1"`
			Y1  int    `json:"y1"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Map == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "region: need {map,z,x0,y0,x1,y1}")
		}
		coords, datas, err := f.gsmap.Region(req.Map, req.Z, req.X0, req.Y0, req.X1, req.Y1)
		if err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, err.Error())
		}
		return f.reply(env, mustJSON(map[string]any{"coords": coords, "data": datas})), nil

	case "snapshot":
		var req struct {
			Map string `json:"map"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Map == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "snapshot: need {map}")
		}
		b, err := f.gsmap.Serialize(req.Map)
		if err != nil {
			return nil, err
		}
		return f.reply(env, b), nil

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
		Type:        "map",
		DisplayName: "地图",
		PluginName:  "gsmap",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return gsmap.New(gsmap.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
