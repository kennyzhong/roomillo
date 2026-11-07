//go:build linux

package goplugin

import (
	"os/exec"
	"syscall"
)

// applySysProcAttr Linux 侧：Pdeathsig（SIGKILL）——宿主进程死亡时内核直接
// 回收子进程，等价 Windows Job Object 的孤儿防护（DEV-PLAN.md:88 的跨平台补齐）。
// 已知语义：Pdeathsig 按"创建子进程的线程"判定父——Go runtime 可能迁移 goroutine，
// 极端情况下宿主仅该线程退出也会触发；对插件宿主可接受（宿主整体存活时线程常驻）。
func applySysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
