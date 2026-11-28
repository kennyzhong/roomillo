// Package auth 是认证 Feature——编排 auth 插件。PoC：login 换令牌、whoami 校验。
// passkeys/WebAuthn 仪式是 Phase C 的活（见 auth 插件包注释）。
package auth

import (
	"encoding/json"
	"errors"
	"fmt"

	authplugin "roomillo/examples/auth/auth"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const FeatureName = "auth"

type Feature struct {
	ctx  types.RoomContext
	auth *authplugin.Plugin
}

func New() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{"auth"} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	p, ok := plugins["auth"].(*authplugin.Plugin)
	if !ok {
		return fmt.Errorf("feature %q: plugin auth missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	f.auth = p
	return nil
}

func (f *Feature) Close() error { return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "login":
		var req struct {
			Identity string `json:"identity"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Identity == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "login: need {identity}")
		}
		token, err := f.auth.Login(req.Identity)
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string]string{"token": token})), nil

	case "whoami":
		var req struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.Token == "" {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "whoami: need {token}")
		}
		identity, err := f.auth.Identity(req.Token)
		if errors.Is(err, authplugin.ErrUnknownToken) {
			return nil, types.NewStatusError(types.ErrCodeNotFound, "unknown token")
		}
		if err != nil {
			return nil, err
		}
		return f.reply(env, mustJSON(map[string]string{"identity": identity})), nil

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
		Type:        "auth",
		DisplayName: "认证",
		PluginName:  "auth",
		FeatureName: FeatureName,
		NewPlugin: func() (types.Plugin, error) {
			return authplugin.New(authplugin.NewMemoryStore()), nil
		},
		NewFeature: func() types.Feature { return New() },
	})
}
