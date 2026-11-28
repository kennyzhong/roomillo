// timer 样例——内置组件演示之二：RoomContext.After 定时器 + 周期广播。
//
// 演示两个 Actor 纪律：
//  1. 定时回调经 mailbox 转投回 Actor 循环执行（After 的合法路径），
//     回调里碰 Feature 状态安全——禁止插件自己开 goroutine 直碰状态；
//  2. tick 循环"自续期"：每次回调里再排下一次 After，running=false 自然停止，
//     全程无锁（单 Actor 串行保证互斥）。
//
// op 面：start{intervalMs>=50} 启动周期 tick 广播；stop 停止；status 查询。
package timer

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

const (
	PluginName  = "timer"
	FeatureName = "timer"
	RoomType    = "timer"
	DisplayName = "定时器样例"
)

// Plugin 最小数据插件：无数据规则，只为满足 Recipe 契约
// （gate 按 PluginName 实例化插件——见 runtime/container/manager.go）。
type Plugin struct {
	ctx types.RoomContext
}

func (p *Plugin) Name() string              { return PluginName }
func (p *Plugin) Init(ctx types.RoomContext) error { p.ctx = ctx; return nil }
func (p *Plugin) Close() error              { return nil }

// Feature 维护自续期的 tick 循环；全部状态只在 Actor 循环内触碰。
type Feature struct {
	ctx      types.RoomContext
	running  bool
	seq      int
	interval time.Duration
}

func NewFeature() *Feature { return &Feature{} }

func (f *Feature) Name() string       { return FeatureName }
func (f *Feature) Requires() []string { return []string{PluginName} }

func (f *Feature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
	if _, ok := plugins[PluginName].(*Plugin); !ok {
		return fmt.Errorf("feature %q: plugin missing or wrong type", FeatureName)
	}
	f.ctx = ctx
	return nil
}

func (f *Feature) Close() error { f.running = false; return nil }

func (f *Feature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
	switch env.Op {
	case "start":
		var req struct {
			IntervalMs int `json:"intervalMs"`
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil || req.IntervalMs < 50 {
			return nil, types.NewStatusError(types.ErrCodeBadRequest, "start: need {intervalMs>=50}")
		}
		f.running = true
		f.seq = 0
		f.interval = time.Duration(req.IntervalMs) * time.Millisecond
		f.tick() // 立即排第一次
		return f.reply(env, mustJSON(map[string]any{"started": true, "intervalMs": req.IntervalMs})), nil
	case "stop":
		f.running = false
		return f.reply(env, mustJSON(map[string]any{"stopped": true, "seq": f.seq})), nil
	case "status":
		return f.reply(env, mustJSON(map[string]any{"running": f.running, "seq": f.seq})), nil
	default:
		return nil, types.NewStatusError(types.ErrCodeUnknownOp, fmt.Sprintf("unknown op %q", env.Op))
	}
}

// tick 排下一次回调；回调经 mailbox 回流到 Actor 循环执行（types.RoomContext.After）。
func (f *Feature) tick() {
	f.ctx.After(f.interval, func() {
		if !f.running {
			return
		}
		f.seq++
		f.ctx.Broadcast(types.Envelope{
			Ver: types.Ver1, Flags: types.FlagPush, Feature: FeatureName, Op: "tick",
			Payload: mustJSON(map[string]any{"seq": f.seq}),
		}, "") // exceptID="" = 全员广播（含发送者）
		f.tick() // 自续期
	})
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

// init 自注册：装配（genregistry -plugins）后 import 本包即完成接入。
func init() {
	spi.Register(spi.Recipe{
		Type:        RoomType,
		DisplayName: DisplayName,
		PluginName:  PluginName,
		FeatureName: FeatureName,
		NewPlugin:   func() (types.Plugin, error) { return &Plugin{}, nil },
		NewFeature:  func() types.Feature { return NewFeature() },
	})
}
