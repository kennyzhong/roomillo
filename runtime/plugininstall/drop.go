package plugininstall

// DropWatcher（D23，2026-10-10 用户定调"拷包即装"）：普通用户把压缩包
//（zip/tar/tar.gz/tgz/rar）拷进 origin/（exe 同级固定目录）或 exe 同级，
// 轮询发现后走 InstallArchive 管线装进 installed/。处置：
//   成功   → 归档 origin/installed/；
//   已存在 → 同样归档（不可重复安装——type 唯一，重复拷包原样保留并 INFO）；
//   失败   → 归档 origin/failed/（原因进 Console，ERROR）。
// 更新不走 drop 目录（仍走管理页"更新"——有活跃 Room 409 保护）。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// NotifyFunc drop 事件的观测出口（bootstrap 接 Console 总线）。
type NotifyFunc func(level, source, msg string)

// archiveSuffixes 识别为安装包的扩展名（小写后缀匹配，长后缀在前）。
var archiveSuffixes = []string{".tar.gz", ".tgz", ".zip", ".tar", ".rar"}

func isArchiveName(name string) bool {
	lower := strings.ToLower(name)
	for _, s := range archiveSuffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

// StartDropWatcher 启动轮询（5s，阻塞——调用方 go 起）。origin 是归档根；
// scanDirs 是待扫目录（通常 [origin, exeDir]——exe 同级散包也收）。
func StartDropWatcher(m *Manager, origin string, scanDirs []string, notify NotifyFunc, stop <-chan struct{}) {
	installedDir := filepath.Join(origin, "installed")
	failedDir := filepath.Join(origin, "failed")
	_ = os.MkdirAll(installedDir, 0o755)
	_ = os.MkdirAll(failedDir, 0o755)

	scan := func() {
		for _, dir := range scanDirs {
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.IsDir() || !isArchiveName(e.Name()) {
					continue
				}
				path := filepath.Join(dir, e.Name())
				// 稳定性：两次采样 size 一致才处理（拷贝中的半包不动）
				fi1, err := os.Stat(path)
				if err != nil || fi1.Size() == 0 {
					continue
				}
				time.Sleep(500 * time.Millisecond)
				fi2, err := os.Stat(path)
				if err != nil || fi2.Size() != fi1.Size() {
					continue
				}
				dropInstall(m, path, installedDir, failedDir, notify)
			}
		}
	}
	scan() // 启动即扫一轮（不等首个 tick）
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			scan()
		}
	}
}

func dropInstall(m *Manager, path, installedDir, failedDir string, notify NotifyFunc) {
	name := filepath.Base(path)
	src, err := os.Open(path)
	if err != nil {
		return
	}
	mf, err := m.InstallArchive(src, name, nil)
	src.Close()
	switch {
	case err == nil:
		moveArchive(path, installedDir)
		notify("INFO", "origin/"+name, "已自动安装 "+mf.Type)
	case errors.Is(err, ErrExists):
		moveArchive(path, installedDir)
		notify("INFO", "origin/"+name, "插件已安装，跳过（不可重复安装）")
	default:
		moveArchive(path, failedDir)
		notify("ERROR", "origin/"+name, "自动安装失败: "+err.Error())
	}
}

func moveArchive(path, dir string) {
	_ = os.MkdirAll(dir, 0o755)
	target := filepath.Join(dir, filepath.Base(path))
	if err := os.Rename(path, target); err != nil {
		// 跨盘/占用：退化为拷贝 + 删除
		if data, rerr := os.ReadFile(path); rerr == nil {
			if werr := os.WriteFile(target, data, 0o644); werr == nil {
				_ = os.Remove(path)
			}
		}
	}
}
