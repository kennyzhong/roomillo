//go:build !windows

package goplugin

// procMetricsByPid 非 Windows 占位：Unix 接入时走 /proc 采样。
func procMetricsByPid(pid int) (ProcMetrics, error) { return ProcMetrics{}, nil }
