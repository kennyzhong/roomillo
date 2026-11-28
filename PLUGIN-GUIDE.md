# PLUGIN-GUIDE — 插件接入与集成指南（2026-10-02，以 diwansheets 实测为蓝本）

> 本篇是**操作手册**：怎么写一个插件、怎么把它装配进主干、运行时链路是什么、坑在哪。
> 结构规范以 `ARCHITECTURE.md` 为唯一真相；wire 契约以 `roomillo.doc/cloudillo-reference/` 为准绳；
> diwan 移植专项见 `roomillo.doc/diwan-reference/08`。**移植现成应用（React/Vue）的实战笔记与坑清单见 `doc/PORTING-NOTES.md`**（含 Envelope ctype 编码声明）。与本文冲突时以 ARCHITECTURE.md 为准并回改本文。

---

## 1. 心智模型：装配制（入口为什么会出现/消失）

插件的**可见性由装配决定，不由代码存在决定**：

```
plugins.lock（或 -plugins 参数）
   → cmd/genregistry 生成 internal/registry/gen_plugins.go（blank import 清单）
      → 编译期把注册包编进 server/desktop 二进制
         → 插件包 init() 执行 spi.Register(Recipe{...})
            → /api/apps 列出 + /ws join type=... 可达（shell 侧入口自动出现）
```

- **没装配的插件 = 不存在**：代码在仓里、exe 在 bin/plugins 里，但 genregistry 清单里没有 → `/api/apps` 不列、join 报 `ErrCodeUnknownType`。这就是"入口消失"的原因——不是丢了，是上次装配没带它。
- 三种装配输入（优先级从高到低）：`genregistry -plugins a,b,c` > `plugins.lock`（# 注释、每行一个 import 路径）> 默认仅 ui-template。
- **提交默认版保裸 build**：lock 里只放仓内可解析的插件；需要外部 module（独立插件仓、examples）的装配属开发期，用 `-plugins` + go.work。
- Type 全局唯一：重复 `spi.Register` 同 Type **构建期 panic**（`make probe` 提前暴露）。

## 2. 插件形态（选型）

| 形态 | 判据 | Recipe 字段 |
|---|---|---|
| 进程内（Local） | 轻量、无隔离需求 | 默认（`Subprocess:false`） |
| 子进程（goplugin） | 崩溃隔离、自带重依赖（如 excelize）；**每类型一个共享子进程、多 Room 承载**（v3：每流一个 Handler 实例，隔离由 HandlerFactory 结构保证） | `Subprocess:true` + `Handshake` + `NewRPCStub` + `NewRemote` |
| 远端（Upstream） | 插件=别团队远端服务 | `Upstream` 非空（internal/proxy 留位，未落地） |

子进程传输 = **单条 gRPC 常驻双向流**（`sdk/proto/plugin.proto`，Phase D 已落地）。
并发契约：**流给有序（宿主 mailbox 串行→流内有序），单消费者给互斥（插件 recv loop 内联处理）**——
插件数据状态不需要 mutex；三条纪律见 plugin.proto 头注释，违反任何一条锁就得回来。

## 3. 子进程插件最小文件集（以 roomillo.plugin.diwansheets 为实例）

> ⚠ 本节以 diwansheets 为例展示**历史自研 go-plugin 通道**（每仓 200-320 行 `rpc.go` 重复样板，
> 握手 cookie 与 sdk/dynamic 分叉）。**该通道已于 2026-11-23 统一迁移到 sdk/dynamic 通用件**
> （sheets / diwansheets / examples/sheets 三仓全迁），标准做法 = `dynamic.NewServerFactory` +
> `HandlerFactory` + `Lifecycle` + `Serve`。**新写插件照 [PLUGIN-AUTHOR-GUIDE.md §3](PLUGIN-AUTHOR-GUIDE.md) 的
> dynamic 模板**；本节保留作自研通道的历史参考与排障对照。

```
<插件仓>/
├── go.mod                        # module roomillo/plugin/<name>；require github.com/kennyzhong/roomillo-sdk（开发期 go.work replace 指本地）
├── proto/<name>.proto            # 插件自有消息（proto 归插件，宿主零感知）；Op/Resp 用 oneof 分发
├── <name>/
│   ├── core.go                   # 数据逻辑唯一实现 + Core 接口 + 进程内 Plugin 包装
│   ├── rpc.go                    # 通道契约（两边共用）：Handshake(v2) + opHandler(recv loop) +
│   │                             #   ChannelPlugin(GRPCPlugin + NetRPCUnsupportedPlugin) + StreamClient(宿主 Core 代理)
│   └── remote.go                 # NewRemote：Dispense 泛化客户端 → 会话 + INIT 握手 + rebind 重试
├── feature/feature.go            # Feature：Envelope op 编排（宿主数据面）+ init() 里 spi.Register(Recipe)
├── cmd/<name>-plugin/main.go     # 子进程 main：plugin.Serve{Plugins:{"<name>": GRPCPlugin}, GRPCServer: DefaultGRPCServer}
└── frontend/                     # React18+TS strict（或 Vue3）；vite base:'/apps/<type>/' + shell-client
```

宿主侧**只有 Recipe**（注册表驱动）：goplugin 不认识任何具体插件；Feature 依赖 `Core` 接口，
进程内实现与子进程代理可互换——这就是"宿主对插件零感知"。

## 4. 运行时集成链路

```
浏览器 shell（Vue3，/）
  └─ AppFrame: iframe /apps/<type>/  ←  postMessage 握手 init{props:{theme,identity}} ⇄ ready
       └─ 子应用 connectShell() 取 identity
            ├─ fetch /api/ws-config（desktop 模式换 wsBase+ticket；server 模式直连同源）
            └─ WebSocket /ws（cookie 随行 = 升级前鉴权）
                 └─ 首帧 {"feature":"container","op":"join","payload":{room,type}}
                      → gate 校验 → RoomManager.GetOrCreate(room,type)
                         → Provider.Instantiate（v3：附着该类型的共享子进程（refcount++，首 Room 拉起）；
                           每 Room 一条流，INIT 带 room id，子进程侧 HandlerFactory 建本房间 Handler 实例）
                         → Feature.Init（Requires 注入校验）→ mailbox actor 启动
                      → 之后 Envelope{feature:<FeatureName>, op, reqId} 逐帧进出
                         ├─ 请求→Feature.Handle（Actor 循环内，串行）→ reply(reqId) 或 errCode
                         └─ Broadcast(FlagPush) 扇发给房间其他成员
```

- 身份：Room 面暂为 iframe props 回填进 payload（如 `by` 字段）；D1b 的 API 面由主干服务端注入 `X-Roomillo-Identity`。
- 数据面分工：实时 op → Room 面（/ws Envelope JSON）；一次性大载荷（导入/导出/大快照）→ 插件 API 面
  `POST /api/plugin/<type>/<id>`，载荷 `[2字节 type（大端）][protobuf]`（app/ARCHITECTURE.md §4.5，D1b 落地）。

## 5. 落地步骤 checklist（全部实测过的命令）

### 5.0 落点选择
- **路线 A（推荐起步）**：`app/plugins/<name>/`（自包含 backend+frontend+go.mod）——npm workspace 直接收编前端。
- **路线 B（完全脱离主干）**：独立仓 `roomillo.plugin.<name>/`（本文实例）——npm workspace 收编不了外部目录
  （npm 根钉死在仓库根，ARCHITECTURE.md 决策 #12），前端独立 `npm install`，产物跨仓直写主干 webassets。

### 5.1 Go 侧
```bash
# proto 生成（sdk 侧 + 插件侧同款）
protoc -I proto --go_out=. --go_opt=module=<module路径> proto/<name>.proto

# 独立仓：主干收编（make work 只扫 ./plugins，外部仓手动）
cd app && go work init   # 首次
go work use ../roomillo.plugin.<name>          # 外部仓
go work use ./examples/<n>                     # 仓内独立 module 同理
```

### 5.2 前端（独立仓形态）
```bash
cd frontend && npm install && npm run build
# vite: base:'/apps/<type>/'；outDir:'../../app/internal/webassets/dist/apps/<type>'（emptyOutDir:true）
# shell-client: "@roomillo/shell-client": "file:../../app/web/libs/shell-client"
#   （lib 的 package.json 必须有 "exports" 字段——rollup 对纯 "main": *.ts 不解析）
```

### 5.3 装配与验证（一条链跑通）
```bash
cd app
go run ./cmd/genregistry -plugins "roomillo/plugins/ui-template/backend,roomillo/plugin/<name>/feature"
go run ./cmd/registry-probe > build/recipes.json   # Type 冲突在此 panic = 构建失败
go build -o bin/roomillo-server.exe ./cmd/server
go build -C ../roomillo.plugin.<name>/cmd/<name>-plugin -o "E:/.../app/bin/plugins/<name>.exe" .
./bin/roomillo-server.exe
curl http://127.0.0.1:8090/api/apps                # 出现 <type> 即装配成功
# 浏览器：登录 → 主页出现入口 → 打开 → 状态栏显示握手/join/快照链路
```

### 5.4 e2e 冒烟（照 e2e/sheets_smoke_test.go 抄）
登录 → dialWS（带 cookie）→ join type=<name> → 一个 op 往返断言零 errCode。
服务器未起自动 Skip；改了 gen 记得 `go test -count=1`（Go 会缓存 Skip 结果）。

## 6. 构建流水线（make build = frontend + gen + probe + plugins + server + desktop）

- `make gen` 用 lock；`make gen PLUGINS=a,b` 临时覆盖。
- `make plugins` 按 lock 的 exe= 项编译子进程 exe → bin/plugins/（2026-10-02 已修 -C/-o 相对路径 bug：输出改 abspath）。
- `make probe` 输出 build/recipes.json——**多团队 Type 冲突的构建期闸门**。
- 提交纪律：gen_plugins.go 提交默认版（仅 ui-template）；装配清单的变更随需求评审进 lock。

## 7. 常见坑（本次 D1 实测）

1. **go-plugin v1.8.0 没有 GRPCPlugins 配置**：协议由"插件类型实现 GRPCPlugin + ServeConfig.GRPCServer 非空"自动选 gRPC；插件必须嵌入 `plugin.NetRPCUnsupportedPlugin` 才能同时满足 Plugin map 值类型。
2. **Handshake ProtocolVersion 变协议必须升版本**（1→2），旧 exe 与新宿主握手期响亮失配，不会静默错行。
3. **make work 只扫 ./plugins**：examples/* 和外部独立仓要手动 `go work use`，否则 trunk 编译报 "not in std"。
4. **`go build -C dir -o 相对路径` 的 -o 相对 -C 后的目录**——跨目录输出一律用绝对路径。
5. **genregistry 生成物是提交物**：改装配后如果不想进提交，记得还原默认版（`go run ./cmd/genregistry`）。
6. **npm workspace 收编不了仓库根之外的目录**（决策 #12）：独立仓前端必须独立 install；file: 依赖目标必须存在 `exports` 字段（纯 `main: *.ts` rollup 解析失败）。
7. **e2e 结果缓存**：Go test 会缓存 SKIP/PASS，改装配后用 `-count=1`。
8. **8090 被旧进程占用**会连上老二进制（cookie 名都不对），重启前 `taskkill //F //IM roomillo-server.exe`。
9. fortune-sheet 空表名称框显示 `A1:NaN`——装饰性怪癖（PoC 期已知），数据模型落地时处理。
10. 子进程日志必须走 **stderr**（stdout 是 go-plugin 握手通道）。
11. **v3 一进程多 Room（2026-11-07）**：子进程侧 Handler 必须经 HandlerFactory 每 Room 建实例（跨房状态不可表达=结构防线）；Room 级推送用工厂注入的 RoomPusher（定向本房间流、After 流关闭自停），进程级服务扇出才用 Server.Push；per-Room 存档窗口 = RoomCloser.CloseRoom()（流关闭时调用）；协议升 ProtocolVersion（当前 v3）必须宿主与插件 exe 同步重编，否则握手期响亮失配；生命周期 Lifecycle(Init/Start/Stop) 由 Serve 自动编排，配置经 ROOMILLO_PLUGIN_CONFIG 注入。

## 8. 插件 API 面（D1b 已落地 2026-10-03；首个插件级落地 = gd_editor 2026-10-24）

`POST /api/plugin/{type}/{id}`：cookie 鉴权 → 按 type 定位（GetOrCreate）Room 的插件实例 →
`[2字节 type（大端）][protobuf]` 请求体经 gRPC 流透传到插件内部 ApiRouter → 应答体原样返回
（HTTP 状态 = 插件回帧 err_code，0=200）。契约全文：app/ARCHITECTURE.md §4.5（含 gd_editor 实施回填）。

**标准样板（2026-10-24 gd_editor 定型，新插件照抄）**——`roomillo.plugin.gd_editor`：

1. **proto 归插件仓**：`proto/gdeditor.proto`（type 对照表 + err_code 表写文件头 = 唯一注册处）。
2. **双端生成**：`scripts/gen-proto.sh` 一条命令——Go `protoc-gen-go`（PATH 须有）+
   TS `@bufbuild/protoc-gen-es`（devDep；Windows 必须 `--plugin=` 指向 `.cmd` 包装器）。
3. **后端 router**：`backend/internal/api/router.go`——剥 2 字节 type → switch 分发；
   统一错误帧 `0x0000 ApiError` 且 err_code→HTTP 换算（400/404/409/413/500，宿主直接拿回帧
   err_code 当 HTTP 状态）。
4. **前端 frame.ts**：`frontend/src/api/frame.ts`（帧编解码 + callApi）+ `gdeditor.ts`
   （各 op 具名函数 + pb→本地类型映射）。
5. **异步结果回流**：长任务（如沙盒检查）goroutine 跑 → `dynamic.Server.Push`（BROADCAST，
   Room 面 Envelope JSON）推完成事件，前端 API 轮询兜底；结果槽位小 mutex = recv loop
   唯一访问者契约的已登记例外（见 handlers.go 头注释）。
6. **子进程数据目录**：宿主 INIT 帧不传路径——插件自定 `exe 同级 data/<roomID>/`
   （env 覆盖：gd_editor 用 `GDEDITOR_DATA`/`GDEDITOR_PYTHON`）。
