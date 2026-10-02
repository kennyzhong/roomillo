// Package sheets 的 Feature：把 set_cell/get_region 消息编排成插件调用。
// set_cell 生效后广播（其他表格实时更新）；get_region 只回发送者（初始加载）。
package sheets

import (
	"encoding/json"
	"fmt"

	sheetsplugin "roomillo/examples/sheets/sheets"
	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

const (
	PluginName  = "sheets"
	FeatureName = "sheets"
	RoomType    = "sheets"
	DisplayName = "表格"
)

type Feature struct {
	ctx types.RoomContext
	p   sheetsplugin.Core // 依赖接口：进程内实现与 go-plugin 子进程代理可互换
}

func NewFeature() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{PluginName} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins[PluginName].(sheetsplugin.Core)
	if !ok {
		return fmt.Errorf("feature %q: plugin missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.p = p
	return nil
}

func (f *Feature) Close() error { return nil }

type cellMsg struct {
	Book string `json:"book"`
	Key  string `json:"key"` // "sheet:row:col"
	Val  string `json:"v"`
	Ts   int64  `json:"ts"`
	By   string `json:"by"`
}

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "set_cell":
		var m cellMsg
		if err := json.Unmarshal(env.Payload, &m); err != nil || m.Book == "" || m.Key == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "set_cell: need {book,key,v,ts,by}")
		}
		applied, err := f.p.SetCell(m.Book, m.Key, sheetsplugin.Cell{Val: m.Val, Ts: m.Ts, By: m.By})
		if err != nil {
			return nil, err
		}
		if applied {
			f.ctx.Broadcast(types.Envelope{
				Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "cell",
				Payload: mustJSON(m),
			}, from)
		}
		return f.reply(env, mustJSON(map[string]bool{"applied": applied})), nil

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
		cells, err := f.p.GetRegion(req.Book, req.Sheet, req.R0, req.C0, req.R1, req.C1)
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string]any{"cells": cells})), nil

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

// init 自注册：主干 plugins.go import 即接入。
func init() {
	spi.Register(spi.Recipe{
		Type:        RoomType,
		DisplayName: DisplayName,
		PluginName:  PluginName,
		FeatureName: FeatureName,
		NewPlugin:   func() (types.Plugin, error) { return sheetsplugin.New(sheetsplugin.NewMemoryStore()), nil },
		NewFeature:  func() types.Feature { return NewFeature() },
		Subprocess:  true,
		Handshake:   sheetsplugin.Handshake,
		NewRPCStub:  func() any { return sheetsplugin.NewChannelPlugin(sheetsplugin.NewCoreDefault()) },
		NewRemote:   sheetsplugin.NewRemote,
	})
}
