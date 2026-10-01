package sheets

// 远程形态包装（Subprocess Provider 用）：把 dispense 得到的 RPC 客户端
// 包成 types.Plugin + Core。崩溃 rebind 后换绑客户端并重试一次；
// Close 终止子进程（Room 关停 → Plugin.Close → ctl.Close）。

import (
	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

type remote struct {
	core *RPCClient
	ctl  spi.RemoteControl
}

// NewRemote 供 Recipe.NewRemote 装配（sheets 远程形态的唯一入口）。
func NewRemote(raw any, ctl spi.RemoteControl) types.Plugin {
	return &remote{core: raw.(*RPCClient), ctl: ctl}
}

func (r *remote) Name() string                   { return "sheets" }
func (r *remote) Init(_ types.RoomContext) error { return nil }
func (r *remote) Close() error                   { return r.ctl.Close() }

// rebind 崩溃重启并换绑客户端；成功返回 true。
func (r *remote) rebind() bool {
	nd, err := r.ctl.Rebind()
	if err != nil {
		return false
	}
	r.core = nd.(*RPCClient)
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
