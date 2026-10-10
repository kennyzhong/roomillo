# app 主干构建入口（Git Bash 运行；等价脚本 build.sh）
# 结构见 ARCHITECTURE.md：sdk(契约) / runtime(引擎) / trunk(发行装配)

SHELL := /bin/sh
GO      ?= go
BIN_DIR := bin

.PHONY: default install frontend gen probe server desktop plugins build work dev-server run test smoke kill clean help

default: build

help:
	@echo "make install      npm install（web/shell + plugins/*/frontend 自动收编）"
	@echo "make frontend     前端构建 → web/shell/dist + webassets 暂存"
	@echo "make gen          生成 internal/registry/gen_plugins.go（plugins.lock / PLUGINS=a,b）"
	@echo "make probe        执行真实注册表 → build/recipes.json（Type 冲突在此暴露）"
	@echo "make server       bin/roomillo-server.exe（单执行文件）"
	@echo "make desktop      bin/roomillo-desktop.exe（单执行文件，插件 exe 内嵌）"
	@echo "make plugins      按 plugins.lock exe= 编译子进程插件 → bin/plugins/"
	@echo "make build        = frontend + gen + probe + plugins + server + desktop"
	@echo "make work         go.work 收编 ./plugins 下全部 submodule"
	@echo "make dev-server PLUGINS=a,b   生成清单并 go run 服务器（本地联调）"
	@echo "make run          编译并启动服务器（http://localhost:8090）"
	@echo "make test         go test（全部 module）"
	@echo "make smoke        起服务器跑 e2e 冒烟，自动停止"
	@echo "make clean        清理 bin/ build/"

install:
	npm install

frontend:
	npm run build
	rm -rf internal/webassets/dist/shell
	mkdir -p internal/webassets/dist/shell
	cp -r web/shell/dist/. internal/webassets/dist/shell/

gen:
	$(GO) run ./cmd/genregistry $(if $(PLUGINS),-plugins $(PLUGINS),)

probe:
	mkdir -p build
	$(GO) run ./cmd/registry-probe > build/recipes.json
	@cat build/recipes.json

server:
	$(GO) build -o $(BIN_DIR)/roomillo-server.exe ./cmd/server

desktop:
	$(GO) build -tags desktop,production -ldflags "-H windowsgui" -o $(BIN_DIR)/roomillo-desktop.exe ./cmd/desktop

plugins:
	@grep -E '^[^#]*exe=' plugins.lock | while read -r _path exe; do \
		exe=$${exe#exe=}; \
		name=$$(basename $$exe); name=$${name%-plugin}; \
		echo "building plugin exe: $$name <- $$exe"; \
		$(GO) build -C $$exe -o "$(abspath $(BIN_DIR)/plugins)/$$name.exe" ./... ; \
	done

build: frontend gen probe plugins server desktop

work:
	$(GO) work init 2>/dev/null || true
	$(GO) work use .
	$(GO) work use -r ./plugins

dev-server: gen
	$(GO) run ./cmd/server

run: server
	./$(BIN_DIR)/roomillo-server.exe

test:
	$(GO) test ./...
	@for m in sdk runtime plugins/ui-template examples/*; do \
		[ -f "$$m/go.mod" ] || continue; \
		echo "== test $$m"; (cd $$m && $(GO) test ./...) || exit 1; \
	done

smoke: server
	./$(BIN_DIR)/roomillo-server.exe &
	sleep 3
	$(GO) test -run "Smoke" -v ./e2e
	taskkill //F //IM roomillo-server.exe 2>/dev/null || true

# kill 杀掉宿主与全部插件子进程（开发期清理）——孤儿插件进程会锁住
# bin/plugins/<名>.exe，让 make plugins/build 报 "being used by another process"。
# 注意插件子进程的 exe 名 = cmd 目录名去 -plugin（与宿主进程名不同，要分开杀）。
kill:
	-@taskkill //F //IM roomillo-server.exe 2>/dev/null || true
	-@taskkill //F //IM roomillo-desktop.exe 2>/dev/null || true
	-@taskkill //F //IM legacyapp-server.exe 2>/dev/null || true
	@for exe in $$(grep -E '^[^#]*exe=' plugins.lock | awk '{print $$2}' | sed 's/exe=//'); do 		name=$$(basename $$exe | sed 's/-plugin$$//'); 		taskkill //F //IM $$name.exe 2>/dev/null || true; 	done
	-@taskkill //F //IM legacyapp-plugin.exe 2>/dev/null || true
	@echo "kill: 宿主与插件子进程已清理"

clean:
	rm -rf $(BIN_DIR) build
