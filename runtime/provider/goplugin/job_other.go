//go:build !windows

package goplugin

// assignChildToHostJob 非 Windows 占位：Unix 孤儿防护已由 Pdeathsig 承担
//（proc_attr_linux.go，宿主死亡时内核回收子进程）；本钩子保留给未来
// cgroup/subreper 方案。
func assignChildToHostJob(pid int) error { return nil }
