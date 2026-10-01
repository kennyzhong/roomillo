// Package webassets：前端产物唯一 embed 源。构建脚本把 shell 与插件前端
// 组装进 dist/（shell/、apps/<type>/ 两棵子树），server 与 desktop 两个
// main 共用——go:embed 不能跨包目录（禁 ..），独立成包避免双份产物漂移。
package webassets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// FS 返回产物根（dist/ 子树）。
func FS() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
