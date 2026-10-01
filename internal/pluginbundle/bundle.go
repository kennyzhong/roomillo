// Package pluginbundle：desktop 专用——Subprocess 插件 exe 的内嵌与首启释放。
// 构建脚本把选中的插件 exe 暂存进 dist/（gitignore），desktop 编译时内嵌；
// 启动时释放到用户缓存目录，PC 端交付物因此是单执行文件。
package pluginbundle

import (
	"embed"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// Has 报告是否内嵌了任何插件 exe。
func Has() bool {
	names, err := fs.Glob(distFS, "dist/*.exe")
	return err == nil && len(names) > 0
}

// Extract 释放内嵌 exe 到 dest；同名且同尺寸则跳过。返回实际释放数量。
func Extract(dest string) (int, error) {
	entries, err := fs.ReadDir(distFS, "dist")
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".exe") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return n, err
		}
		target := filepath.Join(dest, e.Name())
		if st, err := os.Stat(target); err == nil && st.Size() == info.Size() {
			continue
		}
		src, err := distFS.Open("dist/" + e.Name())
		if err != nil {
			return n, err
		}
		out, err := os.Create(target)
		if err != nil {
			src.Close()
			return n, err
		}
		_, err = io.Copy(out, src)
		src.Close()
		out.Close()
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
