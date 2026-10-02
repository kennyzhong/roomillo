package sheets

// 远程形态包装（Subprocess Provider 用）：把 Dispense 得到的泛化通道客户端
// 包成 types.Plugin + Core。流会话与 INIT 握手在 Init 建立；崩溃 rebind 后
// 重开会话并重跑握手；Close 终止子进程（Room 关停 → Plugin.Close → ctl.Close）。

import (
	pluginv1 "roomillo/sdk/proto"

	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

type remote struct {
	raw  pluginv1.PluginChannelClient // Dispense 结果（泛化通道客户端）
	core *StreamClient
	ctl  spi.RemoteControl
}

// NewRemote 供 Recipe.NewRemote 装配（sheets 远程形态的唯一入口）。
func NewRemote(raw any, ctl spi.RemoteControl) types.Plugin {
	return &remote{raw: raw.(pluginv1.PluginChannelClient), ctl: ctl}
}

func (r *remote) Name() string { return "sheets" }

// Init 建立流会话并完成 INIT 握手（容器装配时调用一次）。
func (r *remote) Init(_ types.RoomContext) error {
	c, err := newStreamClient(r.raw)
	if err != nil {
		return err
	}
	if err := c.handshake(); err != nil {
		return err
	}
	r.core = c
	return nil
}

func (r *remote) Close() error {
	if r.core != nil {
		r.core.close()
	}
	return r.ctl.Close()
}

// rebind 崩溃重启并重开会话握手（状态随子进程清空——PoC 语义，见 main.go 注释）。
func (r *remote) rebind() bool {
	nd, err := r.ctl.Rebind()
	if err != nil {
		return false
	}
	r.raw = nd.(pluginv1.PluginChannelClient)
	c, err := newStreamClient(r.raw)
	if err != nil {
		return false
	}
	if err := c.handshake(); err != nil {
		return false
	}
	r.core = c
	return true
}

func (r *remote) SetCell(book, key string, cell Cell) (bool, error) {
	applied, err := r.core.SetCell(book, key, cell)
	if err != nil && r.ctl.Exited() && r.rebind() {
		return r.core.SetCell(book, key, cell)
	}
	return applied, err
}

func (r *remote) GetRegion(book string, sheet, r0, c0, r1, c1 int) (map[string]Cell, error) {
	cells, err := r.core.GetRegion(book, sheet, r0, c0, r1, c1)
	if err != nil && r.ctl.Exited() && r.rebind() {
		return r.core.GetRegion(book, sheet, r0, c0, r1, c1)
	}
	return cells, err
}

var _ Core = (*remote)(nil)
