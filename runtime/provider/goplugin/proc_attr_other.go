//go:build !windows && !linux

package goplugin

import "os/exec"

// applySysProcAttr 其他平台（darwin 等）：无孤儿防护（与既有 job_other.go 同位）。
func applySysProcAttr(cmd *exec.Cmd) {}
