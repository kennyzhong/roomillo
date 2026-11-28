// Package doc 是 doc 协作 Feature：把 doc 类消息编排成对 ydoc 插件的调用。
// Feature 与 Plugin 分包（设计文档第 6 章）：Feature 是编排者，
// 依赖方向 feature → plugin，单向；组装由 container 的注入完成。
package doc

import (
	"encoding/json"
	"fmt"

	"roomillo/examples/doc/ydoc"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

// FeatureName 是客户端信封里的路由地址（Envelope.Feature）。
const FeatureName = "doc"

type Feature struct {
	ctx  types.RoomContext
	ydoc *ydoc.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"ydoc"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["ydoc"].(*ydoc.Plugin) // Requires 已校验存在；断言失败说明装配错误，直接暴露
	if !ok {
		return fmt.Errorf("feature %q: plugin ydoc missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.ydoc = p
	return nil
}

func (f *Feature) Close() error { return nil }

// ---- 载荷结构（JSON，PoC 可读；生产可换二进制帧） ----

type joinReq struct {
	Doc    string `json:"doc"`
	Cursor int    `json:"cursor"` // 客户端已见最大 update 序号，新客户端为 0
}

type joinResp struct {
	Snapshot []byte   `json:"snapshot"` // 可为空
	Updates  [][]byte `json:"updates"`  // cursor 之后的全部 update
	NextSeq  int      `json:"nextSeq"`  // 服务端当前最大序号
}

type dataFrame struct {
	Doc  string `json:"doc"`
	Seq  int    `json:"seq,omitempty"`
	Data []byte `json:"data"` // Yjs update / awareness，原样二进制（JSON 内 base64）
}

type seqResp struct {
	Seq int `json:"seq"`
}

// Handle 在 Actor 循环内执行。
func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "join":
		var req joinReq
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "join: need {doc,cursor}")
		}
		snapshot, updates, nextSeq, err := f.ydoc.State(req.Doc, req.Cursor)
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(joinResp{Snapshot: snapshot, Updates: updates, NextSeq: nextSeq})), nil

	case "apply":
		var fr dataFrame
		if err := json.Unmarshal(env.Payload, &fr); err != nil || fr.Doc == "" || len(fr.Data) == 0 {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "apply: need {doc,data}")
		}
		seq, err := f.ydoc.Append(fr.Doc, fr.Data)
		if err != nil {
			return nil, err
		}
		// 广播给其他协作者。广播顺序 = Append 序号顺序（Actor 串行保证），
		// 兑现"成员应用到的状态与插件内存态不脱节"的不变量。
		f.ctx.Broadcast(types.Envelope{
			Ver:     types.Ver1,
			Flags:   types.FlagPush,
			Feature: FeatureName,
			Op:      "update",
			Payload: mustJSON(dataFrame{Doc: fr.Doc, Seq: seq, Data: fr.Data}),
		}, from)
		return f.reply(env, mustJSON(seqResp{Seq: seq})), nil

	case "awareness":
		// 纯中继：不存储、无回复。丢失无害（下一条 awareness 会覆盖）。
		var fr dataFrame
		if err := json.Unmarshal(env.Payload, &fr); err != nil || fr.Doc == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "awareness: need {doc,data}")
		}
		f.ctx.Broadcast(types.Envelope{
			Ver:     types.Ver1,
			Flags:   types.FlagPush,
			Feature: FeatureName,
			Op:      "awareness",
			Payload: mustJSON(dataFrame{Doc: fr.Doc, Data: fr.Data}),
		}, from)
		return nil, nil

	case "snapshot":
		var fr dataFrame
		if err := json.Unmarshal(env.Payload, &fr); err != nil || fr.Doc == "" || len(fr.Data) == 0 {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "snapshot: need {doc,data}")
		}
		if err := f.ydoc.SetSnapshot(fr.Doc, fr.Data); err != nil {
			return nil, err
		}
		return f.reply(env, nil), nil

	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, fmt.Sprintf("unknown op %q", env.Op))
	}
}

func (f *Feature) reply(req types.Envelope, payload []byte) *types.Envelope {
	return &types.Envelope{
		Ver:     types.Ver1,
		Flags:   types.FlagResponse,
		Feature: FeatureName,
		Op:      req.Op,
		ReqID:   req.ReqID,
		Payload: payload,
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // 纯结构体序列化不会失败
	}
	return b
}

// init 自注册：主干 plugins.go import 本包即完成接入（"import 即注册"）。
func init() {
	spi.Register(spi.Recipe{
		Type:        "doc",
		DisplayName: "文档",
		PluginName:  "ydoc",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return ydoc.New(ydoc.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
