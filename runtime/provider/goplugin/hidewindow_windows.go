//go:build windows

package goplugin

import (
	"os/exec"
	"syscall"
)

// hideWindow 阻止插件子进程在 Windows 上弹出控制台窗口。
// CREATE_NO_WINDOW (0x08000000)：子进程继承宿主的隐藏上下文，
// go-plugin 的 stdout/stderr 管道握手不受影响（管道照常工作）。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
