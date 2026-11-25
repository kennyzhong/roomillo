# app 主干构建入口（Git Bash 运行；等价脚本 build.sh）
# 结构见 ARCHITECTURE.md：sdk(契约) / runtime(引擎) / trunk(发行装配)

SHELL := /bin/sh
GO      ?= go
PYTHON  ?= python
BIN_DIR := bin
# 跨平台（GB-1）：二进制后缀按 GOOS（windows=.exe，其余无后缀）。
GOOS    ?= $(shell $(GO) env GOOS)
ifeq ($(GOOS),windows)
EXE_EXT := .exe
else
EXE_EXT :=
endif

.PHONY: default install frontend gen probe server desktop plugins build work dev-server run test smoke kill clean linux-dist start_server stop_server status_server help

default: build

help:
	@echo "make install      npm install（web/shell + plugins/*/frontend 自动收编）"
	@echo "make frontend     前端构建 → web/shell/dist + webassets 暂存"
	@echo "make gen          生成 internal/registry/gen_plugins.go（plugins.lock / PLUGINS=a,b）"
	@echo "make gen-all      全量装配版 gen（内置精简 lock 之上的开发全量）"
	@echo "make packages     打 6 个动态插件包 → origin/（拷包即装，D23）"
	@echo "make probe        执行真实注册表 → build/recipes.json（Type 冲突在此暴露）"
	@echo "make server       bin/roomillo-server$(EXE_EXT)（单执行文件）"
	@echo "make desktop      bin/roomillo-desktop.exe（单执行文件，插件 exe 内嵌）"
	@echo "make plugins      按 plugins.lock exe= 编译子进程插件 → bin/plugins/"
	@echo "make build        = frontend + gen + probe + plugins + server + desktop"
	@echo "make work         go.work 收编 ./plugins 下全部 submodule"
	@echo "make dev-server PLUGINS=a,b   生成清单并 go run 服务器（本地联调）"
	@echo "make run          编译并启动服务器（http://localhost:8090）"
	@echo "make test         go test（全部 module）"
	@echo "make smoke        起服务器跑 e2e 冒烟，自动停止"
	@echo "make clean        清理 bin/ build/"
	@echo "make linux-dist   交叉编译 Linux 发行包（server+lock 插件）→ bin/roomillo-linux-<arch>-<日期>.tar.gz"
	@echo "make start_server  服务器侧运维（DEPLOY_DIR=/opt/roomillo）：nohup 起部署机上的 roomillo"
	@echo "make stop_server   服务器侧：pkill roomillo-server"

install:
	npm install

frontend:
	npm run build
	rm -rf internal/webassets/dist/shell
	mkdir -p internal/webassets/dist/shell
	cp -r web/shell/dist/. internal/webassets/dist/shell/

# Build ALL frontends (2026-11-18): shell + app/plugins/* + independent repos ../roomillo.plugin.*
# (each plugin frontend runs `npm run build` writing into webassets; failures are skipped
# with a summary at the end and non-zero exit). Note: needs each frontend/node_modules installed.
frontend-all:
	npm run build
	rm -rf internal/webassets/dist/shell
	mkdir -p internal/webassets/dist/shell
	cp -r web/shell/dist/. internal/webassets/dist/shell/
	@fail=0; \
	for d in $$(ls -d plugins/* ../roomillo.plugin.* 2>/dev/null); do \
		if [ -f "$$d/frontend/package.json" ] && grep -q '"build"' "$$d/frontend/package.json"; then \
			echo "==> $$d/frontend"; \
			( cd "$$d/frontend" && npm run build ) || { echo "!! $$d build FAILED (skipped)"; fail=1; }; \
		fi; \
	done; \
	if [ $$fail -ne 0 ]; then echo "### frontend-all: some plugin builds failed (see !! lines above)"; exit 1; fi

gen:
	$(GO) run ./cmd/genregistry $(if $(PLUGINS),-plugins $(PLUGINS),)

# 开发期全量装配（内置精简 lock 之上）：单行定义——续行产生的 TAB 会把
# -plugins 的值在 shell 里拆散（实测只有第一段生效）。
DEV_PLUGINS = roomillo/plugins/ui-template/backend,roomillo/plugin/exampleinnerdb/innerdb,roomillo/plugin/exampleinnerdb/timer,roomillo/plugin/examplecrud/crud,roomillo/plugin/admintemplate/admin,roomillo/plugin/gdeditor,roomillo/plugin/slghexmap,roomillo/plugin/slgperfcatch,roomillo/plugin/sheets/plugin,roomillo/plugin/diwansheets/backend/plugin,roomillo/plugin/neuralsnake

gen-all:
	$(GO) run ./cmd/genregistry -plugins $(DEV_PLUGINS)

# packages（D23 配套）：6 个转动态的 subprocess 插件打包 → origin/<type>.zip
# （实现体 build/packages.py：exe 编译不依赖 lock；manifest 照 legacy_app 范式；
#   www 取 webassets/dist/apps/<type> 现成产物。起服后 drop 监视自动收编。）
packages:
	$(PYTHON) build/packages.py

probe:
	mkdir -p build
	$(GO) run ./cmd/registry-probe > build/recipes.json
	@cat build/recipes.json

server:
	$(GO) build -o $(BIN_DIR)/roomillo-server$(EXE_EXT) ./cmd/server

desktop:
	$(GO) build -tags desktop,production -ldflags "-H windowsgui" -o $(BIN_DIR)/roomillo-desktop.exe ./cmd/desktop

plugins:
	@grep -E '^[^#]*exe=' plugins.lock | while read -r _path exe; do \
		exe=$${exe#exe=}; \
		name=$$(basename $$exe); name=$${name%-plugin}; \
		echo "building plugin exe: $$name <- $$exe"; \
		$(GO) build -C $$exe -o "$(abspath $(BIN_DIR)/plugins)/$$name$(EXE_EXT)" ./... ; \
	done

build: frontend gen probe plugins server desktop

work:
	$(GO) work init 2>/dev/null || true
	$(GO) work use .
	$(GO) work use -r ./plugins

dev-server: gen
	$(GO) run ./cmd/server

run: server
	./$(BIN_DIR)/roomillo-server$(EXE_EXT)

test:
	$(GO) test ./...
	@for m in sdk runtime plugins/ui-template examples/*; do \
		[ -f "$$m/go.mod" ] || continue; \
		echo "== test $$m"; (cd $$m && $(GO) test ./...) || exit 1; \
	done

smoke: gen-all
	-@taskkill //F //IM roomillo-server$(EXE_EXT) 2>/dev/null || true
	@for exe in $$(grep -E '^[^#]*exe=' plugins.lock | awk '{print $$2}' | sed 's/exe=//'); do 		name=$$(basename $$exe | sed 's/-plugin$$//'); 		taskkill //F //IM $$name$(EXE_EXT) 2>/dev/null || true; 	done
	$(GO) build -o $(BIN_DIR)/roomillo-server$(EXE_EXT) ./cmd/server
	./$(BIN_DIR)/roomillo-server$(EXE_EXT) &
	sleep 3
	$(GO) test -run "Smoke" -v ./e2e
	taskkill //F //IM roomillo-server$(EXE_EXT) 2>/dev/null || true

# kill 杀掉宿主与全部插件子进程（开发期清理）——孤儿插件进程会锁住
# bin/plugins/<名>.exe，让 make plugins/build 报 "being used by another process"。
# 注意插件子进程的 exe 名 = cmd 目录名去 -plugin（与宿主进程名不同，要分开杀）。
kill:
	-@taskkill //F //IM roomillo-server$(EXE_EXT) 2>/dev/null || true
	-@taskkill //F //IM roomillo-desktop.exe 2>/dev/null || true
	-@taskkill //F //IM legacyapp-server.exe 2>/dev/null || true
	@for exe in $$(grep -E '^[^#]*exe=' plugins.lock | awk '{print $$2}' | sed 's/exe=//'); do 		name=$$(basename $$exe | sed 's/-plugin$$//'); 		taskkill //F //IM $$name$(EXE_EXT) 2>/dev/null || true; 	done
	-@taskkill //F //IM legacyapp-plugin.exe 2>/dev/null || true
	@echo "kill: 宿主与插件子进程已清理"

clean:
	rm -rf $(BIN_DIR) build

# 服务器侧运维（GB-1 补充）：在**部署机**上执行（部署目录由 DEPLOY_DIR 指定，
# 缺省 /opt/roomillo）。部署机没有源码仓时用发行包内的 deploy/Makefile.ops：
#   make -f Makefile.ops start_server
DEPLOY_DIR ?= /opt/roomillo
SERVER_ADDR ?= 127.0.0.1:8090

start_server:
	@cd $(DEPLOY_DIR) && nohup ./roomillo-server -addr $(SERVER_ADDR) >> roomillo.log 2>&1 & echo "started → $(DEPLOY_DIR)roomillo.log"

stop_server:
	-pkill -f roomillo-server
	@echo "stopped (roomillo-server)"

status_server:
	@ss -tlnp | grep -E ':8090|:443 ' || echo "(443/8090 未监听)"
	@ps aux | grep "[r]oomillo-server" || echo "(roomillo-server 未运行)"

# linux-dist（GB-1）：Windows 上交叉编译 Linux 发行包并打成单文件 tar.gz。
# 布局 = roomillo-server + plugins/<name>（与宿主 ExeDir=exe 同级 plugins/ 约定一致，
# 解包即可运行）。插件集 = plugins.lock exe= 项；GOARCH 可覆盖（默认 amd64）。
LINUX_GOARCH ?= amd64

linux-dist:
	@rm -rf $(BIN_DIR)/linux/roomillo-server $(BIN_DIR)/linux/plugins $(BIN_DIR)/linux/public
	@rm -f $(BIN_DIR)/linux/roomillo-linux-*.tar.gz
	@mkdir -p $(BIN_DIR)/linux/plugins $(BIN_DIR)/linux/public
	GOOS=linux GOARCH=$(LINUX_GOARCH) $(GO) build -ldflags "-s -w" -o $(BIN_DIR)/linux/roomillo-server ./cmd/server
	@grep -E '^[^#]*exe=' plugins.lock | while read -r _path exe; do 		exe=$${exe#exe=}; 		name=$$(basename $$exe); name=$${name%-plugin}; 		echo "linux plugin: $$name <- $$exe"; 		GOOS=linux GOARCH=$(LINUX_GOARCH) $(GO) build -C $$exe -ldflags "-s -w" -o "$(abspath $(BIN_DIR)/linux/plugins)/$$name" ./... ; 	done
	@cp -r internal/webassets/dist/shell $(BIN_DIR)/linux/public/shell
	@cp -r internal/webassets/dist/apps $(BIN_DIR)/linux/public/apps
	@cp deploy/Makefile.ops deploy/roomillo.service $(BIN_DIR)/linux/
	@cd $(BIN_DIR)/linux && STAMP=$$(date +%Y%m%d) && tar -czf roomillo-linux-$(LINUX_GOARCH)-$$STAMP.tar.gz roomillo-server plugins public Makefile.ops roomillo.service && echo "打包完成: bin/linux/roomillo-linux-$(LINUX_GOARCH)-$$STAMP.tar.gz"
	@echo "（bin/linux/ 不在拷包监视范围，不会被 origin/ 收编）"
	@echo "服务器侧: tar xzf <包> && chmod +x roomillo-server plugins/* && ./roomillo-server -addr :8090"
