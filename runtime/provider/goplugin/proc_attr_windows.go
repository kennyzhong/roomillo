//go:build windows

package goplugin

import "os/exec"

// applySysProcAttr Windows 侧：孤儿防护走 Job Object（job_windows.go），
// 无需 SysProcAttr（hideWindow 另行处理控制台窗口）。
func applySysProcAttr(cmd *exec.Cmd) {}
