package backend

// Feature 是模板编排：把 echo 消息编排成对插件的调用。
// 与内部插件不同，模板插件把 Recipe 自注册放在同一个包里——
// 外部团队的插件作为独立模块时也是同样的 init 写法（import 即注册）。

import (
	"encoding/json"
	"fmt"

	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const (
	PluginName  = "uitmpl"
	FeatureName = "uitmpl"
	RoomType    = "template"
	DisplayName = "模板应用"
)

type Feature struct {
	ctx types.RoomContext
	p   *Plugin
}

func NewFeature() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{PluginName} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins[PluginName].(*Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.p = p
	return nil
}

func (f *Feature) Close() error { return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "echo":
		var req struct {
			Msg string `json:"msg"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "echo: need {msg}")
		}
		out, err := f.p.Echo(req.Msg)
		if err != nil {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, err.Error())
		}
		return &types.Envelope{
			Ver: types.Ver1, Flags: types.FlagResponse,
			Feature: FeatureName, Op: env.Op, ReqID: env.ReqID,
			Payload: []byte(fmt.Sprintf(`{"msg":%q}`, out)),
		}, nil
	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, fmt.Sprintf("unknown op %q", env.Op))
	}
}

// init 自注册：主干 plugins.go import 本包即完成接入。
func init() {
	spi.Register(spi.Recipe{
		Type:        RoomType,
		DisplayName: DisplayName,
		PluginName:  PluginName,
		FeatureName: FeatureName,
		NewPlugin:   func() (types.Plugin, error) { return NewPlugin(), nil },
		NewFeature:  func() types.Feature { return NewFeature() },
	})
}
