# DEV-PLAN — 开发排期总览（2026-10-09）

> 汇总当前全部待办工作流并编排顺序。设计依据：`doc/DYNAMIC-PLUGINS-PLAN.md`、
> `doc/PLUGIN-CONSOLE-DESIGN.md`、`doc/COLLAB-DESIGN.md`、`roomillo.doc/diwan-reference/08`。
> 粗估单位 = agent 辅助下的人日；每批次有验收线，完成打勾回填本表状态。

## 0. 全景依赖图

```
批次0 入库地基（无依赖，立刻，~0.5d）
  ├─> 批次1 可观测+菜单（P4a / P7，无前置，~1.5d）
  ├─> 批次2 动态安装主线（P1→P2→P3→P4b/c + P5，~4d）
  ├─> 批次3 Upstream+身份源（P8 / P9，可并行，~2.5d）
  └─> 批次4 协作底座（C1→C2→C3→C4，~2.5d，可与 2/3 穿插）
批次5 diwan 主线收尾（D4→D5→D6，~3d，与 2/3 并行——主要在 diwansheets 仓）
批次6 原型 backend + SLG 移植（用户手动为主，穿插）
P6 签名/headless：持续后置（不排期）
```

排序原则：无前置且即刻有价值的最先（Console/菜单）；核心链路（动态安装）紧随；
可并行的独立流（Upstream/身份源、diwan）不串行等待；用户手动线不阻塞 agent 流。

## 1. 批次 0：入库地基（立刻，~0.5 天）

| 项 | 说明 |
|---|---|
| example_innerdb 仓 git init + 首提交 | 含未提交的 rt 持久化工作（SQLiteStore+水合）、聊天演示页、hub/timer 样例 |
| app 仓提交 | slg_hex_map 迁出（删除+引用更新）、`doc/` 四份文档（三设计+本计划）、gd_editor/slg_perf_catch README 引用更新、PLUGIN-GUIDE 链接修正 |
| gen_plugins.go 还原默认版 | 当前是开发装配版（含 diwansheets/innerdb/timer），提交前 `go run ./cmd/genregistry` |
| e2e/单测全绿确认 | `go test ./...` + 冒烟 |

**验收**：app 仓工作区只剩有意保留的修改；双端裸 build 通过。⚠ 需要用户发话提交。

## 2. 批次 1：可观测与菜单（~1.5 天，无前置）✅ 2026-10-09 完成

| 片 | 内容 | 验收 |
|---|---|---|
| P4a Console 总线+SSE ✅ | slog 多路 handler、ring buffer、`/api/console/stream\|sources`、goplugin stderr 接管、roomCtx Logger 注入字段、ConsoleView 基础版 | Console 实时看到：启动/装配、Room join-自毁、diwansheets 子进程 stderr、innerdb 引擎日志 |
| P7 侧边栏菜单管理 ✅ | 整理模式（拖拽排序/钉/改名）+ 置顶区 + 全部应用折叠 + localStorage 偏好（PLUGIN-CONSOLE-DESIGN §2.1） | 现有四入口排序/钉/折叠/改名全链路；损坏偏好自动重置 |

> 完成记录：`runtime/console`
> **2026-10-09 增补**：client-log 通道（`POST /api/console/client-log`，浏览器侧生命周期
> 日志进 Console，分级 + 来源 web/<source>，ConsoleView 来源过滤修复——建流传 sources
> 参数 + 客户端侧双保险）；shell 生命周期打点（登录/登出/沙盒打开关闭）；diwansheets
> Offline 徽标修复（useCollabFabric shim configured/joined=true——Room 面即协作后端，
> 徽标如实显示 Live；旧 false 是 D2 fabric 移植残留）。（ring/订阅/slog 接线/行切分，5 单测）；bootstrap 包裹 log + SSE
> 两端点（Last-Event-ID 补齐）；goplugin ClientConfig.Stderr+Logger 接管（来源 goplugin/<name>）；
> roomCtx.Logger 带 room=/plugin= 字段（来源提升 room/<id>）；ConsoleView/SideNav/App 接线。
> 浏览器实测：来源树 host/room/chat-1/room/d1、级别过滤、置顶/改名"数据底座"/折叠/重载持久化。
> 备注：goplugin 来源仅在子进程有 stderr 输出时出现（安静插件无行不注册——符合"出现过的来源"语义）。

## 3. 批次 2：动态安装主线（~4 天）✅ 后端+管理页精简版完成 2026-10-09（代码未提交）

顺序：P1 契约层 → P2 引擎层 → P3 安装面 → P4b 管理页 → P4c 安装向导 → P5 打包工具。
（细节见 DYNAMIC-PLUGINS-PLAN §8；P4 页面拆分见 PLUGIN-CONSOLE-DESIGN §8。
P1 含 **存量应用适配样例**（§13/D22：core sdk-free 两 main 经动态安装跑通；样例落 `examples/legacyapp`，工作区根，不在主干）——
这是"存量 go backend + vue/react 轻松融入"的机制验证。）

**完成记录**：
- P1 ✅ `sdk/manifest`（严格解析/三档 backend 校验/autogen id 小写）、`sdk/spi`（RegisterDynamic/
  Unregister/ExePath）、`sdk/dynamic` 通用 kit（插件侧 Server+写泵+Push；宿主侧 Stub/
  RemotePlugin/RemoteFeature）；`examples/legacyapp` 适配器样例（core sdk-free 两 main）
- P2 ✅ gate 即时查+backend:none 守卫；providerRouter/gate 去快照；goplugin ExePath+KillByName；
  container typeNames+ActiveByType；bootstrap Options{DynamicDir/EnableDynamicInstall/
  MaxUploadBytes/HostVersion}+overlay FS+启动扫描+管理路由五条（§3.12 封套）
  - 修复：spi 兜底工厂跳过 NewFeature=nil 配方（动态 F1+引擎 join panic）
- P3 ✅ `runtime/plugininstall`（草案 internal/ 因模块边界挪 runtime——已记 deviation）
- P4b/c ✅ 精简版 PluginManageView（分组列表/安装/卸载/更新/状态灯/活跃房间）
- P5 ◐ pluginpack 工具 ✓；GUIDE 路线 C 章节待写
- 遗留（下一批）：动态多插件 Recipe（Recipe.Plugins 列表化，F2+引擎组合，关联 #3）；
  管理页抽屉/拖拽向导 polish；e2e 卸载/更新回归

**2026-10-09 晚增补（diwan 同步渲染修正，用户实测驱动）**：
- 本地回显缺失：RoomGridSession.setCell 乐观应用后不派发事件 → 修为**异步派发 remoteOp**
  （同步派发在 React 提交前会重画旧数据——移植笔记已知坑）；对齐 diwan 原版：
  本地/远端 op 都走同一粒度事件路径（diwan grid.ts _emitLocalOp/_ingestGridOp 同款）。
- 整表重挂载废除：cell op 的 onRemote 从 loadDocument(mergeInto) 改为 **setData 合并
  celldata**（对齐 diwan 原版 onRemote cell 分支原样写法；D2 时期"setData 不重画"的
  观察与 diwan 原版行为矛盾——同版本 @fortune-sheet/react 1.0.4）。实测：WS 探针注入
  set_cell，打开中的编辑器经 setData 粒度渲染出 PROBE（自动化截图验证），不再整表刷新。
- 工具栏窄宽度闪烁：.fortune-toolbar 内容 1619px > 容器 745px 且 overflow visible——
  溢出画到画布上互殴；改 overflow-x auto（细滚动条）。
- 遗留观察：窄宽度下曾见网格双画布并排（自动化视口 1000px 时截图）——DOM 检查
  canvas=1，疑似 fortune-sheet 窄布局家族问题，待用户真实环境复现再查。
- 诊断工具沉淀：e2e/probe_setcell_test.go（向指定房间注入 set_cell 的探针，可复用）。

**2026-10-10 深夜增补（孤儿子进程根治，用户实测驱动）**：宿主强杀（taskkill //F）后
  per-Room 插件子进程大量孤儿（一次清出 14 个）——根因：Windows 无 Pdeathsig，
  go-plugin 未实现 Job Object，子进程回收只在宿主体面退出时跑。
  修复：`runtime/provider/goplugin/job_windows.go`——宿主启动时创建 **Job Object
  （KILL_ON_JOB_CLOSE）**，每个子进程 spawn 后按 ReattachConfig().Pid 加入；
  宿主以任何方式退出 → 内核回收全部子进程。
  实测：spawn 后强杀宿主 → 子进程被内核回收（修复前存活）。两个坑：
  ①x/sys 的 Basic 变体 SetInformationJobObject 报"参数错误"——用 **EXTENDED 变体**实测通过；
  ②强杀宿主前宽限期内的子进程存活属设计语义（Room 活着子进程活着）。
  非 Windows 桩：job_other.go（Pdeathsig 接入待做）。
**2026-10-10 增补（插件进程查看 V1，用户定调优先）**：详情端点
  GET /api/plugins/{type} 富化为观测元指标（info/processes/rooms/proxy/jobs_running
  ——数据全部来自宿主结构性信息，rtdb 内容与任务内容不展示）；goplugin ProcInfo
  （pid/uptime/restarts/exited，rebind 累计）；container room.typeName+memberN 原子
  成员计数+RoomSummaries(type)；proxy per-upstream 计数（Requests/Errors atomic）；
  管理页行内"详情"展开（进程/房间/反代/任务区块）+ rtdb 启用徽标 + 宿主任务计数徽标。
  语义：子进程实例按 Room 惰性拉起——无人打开时 processes 为空是正确状态。
  手风琴详情（2026-10-10 用户定调）：行内只留名字/状态/操作；元数据（type/displayName/
  pluginName/featureName/subprocess/backend/version/rooms/proxy/jobs）全部外置到
  **手风琴详情**（同时只开一个）；管理页改名 = manifest display_name 全局生效，
  与侧边栏本机标签（P7）分层。
  内存采样限制：~~GetProcessMemoryInfo 报 INSUFFICIENT_BUFFER~~ **已解决（2026-10-10）**：
  要求 cb ≥ sizeof(EX)=72（文档称 64 即可，实测拒绝）——EX 结构顺带拿 PRIVATE_USAGE
  （比 WorkingSet 更接近任务管理器口径）；CPU 时间曾因 Filetime.Nanoseconds() 减
  epoch 偏移输出负值，改裸值手算（metrics_windows.go 注释有完整记录）。
**2026-10-09 深夜增补（四插件全部子进程化，用户定调）**：
- kit 扩展：`channel.FrameNotify`（payload={members,env}，宿主解出后 ctx.Notify——
  C1 定向单播跨进程对应物，未知帧型旧宿主忽略前向兼容）+ `dynamic.Server.Notify/After`
  （子进程 Notify 走帧、After 用本地时钟）+ `dynamic.SubprocessRecipe(type, display)`
  （编译期装配与 plugininstall 共用同一构造）。
- 四插件（example_crud/gd_editor/slg_hex_map/slg_perf_catch）全部转**子进程形态**：
  backend 的 Plugin/Feature 换成 `Handler`（dynamic.Handler）+ `cmd/<type>-plugin` 壳 +
  init 注册子进程 Recipe（import 路径不变）；example_crud 的 hub 改 **Env 接口**
  （Notify+After——RoomContext 与 Server 结构性满足，两侧同一份库）。
- 实测：六 exe（make plugins）+ /api/apps 11 入口 + 9/9 Smoke 全绿——
  含 TestCrudSmoke 3.05s（hub 跨进程 NOTIFY 定向投递首次真跑）。
- 新坑记录：①taskkill //F 强杀宿主后 per-Room 插件子进程成孤儿并锁
  bin/plugins/<名>.exe（make plugins 报 being used by another process）——按插件
  exe 名清理（目录名去 -plugin）；②cmd/ 必须在 backend 模块内（backend/go.mod
  惯例下，模块外的 cmd 无主模块）。

**关键验收（实测）**：curl 安装 F1 无 manifest 包（autogen id 赤金哨站+前端 200）、
F1+innerdb（join set/get）、F2 legacy_app（join/add/changed 推送/value）全部 e2e 绿；
重复安装冲突拒绝；卸载成功/manifest-only 注册（ext_app）✓。

## 4. 批次 3：Upstream + 身份源（~2.5 天，可与批次 2 并行）✅ 完成 2026-10-09（代码未提交）

| 片 | 内容 | 验收 |
|---|---|---|
| P8 反代（D14-D18）✅ | `runtime/proxy`：httputil.ReverseProxy（strip-prefix / WS upgrade / SSE flush / 502 策略）→ 编译期 Upstream Recipe 先验证 → manifest-only 表单注册；§12 增补：permissions 展示与 identity 分级注入、F4 混合 proxyPrefixes、观测开关+健康视图 | 外部已有应用零改造挂入（SLG GM 台试挂）：入口出现、自身路由与 WS 正常、绕过宿主直连被拒；F4 join 正常且声明前缀反代 |
| P9 身份源（D20）✅ | `IdentitySource{Verify}` + LocalStatic + **LDAP 客户端**（bind 验证）+ 登录端点密码字段 | server 形态 LDAP 登录成功/失败；PC 自输入与现状一致（可选 LDAP）；未授权 identity 的注入头被剥离 |

**完成记录**：
- P8 ✅ `runtime/proxy`（ReverseProxy Rewrite：strip-prefix + X-Forwarded-Prefix/Proto +
  X-Roomillo-Identity 分级注入 + roomillo_session cookie 剥离；WS/SSE 透传；502 → Console
  ERROR）；bootstrap /apps 分流（upstream 先于静态，lookup 即时读 spi）；manifest-only 注册
  带 identity 分级（none|id|profile）
  - 实测坑修复：singleSuffix 拼 URL 丢开头斜杠（上游 400，经原始 TCP dumper 抓包定位）；
    未登录访问信任模式 upstream 返回 401（D16 fail-closed）
- P9 ✅ auth：IdentitySource{Verify} + LoginCred + 登录端点密码字段；`runtime/auth/ldap.go`
  （go-ldap v3 bind 模板式客户端，DN 转义，StartTLS/InsecureSkipVerify 可配；网络错误≠凭据错误）
  + cmd/server flags（-identity local|ldap -ldap-url -ldap-bind-dn -ldap-starttls -ldap-insecure）
- 落位说明：proxy 亦落 runtime 模块（同 plugininstall 理由）
- 遗留：LDAP 真实目录联测（需用户容器环境）；Console upstream/<type> 访问日志 debug 开关
  （D21）与管理页健康视图（属 P4 polish）；SLG GM 台真实挂入演练

## 5. 批次 4：协作底座（~2.5 天）✅ 完成 2026-10-10（C3/C4 为宿主级 v1，代码未提交）

顺序：C1 `RoomContext.Notify` ✅ → C2 hub ✅（落 `roomillo.plugin.example_crud`，独立仓：hub 库 + CRUD Feature + 无构建静态前端，e2e TestCrudSmoke 绿）→ C3 JobRunner（`runtime/jobs`：注册表+worker 池+Post 回流契约+取消+队列满拒绝，4 单测）→ C4 任务中心 JobsView + /api/jobs 三端点 + /api/ JSON 404 兜底（同批修复 desktop 管理面未接线）。
> 用户定调（2026-10-09）：CRUD 样例独立成 example 插件、legacyapp 撤出主干（移 `examples/legacyapp`，模块路径不变）——主干要干净，无关内容都在仓外。

**关键验收（实测）**：CRUD 样例双连接 watch 同一 URI 删改只推订阅者；页面在场名单实时（view/edit）；
**C3**：runtime/jobs 4 单测绿（提交/取消/完成回调 Post/并发不丢）；/api/jobs 三端点 +
demo 任务 running→progress→cancel→done 全链路 curl+浏览器验证；JobRunner 为宿主级原语——
子进程插件的演示任务用插件本地注册表+NOTIFY 推送（example_crud 模式样板，后续插件照抄）。
**C4**：任务完成事件入 Console（host 来源）；来源树 jobs 分支随 ConsoleView 动态来源演进。

## 6. 批次 5：diwan 主线收尾（~3 天，穿插，主要在 diwansheets 仓）

| 项 | 说明 |
|---|---|
| D4 XLSX 两端 I/O ✅ 2026-10-28 | 服务端 excelize 保真路径落地（diwan sheets_export 逐字移植 → diwansheets backend/xlsxio）+ Vulos Charts 隐藏表回环，API 面 0x0010/0x0011（proto 告警字段替代 HTTP 头，导入解析不落库经 Room 写路径——08 §7 已登记）；gRPC 帧上限两端 4→16MiB；e2e TestXlsxApiSmoke 绿。客户端 SheetJS 轻路径为 D2 既有移植，原样保留（双路径分工照抄 diwan） |
| D5 protected ranges ✅ 2026-10-29 | 服务端 fail-closed 执法落地：RoomContext.IdentityOf/Owner（可信身份 + 首进者属主）、core 写方法内双检（cell 矩形 + 定义存活，diwan 字段集对齐）、流协议透传 requester/owner、拒绝=1003；e2e TestProtectedRangeSmoke 双身份全语义绿（偏离 5 条登记 diwan 08 §7） |
| D6 Room 持久化 ✅ 2026-10-31 | diwansheets core 写穿+水合落地（innerdb 机制移植：SQLite WAL 多实例、LWW 下推 SQL、墓碑水合、写穿失败拒写 fail-closed；DIWANSHEETS_DB 契约）；空闲回收 2026-10-07 已落地。浏览器重启恢复硬验收 + 单测 6 件绿。通用 types 层 Persistable 契约留待第三次需求再抽象（08 §7 登记） |

与批次 2/3 并行的冲突面小（不同仓）；宿主侧校验点若与 P2 引擎层改动相遇，以 rebase 顺序解决。

## 7. 批次 6：原型 backend + SLG 移植（用户手动为主，穿插）

| 项 | 路径 | agent 支援点 |
|---|---|---|
| slg_hex_map backend | BACKEND-PLAN 已有方案（Room Actor/Feeder/ctype），用户手动填业务 op | hub/innerdb 接线、Notify 原语、瓦片静态路由 |
| slg_perf_catch TPS 调度器 | HTTP 契约已定稿（README） | 用 timer 姿势（ctx.After 自续期）即可，**不依赖 C3** |
| gd_editor backend | Python 沙盒执行 = 长任务 | **建议等 C3**（JobRunner cast/reply 正好承载脚本执行） |
| SLG 移植 S1→S2→S3 | 用户手动（PORTING-NOTES 是指南） | 按需咨询；S2 可借 F4 混合形态先挂壳 |

**2026-10-10 晚增补（观测收尾 + 握手修复 + 流式统一 + 系统视图；代码未提交等发话）**：
- **V1 进程观测完整落地**：/api/plugins 列表混入 procs（pid/内存/CPU/uptime/重启/exited）
  + port（upstream URL 解析）——行内直读免 N+1；前端指标行 + 10s 可见性轮询 + 内置区
  状态点接 statusOf；Win32 双坑（psapi EX 72B、Filetime 裸值）记档 metrics_windows.go。
- **iframe 握手三 bug（非必现"插件加载不出来"根因）**：AppFrame init 串台（querySelector
  第一个 iframe）→ 只发自身 frameEl；ready 无来源校验 → contentWindow 比对+ERROR 留痕；
  15s 超时定时器从未设置 → 恢复。example_crud 前端（无构建）**从未实现握手**（WS 正常
  join 但不发 hello/ready）→ index.html 补内联握手。
- **全链路诊断通道**：shell-client 导出 shellDiag（app 侧 POST client-log，source=app/<type>）；
  AppFrame clog（frame/<type>）；slg ws.ts join 链打点参考实现；gate.go 错误路径全部落日志
  （401/首帧非 join/unknown type/GetOrCreate/读循环退出/mailbox full）。
- **Console 流 SSE→WS（用户定调：流式统一 WS 家族）**：/api/console/ws（subscribe 帧 +
  ring 回放 + keepalive + 慢消费断开）；前端手动重连 + lastEventId 增量；desktop 直连回环
  + ticket 与 gate 同型；PLUGIN-CONSOLE-DESIGN §4.4/端点表/决策#1 已带日期修订。
- **系统视图（📡 系统）**：/api/system（运行时元数据 + 反代规则/计数）；SystemView 双形态
  = 防火墙式规则表 / 从活注册表生成 nginx conf 预览（strip-prefix 与宿主语义一致，身份头
  占位标注未决项 #1）。
- **UTF-8 fail-closed 补漏**：RegisterForm 与 zip validate 对 type/display_name 校验
  （GBK 控制台 curl 实测把乱码写进 manifest——rename 有校验，install 路径漏了）。
- **未决项 #1 设计草案**：app/doc/FILE-TOKEN-DESIGN.md（三入口威胁模型 + cloudillo 对照 +
  scope 白名单 fail-closed + per-plugin secret vs JWKS 决策点 + T1-T4 分阶段）——待评审。

**2026-10-10 深夜增补（未决项 #1 T1-T4 落地，e2e 全绿；代码未提交等发话）**：
- **T1**：`runtime/auth/token.go`——HS256 六 claims（golang-jwt/jwt/v5，入 runtime 子模块）；
  scope 白名单 fail-closed（app:<type>:<grade> / room:<roomId>:<grade> / host:console 三族）；
  两阶段选密钥验签（未验签读 scope→app 域用 per-plugin 密钥、其余宿主密钥→验签）；
  EnsurePluginSecret 生成+落盘 installed/<type>/shared_secret（0600，upstreamLookup 首遇分发）。
- **T2**：proxy 注入 `X-Roomillo-Token`（300s + 80%=240s 缓存重铸），明头 X-Roomillo-Identity/User
  **删除**（一步到位，用户拍板）；演示验签上游 build/demo-upstream.py——穿代理 verified=true
  identity=dzq scope=app:demo_upstream:id，裸访问 verified=false。
- **T3**：gate 三路凭证（cookie/全会话 ticket/scoped token）+ fail-closed（scope 只放 room 族、
  join roomId 必须匹配——token 只开被铸的那扇门）；WSMember.Identity + RoomSummary.Names
  上管理页详情。gate_token_test e2e：对房 ack/错房拒/console 族升级 401/Names=[bob]。
- **T4**：`GET /api/access-token?scope=`（会话铸 scoped，白名单外 400）；ws-config `?scope=`
  scoped ticket（server 形态不发票不变）；console/ws scope 必须 host:console（401 拒其它）；
  前端接线：slg ws.ts `?scope=room:<ROOM_ID>`、ConsoleView `?scope=host:console`、
  PluginManageView 显示 Names。
- **坑**：app/go.mod 的 `replace roomillo/runtime => ./runtime` + runtime/go.mod 是**已提交的
  per-dir 模块架构**（误删过一次）——runtime 包的测试/构建须在 runtime/ 内 GOWORK=off 跑
  （go.work use 不含 runtime）；jwt 依赖进 runtime/go.mod 而非 app/go.mod。

**2026-10-10 深夜增补 2（D8 翻转）**：server 形态动态安装**默认开**（`-dynamic` 旗标默认 true，
`-dynamic=false` 显式关闭=管理面整个不注册）——用户定调"默认是动态的，可以关闭动态"，翻转原
D8 的 server 默认关；RCE 面转由会话鉴权 + 待落地的 admin 组门槛（§14）承接。三态实测：无旗标
装配 2 动态 / 关闭态 /api/plugins 404 兜底 / 恢复默认正常。§14 的 server 管理面 admin 组门槛
优先级随之提升（多人 server 部署前置）。

**2026-10-12 增补（D23 拷包即装 + 内置精简，e2e 全绿；代码未提交等发话）**：
- **DropWatcher**（runtime/plugininstall/drop.go）：origin/（exe 同级 bin/origin）+ exe 同级
  散包，5s 轮询 + 稳定性双采样；**多格式解包** unpack（InstallArchive 通用管线：zip/tar/
  tar.gz/tgz/rar——rar 用 nwaples/rardecode/v2 入 runtime 子模块）；处置=成功/已装归档
  origin/installed/、失败 origin/failed/，事件进 Console（source=origin/<包名>）。
- **ErrExists 哨兵归一**：checkTypeConflict 两处 + os.Stat 分支 + spi.RegisterDynamic 的
  "冲突注册者"错误全部归一；Scan 对 ErrExists 改 INFO 跳过不隔离（重叠≠坏包——gen-all
  编译集成与已装动态目录同 Type 的实测踩坑，曾把 6 包全隔离）。
- **内置精简**：plugins.lock 默认态 = ui-template + innerdb/timer（系统级：UI 契约 + 内置
  引擎）；6 subprocess 插件转动态（build/packages.py：exe 编译 + manifest 生成 + www 收
  webassets + zip → bin/origin/）；Makefile 增 packages/gen-all（DEV_PLUGINS 单行——续行
  TAB 会拆散 -plugins 参数）；smoke 前置 kill（曾因旧实例占用 8090，gen-all server Fatal
  前 Scan 与 dev server 并发写 installed/）。
- **形态矩阵实测**：精简默认 3 内置+8 动态=11 入口；gen-all 9 内置+重叠目录跳过；重复拷包
  跳过归档；tar.gz 正向解包验证；`-dynamic=false` 关闭=管理面不注册。

## 8. 持续后置项（不排期）

P6 签名/headless；真第三方 sandbox+scoped token（未决项 #1）；per-user 全局通知总线
（#5，范围已收窄）；子域名方案（server 可选）；服务端菜单偏好同步；ydoc compact（#7）。

## 9. 横切纪律（贯穿所有批次）

1. gen_plugins.go 提交默认版；lock 变更随评审。
2. 起服前 `taskkill //F //IM roomillo-server.exe`（8090 坑）。
3. 每片验收链沿用：build → probe → 起服 → /api/apps → e2e/浏览器 → 还原 gen。
4. 一切设计偏离回填 cloudillo-reference/08 §7 与 ARCHITECTURE 决策表。
5. 不上云规则适用（SLG 相关代码不外发）。
6. 每批次完成：本表打勾 + 相关 PLAN 文档状态回填 + 记忆更新。

## 10. v3 一进程多 Room 批次记录（2026-11-07 夜，PLAN-SHARED-PROCESS.md 执行）

- **执行**：ZCode（用户睡前委托，晨验收）。五阶段全部完成：sdk 协议/kit → goplugin 共享进程 → 11 插件适配 → slg_hex_map Ergo 节点状态机 → 文档登记（ARCHITECTURE #9 反转+#15、08-mapping §7×2、PLUGIN-GUIDE 坑 11、DYNAMIC-PLUGINS-PLAN #5、DATA-OPS/ERGO-STAT-LINK）。
- **验收**：sdk 单测 3 绿（隔离/After 自停/SHUTDOWN→Stop）；P0 防线 e2e 五项全绿（同 pid / 不串房 / detach 存活 / rebind 代际 38780→31044 单进程 / diwan overlay 隔离）；全量 e2e 17/17 绿。
- **坑（新增）**：①lock=3 后 `make plugins` 对业务 exe 是 no-op——开发期 exe 手动 `go build -C <cmd目录> -o bin/plugins/<name>.exe .`（11 条命令）；②installed/legacy_app 孤儿 v2 样例 exe 在 v3 宿主握手 fail-loud（源码已不在工作区）→ 已退役至 `installed_retired/legacy_app-v2/`，TestLegacyAppSmoke 改为未装配即 Skip；③e2e 查进程：`/api/plugins/<type>` 详情字段是 **processes**（列表页才是 procs）；④diwansheets 旧表数据迁移至 `room='legacy'` 命名空间（找回：UPDATE cells_r/overlays_r SET room='<目标房间>' WHERE room='legacy'）。
- **未提交**：全部改动待用户审后自提（lock/gen 当前为开发全量态 gen-all——发行前 `make gen` 还原 3 条默认）。

### 10.1 GB-1 Linux 部署补丁（2026-11-07 深夜追加）

用户提出 Linux 服务器部署——审计出 5 处 Windows 写死并修复：
1. `goplugin.launchLocked` 的 `name+".exe"` → `resolveExe`（GOOS 后缀 + 双名回退：平台惯例名优先，另一名兜底）。
2. 孤儿防护：Linux 加 `proc_attr_linux.go`（`SysProcAttr{Pdeathsig: SIGKILL}`，内核级父死子灭，等价 Windows Job Object）；windows/其他平台走原机制/no-op。`job_other.go` 顺手清了死 import。
3. Makefile/build.sh：`EXE_EXT` 按 `go env GOOS`（plugins 产物 + server 产物名）。
4. `build/packages.py`：manifest `entrypoints` 按 GOOS 写（原只写 windows——动态包跨平台需各平台分别打）。
5. e2e `shared_process_test` rebind 门非 windows 跳过（taskkill 是 Windows 语法）。

**已留口子（无需改）**：动态安装 manifest 本就多 OS（`sdk/manifest.GoosEntry(runtime.GOOS)`）；metrics/hidewindow 有 `_other.go`；desktop（wails）本就是 Windows 形态。
**验证**：Windows 全量 e2e 绿；`GOOS=linux go build ./...` + server 交叉编译通过。**Linux 真机验收待用户**（部署要点：插件二进制无后缀或 .exe 均可（双名回退）；SLG 类插件的数据目录 env 需按 Linux 路径设；epmd 探测按 node 地址走）。

### 10.2 unity_demo：Unity 即前端单层插件模板（2026-11-08）

sdk.unity（传输层 jslib 逐字移植自 MultiplayerDemo）的首个真实消费者批——**Unity WebGL 构建 + sdk.unity 直连 gate、join Room、ping 往返**：
1. 形态定调（08 §7 2026-11-08 三条）：**Unity 即前端单层**——TS 页零 WS（只 shell 握手+loader），房间连接 = Unity jslib 唯一一条（每实例 1 条与 TS 插件等量）；拒绝"TS 桥 + Unity 双连接"混合形态。NeuralSnake 保持不动（仅证 WebGL 同文档直嵌可行）。
2. sdk.unity +`ConnectWithUrlAndJoinAsync(wsUrl,room,type)`：宿主代铸凭证注入（server=cookie 同源自达 / desktop=?ticket=），Unity 侧零 HTTP 登录；登录版收敛同一私有核。
3. 新仓 roomillo.plugin.unity_demo：backend=ping Room（30 行，v3）+ frontend=vanilla TS 最小页（无 Vue）+ unity/=Unity 工程（RoomilloNetClient 照 MultiplayerDemo 逻辑移植 + OnGUI HUD + UnityDemoBridge.jslib + 编辑器自举菜单 Roomillo/Setup——零手写 YAML）。
4. **Tools~/ConsoleSmoke 原生冒烟 PASS**（无 Unity）：net8 console 直引 Runtime 源码，login→join→ping 对账真实 gate，登录版+直连版双入口（by:c2/c3 同房双成员平权顺带实证）；坑=忘调 Pump() 应答全饿死（主线程泵契约实证）。
5. 装配：plugins.lock +1 → gen → unity_demo.exe/server 编译过；前端 vite build 落 webassets/dist/apps/unity_demo。
**未完**：Unity WebGL 构建由用户手工跑（清单见插件仓 README §构建清单）→ 回拷产物 → server 重编 → shell 内 e2e（net:joined + ping 往返 + 双窗口）。**另**：22:55 起 8090 出现 ~2 分钟周期的自动重启 server（父进程即死的 roomillo-server.exe，来源不明，疑似用户侧看门狗）——验收时留意。
