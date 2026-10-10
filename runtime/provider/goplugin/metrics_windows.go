//go:build windows

package goplugin

// 进程指标采样（管理页/插件视角观测）：内存 + CPU 时间（kernel+user）。
// ⚠ 实测怪癖（2026-10-10）：GetProcessMemoryInfo 在 Win10 19045 上要求 cb ≥
// sizeof(PROCESS_MEMORY_COUNTERS_EX)=72（文档称 base 64 即可，实测 64 报
// ERROR_INSUFFICIENT_BUFFER；EX 结构顺带拿到 PRIVATE_USAGE）。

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

// winProcessMemoryCountersEx 对齐 Win32 PROCESS_MEMORY_COUNTERS_EX（x64，72 字节）。
type winProcessMemoryCountersEx struct {
	cb                      uint32
	PageFaultCount          uint32
	PeakWorkingSetSize      uintptr
	WorkingSetSize          uintptr
	QuotaPeakPagedPoolUsage uintptr
	QuotaPagedPoolUsage     uintptr
	QuotaNonPagedPoolUsage  uintptr
	PagefileUsage           uintptr
	PeakPagefileUsage       uintptr
	PrivateUsage            uintptr // EX 专属：进程私有提交字节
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

	var mc winProcessMemoryCountersEx
	mc.cb = uint32(unsafe.Sizeof(mc))
	ret, _, callErr := procGetMemInfoProc.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(unsafe.Sizeof(mc)))
	if ret == 0 {
		return m, fmt.Errorf("GetProcessMemoryInfo: ret=0 %v", callErr)
	}
	m.WorkingSetBytes = uint64(mc.WorkingSetSize)
	m.PrivateBytes = uint64(mc.PrivateUsage)

	// ⚠ Filetime.Nanoseconds() 会减 Unix epoch 偏移（1601→1970），只适用于绝对时间；
	// 进程 kernel/user 时间是从进程起点计的 100ns 时长——必须按裸值换算。
	ftToDur := func(ft windows.Filetime) time.Duration {
		return time.Duration(int64(ft.HighDateTime)<<32+int64(ft.LowDateTime)) * 100
	}
	var kt, ut, ct, et windows.Filetime
	if err := windows.GetProcessTimes(h, &ct, &et, &kt, &ut); err == nil {
		m.CpuSec = (ftToDur(kt) + ftToDur(ut)).Seconds()
	}
	return m, nil
}
