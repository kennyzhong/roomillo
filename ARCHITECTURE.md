# ARCHITECTURE — app 主干的终极结构（2026-10-01 定稿并迁移完成）

> 本文档是结构规范的**唯一真相**。需求输入：多团队 submodule 插件交付（且插件可完全脱离主干开发）、
> PC(Wails)/server 双端单文件部署、go.work 开发流、internal 尽量收拢、nginx 降为可选边缘、
> 沿用 cloudillo 已验证契约（roomillo.doc/cloudillo-reference）。
> 偏离本结构 = 偏离决策记录 §5，必须在 08-mapping §7 登记。
> 迁移执行记录：MIGRATION-STATUS.md（全部完成，双端 exe + 双冒烟验证通过）。
> 子系统逻辑展开：doc/SUBSYSTEMS.md；插件作者入门：doc/PLUGIN-AUTHOR-GUIDE.md（2026-11-23）。

---

## 1. 终极目录结构（当前实际状态）

```
app/
├── go.mod                          # module roomillo（发行装配层；replace 指向 ../roomillo-sdk ./runtime ./plugins/ui-template）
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
├── runtime/                        # ★ 引擎库 = 独立 module（module roomillo/runtime；deps: websocket/go-plugin + sdk【独立仓，见下】）
│   ├── container/                  #   Room Actor + RoomManager + PluginServer + ContainerRoom（+可执行规格测试）
│   ├── gate/                       #   WS 入口 + 升级前鉴权（+端到端规格测试，内联桩配方）
│   ├── bootstrap/                  #   组装根：BuildHandler(log, static fs.FS, Options) —— 不感知 embed
│   ├── core/                       #   WSMember 出站泵（慢消费者丢弃计数）
│   ├── auth/                       #   会话认证（token 体系升级落点：cloudillo 03 文档）
│   └── provider/                   #   local（spi 注册表工厂）/ goplugin（每类型共享子进程 + rebind，v3 多 Room，见决策 #9）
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

### sdk 独立仓（2026-11-23 提取；2026-11-26 module path 迁移完成）

`app/sdk/` 已提取为**独立仓** `E:\Proj\vue3\roomillo\roomillo-sdk`（git，已 push
`github.com/kennyzhong/roomillo-sdk` 的 `main` 分支）——契约库不再在 app 仓内。

- **module path 已迁移**：`module github.com/kennyzhong/roomillo-sdk`（2026-11-26 全生态 import 改写完成：sdk 内部 7 文件 + 主干 37 文件 + 23 插件仓）；
- **消费方 require 真路径**：app/runtime/examples/插件仓一律 `require github.com/kennyzhong/roomillo-sdk v0.0.0-<pseudo>`（**分支引用伪版本**，未打 tag；成熟后 tag 升级为真版本）；
- 开发期用 `go.work` 的 `replace github.com/kennyzhong/roomillo-sdk => ../roomillo-sdk` 指向本地源码；
- 包结构不变：`types / spi / proto / channel / dynamic / manifest / cmd/pluginpack`。

### embed 产物布局（internal/webassets/dist/，内容 gitignore + .gitkeep 占位）

```
dist/
├── shell/                          # web/shell 构建（build.sh 收集；未来版本戳 assets-<ver>/）
└── apps/<type>/                    # 插件前端构建（vite outDir 直写；Type 映射在插件自己的 vite 配置）
```

## 2. 模块依赖图（发布构建无环）

```
        ┌──── sdk (module github.com/kennyzhong/roomillo-sdk) ◄─────────────┐
        │               ▲                          │
        ▼               │                          │
   runtime ◄── trunk ┘   plugins/*/backend      examples/*   插件团队 devhost
        ▲        (cmd/*)  (require sdk@tag)                (require sdk+runtime@tag)
        └── trunk require
```

- 发布：主干 go.mod `require` sdk/runtime/插件 的 tag；`replace` 指向 sdk（外部仓 `../roomillo-sdk`）与 runtime/ui-template（仓内）。
- 开发：`make work` 生成 go.work（`go work use -r ./plugins`），本地联调免 require。
- sdk 毕业（半迁移，2026-11-23）：`sdk/` 已提取独立仓 `../roomillo-sdk`、push `github.com/kennyzhong/roomillo-sdk@main`，但 **module path 未改、未 tag**。发布日一次机械操作：改 module path → 全生态 import 改写 → 打 tag → 23 仓删 replace 换 require。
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
插件仓 require github.com/kennyzhong/roomillo-sdk@版本（+ roomillo/runtime@tag 仅 dev）
仓库内放 10 行 devhost/main.go：bootstrap.BuildHandler + 自己的注册
→ go run ./devhost 得到挂着自己插件的 WS 宿主
```

Subprocess 插件在 Recipe 中声明：`Subprocess: true` + `Handshake` + `NewRPCStub` + `NewRemote(raw, ctl RemoteControl)`——
远程包装与崩溃 rebind 归插件包（只有它知道自己的数据接口），宿主对具体插件零感知。
**操作手册**：添加/装配插件的步骤、集成链路与实测坑见 `PLUGIN-GUIDE.md`（入口可见性由装配决定）。

## 4.6 插件发行形态（2026-11-23 用户拍板）

一个插件作者**发行自己的插件**，两条路，分端：

| 端 | 发行形态 | 落实到动作 |
|---|---|---|
| **PC（desktop）** | **zip 动态安装** | 插件作者用 `pluginpack` 产 zip（exe + www + 自动 plugin.json）→ 部署者丢 `origin/` 拷包即装 / 管理页上传。**不碰 app 主干** |
| **server** | **编译集成（性能）** | 但**插件集由使用者掌控**——使用者自己决定哪几个插件编进 server 二进制，不被 app 主干预设的固定集锁死 |

**server 编译集成的两条掌控路径**：

1. **app 主干自用**：`plugins.lock` 加一行 `import 路径 [exe=...]` → `make gen && make plugins && make server`——这是
   *app 仓库本身*发行时的便利层（genregistry 生成 blank-import 清单），不是给外部使用者的通用接口。
2. **使用者自定义（通用形态）**：使用方自己写一个 `main.go`，blank import 自己想编进的插件
   （`import 即注册`），装配 `boot.Handler(opts)` / `runtime/bootstrap.BuildHandler`——**装配掌控权就在这个
   main 的一列 import 里**。这条依赖 sdk/runtime/boot 发布（module tag），是"掌控留给使用者"的终态；
   现阶段使用方仍可 clone 主干改 plugins.lock 达到同样效果。

**边界**：动态安装插件**仍必须 Subprocess**（Go Windows 无运行时加载，D1 约束）——zip 装的是子进程 exe；
编译集成（server）不受此约束，可 Local（进程内，高性能）也可 Subprocess。

## 4.5 插件 API 面（非 Room 请求-应答，proto 二进制直通；2026-10-02 用户定稿）

每个插件可有两条数据面。**分工判据**：需要广播/串行写/Actor 内合并 → Room 面（`/ws` + Envelope JSON，
现有语义不变）；一次性请求-应答、大载荷、无 fan-out（导入/导出/快照/元信息）→ **API 面**：

- 路由：`POST /api/plugin/<type>/<id>`（type = Recipe.Type；id = 24 位 base62 文档 ID，Room 面与
  API 面同 id 寻址）。主干统一会话鉴权（同 `/api`），身份由主干以 `X-Roomillo-Identity` 头服务端注入，
  **禁止客户端自报身份**。id 留在路径上是承重设计：未来 file-scoped token（cloudillo 03 §5）在主干
  按 id 做 scope 执法，无须解码 payload。
- 载荷帧格式（用户定稿 2026-10-02）：请求/响应体 = **`[2 字节 type（大端 uint16）][protobuf 消息字节]`**。
  type 是**唯一分发键**：插件 `ApiRouter` 按 type switch 分发、各 handler 据此 unmarshal 具体消息；
  code↔message 对照表写在插件 proto 文件头（唯一注册处）；`0x0000` = `ApiError{err_code,msg}`（插件级
  业务错误），`0xFFFF` 保留；响应帧回显请求 type。同一帧格式**原样**作为子进程流上 API_REQ/API_RESP 帧
  的 payload——HTTP 体与流上字节完全一致，bridge 纯字节拷贝。主干对 type 与 payload 均不解释（透明二进制）。
- proto 归插件仓所有，前端用 protoc 生成 TS（protobuf-es / ts-proto，首次落地时定）。
- 错误：主干级（401/404 type 不存在/413/超时）走 §3.12 JSON 封套；插件级业务错误 = 帧内 ApiError。
- 承载（用户更正 2026-10-02：**只有一条通道**）：复用 sdk/proto/plugin.proto 的**单条 gRPC 常驻双向流**
  （Phase D）——Frame 增 `API_REQ/API_RESP` 分型与 `id` 通用字段，API 帧与 Room 帧同流复用，流内有序由
  gRPC 保证；宿主 bridge 鉴权后按 id 定位（GetOrCreate）对应 Room 的子进程连接，把帧写入该流
  （**不经 Room mailbox**），`req_id` 关联应答。API 写与并发 Room op 的状态一致性由插件内部保证
  （router 把写结果并入自身串行循环）——宿主零感知。
- 大小上限：默认 8MiB 量级（参考 diwan updatelog 帧上限），per-type 可调——首次落地（D1）时定稿。

**首次落地（2026-10-24，gd_editor）实施回填**：原定 diwan 首落地未成行，实际首落地 = gd_editor 配表校验插件。

- **proto 归插件仓**：`roomillo.plugin.gd_editor/proto/gdeditor.proto`（type 表写在文件头 = 唯一注册处）。
- **代码生成**：`scripts/gen-proto.sh` 一条命令双端——Go `protoc-gen-go`（PATH）+ TS `@bufbuild/protoc-gen-es v2`（npx/node_modules/.bin；**Windows 坑：必须指向 `protoc-gen-es.cmd`，直指裸文件报 "not a valid Win32 application"**；protoc 不自建输出根目录，先 mkdir）。§4.5 留的"protobuf-es vs ts-proto"就此定：**protoc-gen-es**。
- **两侧样板**（后续插件照抄）：后端 `internal/api/router.go`（剥 2 字节 type → switch → 错误统一 `0x0000 ApiError`，err_code→HTTP 状态映射）+ 前端 `src/api/frame.ts`（encode/decode + callApi）。
- **err_code→HTTP**：宿主把回帧 err_code 直接当 HTTP 状态，插件级错误帧必须换算（400/404/409/413/500）。
- **复用 Room push**：检查等异步结果经 dynamic.Server.Push → BROADCAST → Room 面 Envelope JSON（op=checks.done），前端另以 API 轮询兜底；"最近结果"槽位以小 mutex 保护 = 对 recv loop 唯一访问者契约的**已登记受控例外**（跨进程无 mailbox 可回流）。

## 5. 决策记录（每条：选择 → 驱动 → 证据）

| # | 决策 | 为什么 | 证据/约束 |
|---|---|---|---|
| 1 | 三库：sdk / runtime / trunk | 插件自包含 module 后若 require 主干则发布构建成 module 环；拆出后无环、tag=版本化，且插件可完全脱离主干（runtime 引擎可被 devhost 依赖）。**附注（2026-10-02）**：sdk 允许 grpc+protobuf 直接依赖（proto 生成物 + sdk/channel 流管道）——go-plugin 本身已带 grpc，插件依赖图零增长 | 用户需求定稿；go:embed 约束同理 |
| 2 | `internal/webassets` 单 embed 包 | go:embed 不能跨包目录（禁 ..）；双 main 各 embed 会双份漂移；bootstrap 收 fs.FS 参数保持引擎不感知 embed | go:embed 语言约束 |
| 3 | `cmd/{server,desktop}` 分家；插件 main 归插件所有 | 模式即二进制（-desktop 参数与 mode_*.go 退役）；Subprocess 插件的 main 在插件 module 内独立编译 → 产出 plugins/ 目录 | 用户定稿；原型已绕过 wails CLI |
| 4 | registry 由脚本生成（gen_plugins.go） | 插件集合本身动态（submodule 挂载/release 清单）；blank import 必须挂在两个 main 都引的包上；提交默认版保裸 build | 用户定稿：脚本生成 stub；Go 无 Windows 运行时 plugin |
| 5 | Recipe 携带 Subprocess 契约（Handshake/NewRPCStub/NewRemote + RemoteControl） | bootstrap 按 Recipe.Subprocess 自动分流 Provider（硬编码 providerRouter 删除）；sdk 不依赖 hashicorp（any + 断言）；远程包装归插件包 | go-plugin 握手机制；用户定稿 |
| 6 | Upstream = Provider 第三形态，internal/proxy 留位 | Local/Subprocess 覆盖不了"插件=别团队远端服务" | cloudillo proxy crate 仅管跨站信任 |
| 7 | nginx = deploy/ 可选边缘 | PC 端无 nginx；cloudillo 内建 ACME（单二进制即边缘）被验证 | cloudillo-core/src/acme.rs |
| 8 | Register Type 冲突 panic + registry-probe 构建期执行 | 多团队冲突必须构建期暴露（原静默忽略已被测试锁定为 fail-fast） | 用户流程需求 |
| 9 | ~~goplugin 每 Room 独立子进程~~ **v3 反转（2026-11-07）：每插件类型一个共享子进程，多 Room 承载**（原 per-Room 是 P0 数据串房的权宜修复；正解 = 隔离来自 Room 模型：INIT.id=room id 绑定流、**每流一个 Handler 实例**（HandlerFactory 结构保证，跨房状态不可表达）、持久层 room 维度键）。进程生命周期 = refcount（首 Room 拉起 / 末 Room SHUTDOWN 优雅停机+超时 Kill 兜底）；崩溃按类型集体 rebind（代际号防重复 launch）；RemoteControl.Close 语义 = detach（断流+refcount--，插件 remote 层零改动）。P0 教训沉淀为结构防线（kit 强制），不再靠插件自觉 | 用户定调"每 Room 一子进程是严重偏离设计"；DEV-PLAN.md:88（Windows 孤儿 14 个）、DYNAMIC-PLUGINS-PLAN.md:427（规模）；协议层 plugin 字段共享预留 |
| 10 | gate/room 规格测试内联桩配方 | 引擎 module 不得依赖 examples（internal 可见性与分层双向约束） | 分层纪律 |
| 11 | e2e 冒烟先登录 + 走 127.0.0.1 | WS 升级前有鉴权（401）；Windows localhost 可能解析 [::1] 而服务器只绑 IPv4 | 迁移实测 |
| 12 | web/ 收拢 + vite 产物直写/收集进 webassets | npm workspace glob 不可逃出根（plugins/*/frontend 钉死 npm 根在仓库根）；插件 dist 自包含 | npm workspaces 约束 |
| 13 | 插件 API 面（§4.5）：POST /api/plugin/<type>/<id>，载荷 = 2 字节 type + protobuf 二进制透明转发，插件内部 router 按 type 分发；承载 = 单条 gRPC 常驻双向流复用（不新增通道）；与 Room 面（WS Envelope JSON）分工并存 | 用户定稿（2026-10-02）：非 Room 请求-应答（导入/导出/快照）不挤占 Room mailbox；主干须保持零插件感知；proto 归插件、前端生成 TS；新插件前端尽量 TS | cloudillo-reference/08 §7 已登记（对 3.12 JSON 封套的偏离）；首次落地 = diwan-reference/08 §3.10（D1/D1b） |
| 14 | **子进程插件跨停服持久化 = 直写 rtdb（firebase 存储）同源 SQLite**（2026-11-05，slg_perf_catch 首例）：调度器状态/TPS 回填以 `root=RoomID` upsert 进 `rtdb.db` 的 `rtdb(root,path,val)` 表（env `RTDB_DB` 同契约），重启时进程内水合续跑。**为什么子进程直写而非经宿主 innerdb 引擎**：调度器在插件子进程，与宿主侧引擎实例之间无请求通道（SYNC_REQ 只能宿主→子进程发起），直写复用同一张表/写穿语义/隔离语义，PoC 期不动 SDK/gate/Recipe；若未来要通用化（插件↔宿主服务互相调用），需 Recipe.ExtraPlugins/ExtraFeatures + RemotePlugin.CallEnv/SetPushTap 三处扩展（2026-11-05 已设计未实施，见 slg_perf_catch 排障记录） | 用户定调"持久化用内部的内存 firebase"；innerdb sqlite.go 表形状/env 契约 |
| 15 | **子进程插件生命周期契约（v3 随决策 #9 反转落地）**：进程级 `Lifecycle{Init(配置读/开资源)/Start(起 worker)/Stop(存档 flush/关资源)}`（sdk/dynamic，Serve 自动编排；`ROOMILLO_PLUGIN_CONFIG` env 注入配置路径）+ `SHUTDOWN` 帧（refcount 归零/卸载/宿主退出的优雅停机通道——go-plugin Kill 是强杀，这是 end 存档窗口的唯一路径）。存档哲学 = 写穿（D6）为准，Stop 只做 flush；**per-Room 存档窗口 = 流关闭时的 `RoomCloser.CloseRoom()`**（recv loop 内联，推送仍可用）。ProtocolVersion 2→3（INIT 带 room id + SHUTDOWN 帧 + 每流 Handler 实例），新旧混跑握手期响亮失配 | 用户定调 init/start/end 接口（配置读、开 DB、run goroutine / 存档、关 DB、退出）；go-plugin v1.8 无优雅主循环退出 |
| 16 | **插件发行形态分端（2026-11-23 用户拍板）**：PC（desktop）= zip 动态安装（pluginpack 产 zip → origin/ 拷包即装，插件作者零主干依赖）；server = 编译集成（性能）但**插件集掌控留给使用者**（使用方自己 main blank-import 想编的插件 = 装配掌控权，`plugins.lock` 仅 app 主干自用的便利层，非通用接口）。**动态安装插件仍必须 Subprocess**（D1：Go Windows 无运行时加载）；编译集成不受限（可 Local 也可 Subprocess） | 用户定调"pc 端 zip 安装、server 编译在一起、掌控留给使用者"；§4.6 展开 |

## 6. 未决项（不阻塞结构）

| # | 项 | 落点 |
|---|---|---|
| 1 | AppFrame iframe 无 sandbox（P0）——需配套 scoped token，与凭证改造同批 | web/shell + runtime/auth（cloudillo 03 §5） |
| 2 | ~~Room 空闲回收~~ **已落地（2026-10-07）**：最后一名成员离开 10 分钟后 Room 自毁（`Manager.SetIdleGrace` + `room.armIdleTimer`，计时经 mailbox 回流保持 Actor 串行；子进程插件随 Plugin.Close 退出）。云对齐：cloudillo 为上限 100 + 1h 逐出，我们取逐出思想、宽限缩短为 GM 工具场景；实例上限未做（单机 PoC 无压力） | runtime/container（已实现） |
| 3 | Feature 能力边界：Init 传全量 plugins map，注释承诺只给 Requires（P1 小改） | runtime/container/manager.go:103 |
| 4 | token 体系升级（file-scoped token / TTL / 一次性票据 / 80% 续期） | runtime/auth（cloudillo 03） |
| 5 | per-user 全局通知通道（bus 等价物） | 08 §3.5 已登记 |
| 6 | build-app-common.mjs 薄壳化插件前端构建 + manifest.ts→cloudillo.json 契约 + 版本戳缓存破坏 | web/（cloudillo esbuild-common 模式） |
| 7 | ydoc 长期运行 op log 无 compact（SetSnapshot 不截断） | examples/doc（cloudillo 07 compact_updates 语义） |
