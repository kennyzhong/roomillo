// Package backend 是 ui-template 插件的 Go 侧——其他团队开发插件的活标本。
// 麻雀虽小五脏俱全：Plugin（数据规则）+ Feature（编排）+ Recipe 自注册，
// 对应 ../frontend/ 里的最小子应用。新团队照本目录的结构复制即可接入。
package backend

import (
	"errors"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// Plugin 是模板数据插件：只懂"回声"这一条数据规则。
type Plugin struct {
	ctx types.RoomContext
}

func NewPlugin() *Plugin { return &Plugin{} }

func (p *Plugin) Name() string { return "uitmpl" }

func (p *Plugin) Init(ctx types.RoomContext) error {
	p.ctx = ctx
	return nil
}

func (p *Plugin) Close() error { return nil }

// Echo 数据操作：把消息加工后返回（真实插件在这里读写自己的适配器）。
func (p *Plugin) Echo(msg string) (string, error) {
	if msg == "" {
		return "", errors.New("uitmpl: empty message")
	}
	return "echo: " + msg, nil
}
