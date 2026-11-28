// Package files 是文件 Feature——编排 blob 插件：上传（put）返回内容地址，
// 下载（get）按地址取回。JSON 内 base64 传二进制是 PoC 约定，生产换分块二进制帧。
package files

import (
	"encoding/json"
	"errors"
	"fmt"

	"roomillo/examples/files/blob"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "files"

type Feature struct {
	ctx  types.RoomContext
	blob *blob.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"blob"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["blob"].(*blob.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin blob missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.blob = p
	return nil
}

func (f *Feature) Close() error { return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "put":
		var req struct {
			Data []byte `json:"data"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || len(req.Data) == 0 {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "put: need {data}")
		}
		hash, err := f.blob.Put(req.Data)
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string]string{"hash": hash})), nil

	case "get":
		var req struct {
			Hash string `json:"hash"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Hash == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "get: need {hash}")
		}
		data, err := f.blob.Get(req.Hash)
		if errors.Is(err, blob.ErrNotFound) {
			return nil, types.NewStatusError(types.ErrCodeNotFound, "blob not found")
		}
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string][]byte{"data": data})), nil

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
		Type:        "files",
		DisplayName: "文件",
		PluginName:  "blob",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			store, err := blob.NewFSStore("data/blobs")
			if err != nil {
				return nil, err
			}
			return blob.New(store), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
