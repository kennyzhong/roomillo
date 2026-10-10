//go:build windows

package goplugin

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows 孤儿子进程根治（2026-10-10）：把全部插件子进程加入一个绑宿主生命
// 周期的 Job Object（KILL_ON_JOB_CLOSE）——宿主进程以任何方式退出（强杀/崩溃/
// 体面关闭），内核自动回收作业内全部子进程。
//
// 背景：go-plugin 未实现作业对象，Windows 也没有 Unix 的 Pdeathsig；
// taskkill //F 强杀宿主曾导致插件子进程大量孤儿（make kill 一次清了 14 个）。

var (
	jobMu   sync.Mutex
	jobObj  windows.Handle
	jobOnce bool
)

// ensureHostJob 创建（整个宿主进程一次）Job Object 并设 KILL_ON_JOB_CLOSE。
func ensureHostJob() (windows.Handle, error) {
	jobMu.Lock()
	defer jobMu.Unlock()
	if jobOnce {
		return jobObj, nil
	}
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("CreateJobObject: %w", err)
	}
	// 注意：用 EXTENDED 变体（x/sys 的 Basic 结构布局实测被 API 拒绝：
	// "The parameter is incorrect"，Extended 实测通过——2026-10-10）
	ext := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&ext)),
		uint32(unsafe.Sizeof(ext))); err != nil {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	jobObj = h
	jobOnce = true
	return h, nil
}

// assignChildToHostJob 把子进程（按 pid）加入宿主 Job Object。
// 失败仅返回错误（调用方告警后继续——子进程照常工作，只是失去孤儿防护）。
func assignChildToHostJob(pid int) error {
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false, uint32(pid))
	if err != nil {
		return fmt.Errorf("OpenProcess(%d): %w", pid, err)
	}
	defer windows.CloseHandle(h)
	job, err := ensureHostJob()
	if err != nil {
		return err
	}
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}
