//go:build windows

package goplugin

// 进程指标采样（管理页/插件视角观测）：CPU 时间（kernel+user）——psapi 手写调用。
// ⚠ 已知限制（2026-10-10）：GetProcessMemoryInfo 在本环境报 ERROR_INSUFFICIENT_BUFFER
// （cb=64 结构正确仍拒绝）——WorkingSet 采样归 V3（gopsutil 或 K32 变体深查）；
// 当前 ProcStatus.WorkingSetBytes 恒为 0（前端显示 "—"）。

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	psapi              = windows.NewLazySystemDLL("psapi.dll")
	procGetMemInfoProc = psapi.NewProc("GetProcessMemoryInfo")
)

// winProcessMemoryCounters 对齐 Win32 PROCESS_MEMORY_COUNTERS（x64）。
type winProcessMemoryCounters struct {
	cb                      uint32
	PageFaultCount          uint32
	PeakWorkingSetSize      uintptr
	WorkingSetSize          uintptr
	QuotaPeakPagedPoolUsage uintptr
	QuotaPagedPoolUsage     uintptr
	QuotaNonPagedPoolUsage  uintptr
	PagefileUsage           uintptr
	PeakPagefileUsage       uintptr
}

// procMetricsByPid 采样一个进程的内存与 CPU 时间。
// 需要 PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_VM_READ 权限。
func procMetricsByPid(pid int) (ProcMetrics, error) {
	var m ProcMetrics
	h, err := windows.OpenProcess(
		windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ,
		false, uint32(pid))
	if err != nil {
		return m, fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)

	var mc winProcessMemoryCounters
	mc.cb = uint32(unsafe.Sizeof(mc))
	ret, _, callErr := procGetMemInfoProc.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(unsafe.Sizeof(mc)))
	if ret == 0 {
		return m, fmt.Errorf("GetProcessMemoryInfo: ret=0 %v", callErr)
	}
	m.WorkingSetBytes = uint64(mc.WorkingSetSize)

	var kt, ut, ct, et windows.Filetime
	if err := windows.GetProcessTimes(h, &ct, &et, &kt, &ut); err == nil {
		m.CpuSec = (time.Duration(kt.Nanoseconds()) + time.Duration(ut.Nanoseconds())).Seconds()
	}
	return m, nil
}
