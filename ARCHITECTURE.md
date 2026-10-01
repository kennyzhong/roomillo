# ARCHITECTURE — app 主干的终极结构（2026-10-01 定稿并迁移完成）

> 本文档是结构规范的**唯一真相**。需求输入：多团队 submodule 插件交付（且插件可完全脱离主干开发）、
> PC(Wails)/server 双端单文件部署、go.work 开发流、internal 尽量收拢、nginx 降为可选边缘、
> 沿用 cloudillo 已验证契约（docs/cloudillo-reference）。
> 偏离本结构 = 偏离决策记录 §5，必须在 08-mapping §7 登记。
> 迁移执行记录：MIGRATION-STATUS.md（全部完成，双端 exe + 双冒烟验证通过）。

---

## 1. 终极目录结构（当前实际状态）

```
app/
├── go.mod                          # module app（发行装配层；replace 指向 ./sdk ./runtime ./plugins/ui-template）
├── go.work.example / go.work       # 开发期 workspace（make work 重新收编 submodule）
├── Makefile  build.sh  README.md  ARCHITECTURE.md  MIGRATION-STATUS.md  .gitignore
│
├── cmd/                            # ★ 全部可执行物（一个目录一个）
│   ├── server/main.go              #   服务器形态：webassets + registry → 单执行文件（-addr/-web）
│   ├── desktop/main.go             #   Wails 形态：webassets + registry + pluginbundle 释放 → 单执行文件
│   ├── genregistry/main.go         #   构建工具：生成 gen_plugins.go（-plugins / -lock plugins.lock）
│   └── registry-probe/main.go      #   构建工具：执行真实注册表 dump Recipe JSON（Type 冲突在此 panic）
│
├── internal/                       # 主干私有（仅发行装配相关）
│   ├── webassets/webassets.go      #   //go:embed all:dist —— 前端产物唯一 embed 源，双 main 共用
│   ├── pluginbundle/bundle.go      #   desktop 专用：Subprocess 插件 exe 内嵌 + 首启释放到用户缓存目录
│   ├── registry/gen_plugins.go     #   ★ 构建生成的 blank-import 清单（提交默认版=ui-template，保裸 build）
│   └── rules/rules.go              #   规则引擎占位（= 子进程插件，绝不进 Actor 循环）
│
├── sdk/                            # ★ 契约库 = 独立 module（module roomillo/sdk，零依赖）
│   ├── types/                      #   Envelope/Room/Subscriber/Plugin/Feature/Provider/RoomContext
│   ├── spi/                        #   Recipe（含 Subprocess 契约）/Register/All/NewProvider/RemoteControl
│   └── proto/plugin.proto          #   子进程 gRPC bidi 协议设计（Phase D）
│
├── runtime/                        # ★ 引擎库 = 独立 module（module roomillo/runtime；deps: websocket/go-plugin + sdk）
│   ├── container/                  #   Room Actor + RoomManager + PluginServer + ContainerRoom（+可执行规格测试）
│   ├── gate/                       #   WS 入口 + 升级前鉴权（+端到端规格测试，内联桩配方）
│   ├── bootstrap/                  #   组装根：BuildHandler(log, static fs.FS, Options) —— 不感知 embed
│   ├── core/                       #   WSMember 出站泵（慢消费者丢弃计数）
│   ├── auth/                       #   会话认证（token 体系升级落点：cloudillo 03 文档）
│   └── provider/                   #   local（spi 注册表工厂）/ goplugin（每 Room 独立子进程 + rebind）
│
├── plugins/ui-template/            # ★ 主干示范插件（进程内形态，自包含：backend+frontend+go.mod）
├── plugins.lock                    # 发行插件清单："<import 路径> [exe=<cmd 目录>]"（主干评审后提交）
│
├── examples/                       # 参考插件，各自独立 module（roomillo/examples/<n>）
│   ├── doc/realtime/mapcollab/gsmonitor/feed/files/profile/auth/
│   │                               #   每个含 <pluginpkg>/ + feature/（init 注册），自包含
│   └── sheets/                     #   ★ Subprocess 形态完整模板：sheets/+feature/+cmd/sheets-plugin/+frontend
│
├── web/                            # ★ 前端源码世界（npm workspace 成员）
│   ├── shell/                      #   宿主（Vue3；构建产物 dist/ 由 build.sh 收集进 webassets）
│   ├── libs/shell-client/          #   框架无关协议客户端（@roomillo/shell-client）
│   └── build-app-common.mjs        #   插件前端构建核心（待落地，见 §7）
│
├── deploy/                         # 可选 nginx 前门（只准反代到 Go）、systemd、Docker
├── e2e/                            # 全链路冒烟：登录 → WS → join → echo/sheets（服务器未起自动 Skip）
├── package.json                    # npm workspace 根（workspaces: web/shell, web/libs/*, plugins/*/frontend）
└── node_modules/                   # gitignore（@roomillo/* 为 junction 链接）
```

### embed 产物布局（internal/webassets/dist/，内容 gitignore + .gitkeep 占位）

```
dist/
├── shell/                          # web/shell 构建（build.sh 收集；未来版本戳 assets-<ver>/）
└── apps/<type>/                    # 插件前端构建（vite outDir 直写；Type 映射在插件自己的 vite 配置）
```

## 2. 模块依赖图（发布构建无环）

```
        ┌──── sdk (module roomillo/sdk) ◄─────────────┐
        │               ▲                          │
        ▼               │                          │
   runtime ◄── trunk ┘   plugins/*/backend      examples/*   插件团队 devhost
        ▲        (cmd/*)  (require sdk@tag)                (require sdk+runtime@tag)
        └── trunk require
```

- 发布：主干 go.mod `require` sdk/runtime/插件 的 tag；`replace` 仅指向仓内子目录（sdk/runtime/ui-template）。
- 开发：`make work` 生成 go.work（`go work use -r ./plugins`），本地联调免 require。
- sdk 毕业：接口冻结后把 `sdk/` 推成独立 git 仓库、改 module 路径、删 replace——机械操作。
- 插件完全脱离主干：插件仓 require sdk@tag（+runtime@tag 跑 10 行 devhost main）即可 `go run`。

## 3. 产物与部署矩阵

| | `make server` | `make desktop` |
|---|---|---|
| 产物 | `bin/roomillo-server.exe` **单文件**（20M） | `bin/roomillo-desktop.exe` **单文件**（24M） |
| 前端 | webassets embed | 同左 |
| 插件-进程内 | Local Provider（spi 注册表工厂） | 同左 |
| 插件-子进程 | `bin/plugins/<name>.exe`（plugins.lock exe= 项构建拷入） | pluginbundle 内嵌 → 首启释放到 `os.UserCacheDir()/roomillo/plugins/` |
| 插件-远端 | internal/proxy（Recipe.Upstream，留位） | — |
| 前置 nginx | 不需要；可选（deploy/nginx.conf.example） | 不可能也不需要 |

**铁律：nginx 永远只准反代到 Go 二进制，永远不准直通插件 Upstream——一切数据面必须穿过鉴权链。**

### 构建流水线（build.sh / make build，顺序即依赖）

1. `npm install && npm run build`：shell → `web/shell/dist`；插件前端 vite outDir 直写 `internal/webassets/dist/apps/<type>/`
2. 收集 shell 产物 → `internal/webassets/dist/shell/`
3. `go run ./cmd/genregistry`（读 plugins.lock / PLUGINS var）→ `internal/registry/gen_plugins.go`
4. `go run ./cmd/registry-probe > build/recipes.json`（Type 冲突在此 panic = 构建失败）
5. 对 plugins.lock 的 exe= 项：`go build -C <cmd目录> -o bin/plugins/<name>.exe`（exe 名 = 目录名去 -plugin）
6. `go build` 双端：`bin/roomillo-server.exe`；`bin/roomillo-desktop.exe`（-tags desktop,production -ldflags "-H windowsgui"）

模式即二进制：desktop/server 是两个 main，无 -desktop 运行参数（server 留 -addr，dev 留 -web）。

## 4. 插件团队流程

**路线 A（推荐起步）：主干 + submodule**
```
clone 主干 → git submodule add <插件仓> plugins/<name>/ → make work
→ make dev-server PLUGINS=app/<module路径>/feature    # 本地联调，不回推主干
→ 交付 = submodule PR + 主干 plugins.lock 加一行 → make build
```

**路线 B（完全脱离主干）**
```
插件仓 require roomillo/sdk@tag（+ roomillo/runtime@tag 仅 dev）
仓库内放 10 行 devhost/main.go：bootstrap.BuildHandler + 自己的注册
→ go run ./devhost 得到挂着自己插件的 WS 宿主
```

Subprocess 插件在 Recipe 中声明：`Subprocess: true` + `Handshake` + `NewRPCStub` + `NewRemote(raw, ctl RemoteControl)`——
远程包装与崩溃 rebind 归插件包（只有它知道自己的数据接口），宿主对具体插件零感知。

## 5. 决策记录（每条：选择 → 驱动 → 证据）

| # | 决策 | 为什么 | 证据/约束 |
|---|---|---|---|
| 1 | 三库：sdk / runtime / trunk | 插件自包含 module 后若 require 主干则发布构建成 module 环；拆出后无环、tag=版本化，且插件可完全脱离主干（runtime 引擎可被 devhost 依赖） | 用户需求定稿；go:embed 约束同理 |
| 2 | `internal/webassets` 单 embed 包 | go:embed 不能跨包目录（禁 ..）；双 main 各 embed 会双份漂移；bootstrap 收 fs.FS 参数保持引擎不感知 embed | go:embed 语言约束 |
| 3 | `cmd/{server,desktop}` 分家；插件 main 归插件所有 | 模式即二进制（-desktop 参数与 mode_*.go 退役）；Subprocess 插件的 main 在插件 module 内独立编译 → 产出 plugins/ 目录 | 用户定稿；原型已绕过 wails CLI |
| 4 | registry 由脚本生成（gen_plugins.go） | 插件集合本身动态（submodule 挂载/release 清单）；blank import 必须挂在两个 main 都引的包上；提交默认版保裸 build | 用户定稿：脚本生成 stub；Go 无 Windows 运行时 plugin |
| 5 | Recipe 携带 Subprocess 契约（Handshake/NewRPCStub/NewRemote + RemoteControl） | bootstrap 按 Recipe.Subprocess 自动分流 Provider（硬编码 providerRouter 删除）；sdk 不依赖 hashicorp（any + 断言）；远程包装归插件包 | go-plugin 握手机制；用户定稿 |
| 6 | Upstream = Provider 第三形态，internal/proxy 留位 | Local/Subprocess 覆盖不了"插件=别团队远端服务" | cloudillo proxy crate 仅管跨站信任 |
| 7 | nginx = deploy/ 可选边缘 | PC 端无 nginx；cloudillo 内建 ACME（单二进制即边缘）被验证 | cloudillo-core/src/acme.rs |
| 8 | Register Type 冲突 panic + registry-probe 构建期执行 | 多团队冲突必须构建期暴露（原静默忽略已被测试锁定为 fail-fast） | 用户流程需求 |
| 9 | **goplugin 每 Room 独立子进程**（原 P0 已修复） | 原 subproc map 跨 Room 共享同一子进程 → 数据串房间，违反 NewPlugin 生命周期语义 | spi.go 契约注释；审计 P0 |
| 10 | gate/room 规格测试内联桩配方 | 引擎 module 不得依赖 examples（internal 可见性与分层双向约束） | 分层纪律 |
| 11 | e2e 冒烟先登录 + 走 127.0.0.1 | WS 升级前有鉴权（401）；Windows localhost 可能解析 [::1] 而服务器只绑 IPv4 | 迁移实测 |
| 12 | web/ 收拢 + vite 产物直写/收集进 webassets | npm workspace glob 不可逃出根（plugins/*/frontend 钉死 npm 根在仓库根）；插件 dist 自包含 | npm workspaces 约束 |

## 6. 未决项（不阻塞结构）

| # | 项 | 落点 |
|---|---|---|
| 1 | AppFrame iframe 无 sandbox（P0）——需配套 scoped token，与凭证改造同批 | web/shell + runtime/auth（cloudillo 03 §5） |
| 2 | Room 空闲回收（cloudillo：上限 100 实例 + 1h 逐出） | runtime/core scheduler |
| 3 | Feature 能力边界：Init 传全量 plugins map，注释承诺只给 Requires（P1 小改） | runtime/container/manager.go:103 |
| 4 | token 体系升级（file-scoped token / TTL / 一次性票据 / 80% 续期） | runtime/auth（cloudillo 03） |
| 5 | per-user 全局通知通道（bus 等价物） | 08 §3.5 已登记 |
| 6 | build-app-common.mjs 薄壳化插件前端构建 + manifest.ts→cloudillo.json 契约 + 版本戳缓存破坏 | web/（cloudillo esbuild-common 模式） |
| 7 | ydoc 长期运行 op log 无 compact（SetSnapshot 不截断） | examples/doc（cloudillo 07 compact_updates 语义） |
