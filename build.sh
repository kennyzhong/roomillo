#!/usr/bin/env bash
# 全量构建流水线（ARCHITECTURE.md）：前端 → Go stub 生成 → 探针 → 插件 exe → Go 双端。
# Windows 用户请跑在 Git Bash 里；等价 make build。
set -e
cd "$(dirname "$0")"

# 跨平台（GB-1）：二进制后缀按 GOOS（windows=.exe，其余无后缀）。
GOOS_VAL=$(go env GOOS)
if [ "$GOOS_VAL" = "windows" ]; then EXE_EXT=.exe; else EXE_EXT=""; fi

# 1. 前端：shell + 插件前端（npm workspaces）。
#    插件前端 vite outDir 直写 internal/webassets/dist/apps/<type>（Type 映射在插件自己的配置里）；
#    shell 产物自包含在 web/shell/dist，由下一步收集。
npm install
npm run build
rm -rf internal/webassets/dist/shell
mkdir -p internal/webassets/dist/shell
cp -r web/shell/dist/. internal/webassets/dist/shell/

# 2. Go stub：生成 import 清单（读 plugins.lock；本地联调用 make dev-server PLUGINS=...）
go run ./cmd/genregistry

# 3. 探针：执行真实注册表 → Recipe JSON（Type 冲突在此构建期 panic 暴露）
mkdir -p build
go run ./cmd/registry-probe > build/recipes.json
cat build/recipes.json

# 4. Subprocess 插件 exe（plugins.lock 中带 exe= 的项；exe 名 = cmd 目录名去 -plugin）
#    本机构建依赖 go.work（make work）；正式发布由主干 go.mod require 插件 tag。
grep -E '^[^#]*exe=' plugins.lock | while read -r _path exe; do
	exe=${exe#exe=}
	name=$(basename "$exe"); name=${name%-plugin}
	echo "building plugin exe: $name <- $exe"
	go build -C "$exe" -o "../../bin/plugins/$name$EXE_EXT" ./...
done

# 5. Go 双端（模式即二进制）
go build -o bin/roomillo-server$EXE_EXT ./cmd/server
go build -tags desktop,production -ldflags "-H windowsgui" -o bin/roomillo-desktop.exe ./cmd/desktop

echo "build ok: bin/roomillo-server$EXE_EXT + bin/roomillo-desktop.exe"
