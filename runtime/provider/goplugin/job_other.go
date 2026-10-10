//go:build !windows

package goplugin

import "os/exec"

// assignChildToHostJob 非 Windows 占位：Unix 上 go-plugin/内核通常有
// 父死亡绑定（Pdeathsig）可用，接入时设 cmd.SysProcAttr{Pdeathsig: SIGKILL}。
func assignChildToHostJob(pid int) error { return nil }
