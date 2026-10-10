# PLUGIN-CONSOLE-DESIGN — 插件管理页与 Console 交互设计（2026-10-08）

> **本文档是什么**：插件体系的三块用户交互设计——插件管理页（安装/卸载/更新怎么操作）、
> Console（Jenkins 式运行时日志视图）、侧边栏菜单管理（顺序/折叠/置顶/改名）。
> 是 [DYNAMIC-PLUGINS-PLAN.md](DYNAMIC-PLUGINS-PLAN.md)
> 的 UX 配套：其 §6 管理面 API 与 P4 管理页切片在此展开，P4 拆细为 P4a–P4d（见 §8）。
> 结构规范以 ARCHITECTURE.md 为唯一真相；交互落点 = web/shell（宿主功能，非插件）。

---

## 1. 定位与范围

两件事，一个信息架构：

1. **动态插件管理页**：动态插件"看得见"的地方——列表、安装、卸载、更新、详情。
   对应 DYNAMIC-PLUGINS-PLAN §6 的五条管理 API。
2. **Console**：宿主运行时的实时日志流，Jenkins console 的对应物——**安装任务是它的
   "构建"，插件进程是它的"节点"，宿主事件是它的"系统日志"**。管理页的安装进度、
   插件的运行日志、子进程崩溃 rebind，全部在同一视图查看。

**范围外**：Room 内业务数据（那是各插件自己的前端的事）；文档列表/file-meta（另立专项）；
落盘日志与日志检索引擎（PoC 用内存 ring buffer，§5.4）。

**关键解耦**：Console 的日志总线**不依赖动态安装**——宿主 slog + 子进程 stderr + 进程内
插件 `ctx.Logger()` 三路汇流即可独立落地（P4c 可先行，现在就有价值：能看 diwansheets
子进程日志与 Room 创建/自毁事件）。

## 2. 信息架构与路由

shell 现状：无 vue-router，App.vue 用 `current` 状态切视图（LoginView/HomeView/AppHost）。
管理页与 Console 是**宿主功能**（同"外观"分组的地位），不进 `/api/apps`、不做成插件：

```
SideNav
├── 🏠 主页                     # 现状
├── 应用（/api/apps 列表）       # 现状：卡片 = 各插件入口
├── ★ 插件                      # 新增分组（宿主功能）
│   ├── 插件管理   → current='__plugins'   # 管理页（列表+安装+详情）
│   └── Console    → current='__console'   # 运行时日志
└── 外观 / 登出                  # 现状
```

- 管理页仅当会话有效时可见；`EnableDynamicInstall=false`（server 默认）时列表照常
  展示（builtin 只读），安装/卸载入口置灰 + 顶部说明条（见 §3.6）。
- AppFrame（iframe 插件页）不变；管理页/Console 是 shell 内的一等视图。
- 纯前端插件（backend=none，DYNAMIC-PLUGINS-PLAN D11）在侧边栏与主页和普通应用
  无异——它没有 Room 数据面，但入口、卡片、iframe 打开全部照常。

### 2.1 侧边栏菜单管理（顺序 / 折叠 / 置顶 / 改名）

**背景**：入口数量会持续增长（已有 4 个 + 动态插件）。用户定调四个能力：**顺序、折叠、
置顶、名字可改**。设计原则：零学习成本的两态模型——平时零干扰，"整理"模式里一次做完。

```
平时（SideNav）                    整理模式（点击"整理菜单"）
┌──────────────────┐              ┌──────────────────┐
│ 🏠 主页           │              │ ✓ 完成整理        │
│                  │              │                  │
│ ▾ 📌 置顶 (2)     │              │ ▾ 📌 置顶 (2)     │
│    表格（diwan）   │              │   ⠿ 表格（diwan） 📌│
│    SLG 六边形地图  │              │   ⠿ SLG 六边形地图 │
│                  │              │                  │
│ ▾ 全部应用 (4)    │              │ ▸ 📁 全部应用 (4)  │ ← 折叠
│    内置数据库样例  │              │    ─────（已折叠） │
│    模板应用        │              │                  │
│    定时器样例      │              │ ⠿ 未分组应用拖拽   │
│    未命名应用 7f3a │              │   排序 / 📌 / ✏改名│
│                  │              │   （拖到置顶区即钉住）│
│ [ 整理菜单 ]      │              │                  │
│ 外观 · gm · 登出  │              │                  │
└──────────────────┘              └──────────────────┘
```

- **两个区**：`置顶`（钉住的应用，常驻最上、区内可排序）+ `全部应用`（区内可拖拽
  排序，**区头可整体折叠**，折叠状态被记住）。全部应用折叠时置顶区仍在——这就是
  "菜单过多"的主解法：把常用的钉上去，其余折起来。
- **编辑模式**：`[整理菜单]` 进入（拖拽手柄 ⠿、📌钉/取消钉、✏行内改名），`✓ 完成`
  退出并保存。不进编辑模式时侧边栏行为与现状完全一致（零干扰）。
- **改名是本机偏好**：✏ 改的是侧边栏显示标签（label 覆盖层），不改 manifest 的
  display_name——那是全局标准名（安装向导里改）。两处改名语义分开（见决策 #9）。
- **新应用**：安装后追加到"全部应用"末尾，不自动置顶；置顶数建议上限 8（超出提示，
  不强制）。
- **偏好存储**：`localStorage["roomillo.nav.v1"]` = `{order:[], pinned:[], collapsed:{},
  labels:{}}`；容错：未知 type 丢弃、新 type 追加、损坏即重置。多用户 server 的
  per-user 服务端同步后置（届时对齐 cloudillo settings 代理模式）。
- 纯前端/headless/子进程插件在菜单里无差别（状态语义是管理页的事，菜单只管入口）。

## 3. 插件管理页（/plugins）

### 3.1 列表页布局（线框）

```
┌────────────────────────────────────────────────────────────────────┐
│ 插件管理                              [ ⊕ 安装插件 ]  [ ⛁ 拖入 zip ] │
├────────────────────────────────────────────────────────────────────┤
│ 筛选: [全部 ▾] [来源 ▾] [搜索______________]      3 内置 · 2 动态     │
├────────────────────────────────────────────────────────────────────┤
│ ▍动态安装 (2)                                              [清理无效]│
│ ┌──────────────────────────────────────────────────────────────┐   │
│ │ 🟢 slg_hex_map  SLG 六边形地图      v0.1.0   2 个房间运行中     │   │
│ │    动态 · 10-08 安装 · 48 MB          [打开] [日志] [更新] [卸载]│   │
│ ├──────────────────────────────────────────────────────────────┤   │
│ │ 🔴 gsstat      GS 监控              v0.3.1   子进程崩溃·重启中  │   │
│ │    动态 · 10-07 安装                   [日志] [更新] [强制卸载]  │   │
│ └──────────────────────────────────────────────────────────────┘   │
│ ▍编译集成 (3)  · 随主程序发布，不可卸载                              │
│ ┌──────────────────────────────────────────────────────────────┐   │
│ │ ⚪ innerdb      内置数据库样例       进程内            [打开][日志]│   │
│ │ ⚪ diwansheets  表格（diwan）        子进程 1 个房间    [打开][日志]│   │
│ │ ⚪ template     模板应用              进程内            [打开]    │   │
│ └──────────────────────────────────────────────────────────────┘   │
└────────────────────────────────────────────────────────────────────┘
```

- **一卡一事**：每行 = 类型 + 显示名 + 版本 + 状态灯 + 运行中 Room 数 + 操作。
  数据源 `GET /api/plugins`（DYNAMIC-PLUGINS-PLAN §6，含 source=builtin/dynamic）。
- **状态灯语义**（全站统一，Console 亦然）：
  - 🟢 绿 = 正常（运行中或待命）
  - ⚪ 灰 = 编译集成/无前端（headless）
  - 🟡 黄 = 过渡态（安装中/更新等待空闲/子进程重启中）
  - 🔴 红 = 错误（校验失败、子进程崩溃未恢复、隔离 invalid）
- builtin 行操作列只留 `[打开] [日志]`——卸载/更新物理不可用，UI 直接不给。
- `[打开]` = 等价主页点卡片（无前端页的插件置灰，如 innerdb 换成 `[Console]`）。

### 3.2 安装向导（管理页的第一交互）

点击"安装插件"或拖 zip 入页面 → 右侧滑出向导（非全屏模态，可同时看列表）：

```
┌─ 安装插件 ──────────────────────────────── ✕ ┐
│ ① 选择文件    [gsmap-0.1.0.zip  ✕] 或拖拽至此 │
│ ② 预览（解析 manifest 后自动出现）             │
│    类型     slg_hex_map            ⚠ 无冲突    │
│    名称     SLG 六边形地图                      │
│    版本     0.1.0                              │
│    宿主要求  min_host 0.2.0 ≥ 当前 0.2.3   ✓   │
│    协议     protocol_version 2            ✓   │
│    入口     slg_hex_map-plugin.exe (win)  ✓   │
│    前端     www/ 存在（base /apps/slg_hex_map/）│
│ ③ 安装进度（内嵌 Console，实时日志）           │
│    ✓ 上传 12.3 MB                             │
│    ✓ manifest 校验                            │
│    ✓ 解压 staging → installed                 │
│    ✕ 注册：类型冲突 …（失败即红，日志可展开）   │
│ ④ 结果     [完成]（入口已出现在主页）          │
└───────────────────────────────────────────────┘
```

- **失败自动回滚**（staging 废弃/installed 原子回退），向导不关、错误高亮、
  `[查看完整日志]` 跳 Console 并预过滤 `source=install/<jobId>`。
- 同 type 重装 = 409（DYNAMIC-PLUGINS-PLAN §6）：向导内提示"先卸载或改用更新"，
  提供跳转按钮。
- **无 manifest 包**（D13）：第 ② 步变为"生成预览"——探测到的入口、自动生成的
  id（可编辑）与随机名（可编辑）、backend 选择（默认纯前端；检测到 exe 给警告；
  可改绑内置引擎），确认后服务端生成 manifest 走标准安装（DYNAMIC-PLUGINS-PLAN §5.4）。

### 3.3 卸载 / 更新流（活跃 Room 是核心矛盾）

**卸载**（点行内 `[卸载]`）：

```
┌─ 卸载 slg_hex_map ────────────────────────┐
│ 该插件有 2 个活跃房间：                     │
│   room aB3x…（3 人，空闲自毁倒计时 7:32）   │
│   room kQ9z…（1 人，…            9:58）    │
│  [ 等待空闲（推荐）]  [ 强制关闭房间并卸载 ] │
└────────────────────────────────────────────┘
```

- 默认**等待空闲**：向导变黄灯轮询态，Room 空闲自毁（10min 宽限）逐个清零后自动
  继续卸载，Console 全程记录；用户可随时取消。
- 强制路径需二次确认（框内打字确认不必要，PoC 用勾选框）：关闭 Room → 子进程退出
  → 删目录。
- 已 join 的 WS 按 Room 自毁既有语义收尾，前端收到 close 后回主页。

**更新**：与安装同一向导，第 ② 步多一行"版本 0.1.0 → 0.2.0"；活跃 Room 处理同卸载
（先等空闲再原子换目录 + 重注册）。

### 3.4 详情抽屉（行点击展开，右侧滑出）

- manifest 全量（type/version/入口/协议版本/min_host）+ 安装时间/路径/占用大小
- 活跃 Room 列表：room id、成员数、已存活时长
- 操作：打开 / 日志（跳 Console 预过滤）/ 卸载 / 更新
- builtin 行的抽屉是只读版（来源标注"随主程序"）。

### 3.5 无效插件与启动隔离的呈现

启动扫描隔离的坏插件（`installed/<type>.invalid`）在列表底部独立小区块
"⚠ 已隔离"：显示原因摘要（manifest 损坏/协议不匹配）+ `[查看日志]` + `[删除]`。
不与正常列表混排——坏的不能假装正常。

### 3.6 降级态（server 未启用动态安装）

- 列表照常（builtin 只读），`[⊕ 安装插件]` 置灰；
- 顶部说明条："当前部署未启用动态安装（PC 端默认启用）。启用方式：bootstrap
  Options.EnableDynamicInstall。"
- Console 不受影响，照常可看。

## 4. Console（Jenkins 式运行时日志）

### 4.1 概念映射

| Jenkins | 本项目 | 说明 |
|---|---|---|
| Build（一次构建） | **安装任务** install/update/uninstall 各一次 | 有编号、running/success/failed，向导内嵌的就是它 |
| Agent/节点日志 | **插件子进程 stderr 流** | 每 Room 一个进程，行前缀 `[type/room]` |
| 系统日志 | **宿主事件流** | 启动/装配/Room 创建与自毁/注册注销/rebind |
| — | **插件运行日志** | 进程内插件经 `ctx.Logger()`（sdk/types/plugin.go:25，现成注入面）汇入宿主流，带 `plugin=` 字段 |

### 4.2 页面布局（线框）

```
┌──────────────────────────────────────────────────────────────────────┐
│ Console                                    [⏸ 跟随: 开] [复制] [清屏]  │
├──────────────┬───────────────────────────────────────────────────────┤
│ 来源          │ 过滤: [级别▾] [来源▾] [搜索________]   [只看错误 ☐]     │
│ ▸ 宿主 (host) ├───────────────────────────────────────────────────────┤
│ ▾ 安装任务    │ 21:46:02.312 INFO  host  服务器启动 addr=127.0.0.1:8090 │
│   #7 卸载 ✓   │ 21:46:02.401 INFO  host  装配 4 插件: ui-template      │
│   #6 更新 ✓   │                       innerdb timer diwansheets        │
│   #5 安装 ✕   │ 21:46:11.870 INFO  room  join room=chat-1 type=innerdb │
│ ▾ 插件        │ 21:46:41.102 INFO  innerdb[chat-1] set chat/…/m1       │
│   ▾ diwansheets│ 21:47:02.318 WARN  goplugin[diwansheets/smoke-ov]     │
│     smoke-ov  │                       子进程退出 code=1，rebind 重试 1/3 │
│   slg_hex_map │ 21:47:02.401 INFO  goplugin[diwansheets/smoke-ov]      │
│ ▾ 已隔离 (1)  │                       重启完成（握手 protocol v2）      │
├──────────────┴───────────────────────────────────────────────────────┤
│ 等宽 · 深色 · 自动滚动跟随（上滚即暂停 + "↓ 跟随"浮标）· 级别着色        │
└──────────────────────────────────────────────────────────────────────┘
```

- **左树 = 来源**（对应 Jenkins 左侧任务列表）：宿主 / 安装任务（按时间倒序带状态）/
  插件（按 type → room 两级）/ 已隔离。点选 = 过滤右侧流。
- **右侧 = 单一日志流**：所有来源汇入同一条时间线，靠过滤器裁剪——这比 Jenkins
  多页签更贴近"一个运行时的整体叙事"。
- 日志行格式固定：`时间 级别 来源 消息(字段…)`，级别着色（INFO 灰/WARN 黄/ERROR 红），
  复制整行/整段。
- **跟随语义照抄 Jenkins**：默认自动滚到底；用户上滚即暂停跟随并出现"↓ 跟随"浮标；
  点浮标或回底恢复。

### 4.3 日志采集接线（三路汇流，全部已有落点）

1. **宿主事件**：bootstrap/runtime/container 现有 slog → 根 logger 挂一个
   `consoleBus.Handler`（slog 多路 handler：原有输出不动 + 总线镜像）。
2. **进程内插件**：插件已经能拿 `ctx.Logger()`（RoomContext，plugin.go:25）——
   容器构造 roomCtx 时把 Logger 换成带 `plugin=<PluginName>` `room=<id>` 字段的
   slog 实例即可，**零新契约**（引擎如 innerdb 无处不 slog）。
3. **子进程 stderr**：goplugin 现在把子进程日志吞进 hclog→os.Stderr（goplugin.go:73）。
   改造：ClientConfig 的 logger 输出改接总线（`goplugin[<type>/<room>]` 前缀）；
   子进程自身 stderr 经 exec.Stderr 管道逐行打标签入总线。子进程日志本就必须走
   stderr（PLUGIN-GUIDE 坑 #10），此通道现成。
4. **安装任务**：plugininstall 每步骤 `slog("step", "install job", …)` → 总线，
   同时 `GET /api/plugins` 携带 job 状态供向导轮询/收尾。

### 4.4 实时传输与缓冲

- **端点**：`GET /api/console/ws`（**WebSocket**，2026-10-10 由 SSE 迁移——用户定调
  "流式通道统一 WS 家族"：desktop 的 assetserver 不支持流式响应，SSE/WS 都要直连回环
  分支，索性与 gate 数据面同型收敛一条路）。会话 cookie（server）或 `?ticket=`
  （desktop，与 gate 同型）鉴权，bootstrap 集中注册（端点注册不变式）。
  协议：首帧客户端 `{"op":"subscribe","level","sources","lastEventId"}` → 服务端回放
  ring 再转实时；每条 `{"op":"entry","e"}`；15s keepalive `{"op":"keep"}`。
- **缓冲**：宿主内存 ring buffer（默认全局 20,000 条；PoC 不落盘、不做持久检索）。
  断线重连带 `lastEventId` 增量补发；首次连接先回放 ring 再实时推。
- **历史任务日志**：安装任务的完整日志随 job 保留在内存（最近 50 个 job），向导失败后
  随时回看；超龄即只在 Console 流中留历史行。

### 4.5 安全与形态差异

- Console 暴露宿主内部信息（路径、房间、进程行为）→ 与 `EnableDynamicInstall`
  同一开关门槛：desktop 默认开；server 默认**关**（登录用户即可见即等于把运行时
  内部暴露给所有会话）。开关关闭时 `/api/console/stream` 返回 404，侧边栏不显示入口。
- 将来 slg_map 的 Feeder/引擎日志接同一总线（host 之外的第四来源），Console 天然
  成为 GM 台的诊断面——本设计不展开，只留扩展点：来源即过滤器维度，加一路不改编排。

## 5. 交互规范（跨页统一）

- **确认层级**：安装无确认（向导即预览确认）< 更新（版本对比 + 活跃 Room 提示）<
  卸载（活跃 Room 明细 + 等待/强制二选一）< 强制关闭房间（勾选框）。
- **过渡态可见**：所有等待（空闲 Room 清零、子进程 rebind、上传解压）都给倒计时或
  步骤号，不给无限转圈。
- **错误两级**：结构化错误（校验类）内联字段级展示；运行时错误进 Console，
  列表只给状态灯 + 一行摘要。
- **跟随 shell 主题**：light/dark/system 沿用现有 dataset.theme；Console 默认深色
  （日志可读性），light 主题下给浅色变体。
- **空状态**：无动态插件 → 引导拖拽；Console 无日志 → "启动后事件将在此出现"；
  动态安装未启用 → §3.6 说明条。

## 6. API 增量（相对 DYNAMIC-PLUGINS-PLAN §6）

| 端点 | 说明 |
|---|---|
| `GET /api/console/ws`（WS） | 实时日志流 + ring 回放；subscribe 帧 sources/level 过滤；lastEventId 续传 |
| `GET /api/console/sources` | 左树数据：宿主/安装任务（含状态）/插件/Room 树 |
| （无其他新增） | 管理面五条 API 不变；`GET /api/plugins` 响应增加 `rooms[]`、`last_job` 字段供列表/详情 |

## 7. 前端组件结构（web/shell）

```
src/views/PluginManageView.vue     # 管理页：列表 + 筛选 + 空状态/降级条
src/views/ConsoleView.vue          # Console：左树 + 日志流
src/components/plugins/
├── PluginCard.vue                 # 行卡片（状态灯/操作/详情入口）
├── InstallWizard.vue              # 安装/更新向导（内嵌 JobConsole）
├── UninstallDialog.vue            # 卸载确认（活跃 Room + 等待/强制）
├── PluginDrawer.vue               # 详情抽屉
└── JobConsole.vue                 # 日志流组件（ConsoleView 与向导共用）
src/shell/console.js               # SSE 客户端（EventSource 封装 + 重连/过滤）
```

`JobConsole` 是唯一日志渲染实现，两处复用保证"向导里的进度"与"Console 里的事后
回看"完全一致（Jenkins 的 console output 与进度页同源同款逻辑）。

## 8. 落地切片（替换 DYNAMIC-PLUGINS-PLAN §8 的 P4）

| 片 | 内容 | 验收 |
|---|---|---|
| P4a Console 总线 + SSE | slog 多路 handler、ring buffer、`/api/console/stream|sources`；goplugin stderr 接管；roomCtx Logger 注入字段 | Console 页能看到：启动/装配/Room join-自毁、diwansheets 子进程 stderr、innerdb 引擎日志 |
| P4b 管理页列表 + 详情 | PluginManageView + PluginCard + PluginDrawer；降级态 | builtin/dynamic 分组、状态灯、（动态关闭时）说明条 |
| P4c 安装向导 + 卸载/更新流 | InstallWizard（内嵌 JobConsole 实时步骤）+ UninstallDialog 等待/强制 | zip 安装成功入口出现；type 冲突红显回滚；卸载等空闲自动续 |
| P4d Console 完成 | ConsoleView 左树/过滤/跟随/复制；隔离区块呈现 | 断线重连补发；只看错误；隔离插件可见可删 |
| P7 侧边栏菜单管理（§2.1） | 整理模式（拖拽排序/钉/改名）+ 置顶区 + 全部应用折叠 + localStorage 偏好 | 四个入口下排序/钉/折叠/改名全链路可用；损坏偏好自动重置；新安装应用自动追加 |

依赖：P4a 无前置（可先于动态安装本体做）；P4b 依赖 DYNAMIC-PLUGINS-PLAN P3（管理 API）；
P4c 依赖 P3+P4b；P4d 依赖 P4a；**P7 无前置**（纯 shell 侧，对现有入口即刻可用）。

## 9. 决策记录（选择 → 驱动 → 证据）

| # | 决策 | 为什么 |
|---|---|---|
| 1 | Console 用 **SSE** 不用 WS（2026-10-10 **修订：改独立 WS**） | 原判断：日志纯单向；复用 /ws 会往 gate 的 Room join 语义里塞宿主级"伪房间"，破坏 feature 路由干净性；EventSource 自带重连 + Last-Event-ID 正好匹配 ring 续传。<br>**修订**：desktop 形态 assetserver 不支持流式响应，SSE 与 WS 一样都要走"直连回环 + ticket"分支——SSE 的相对优势消失；用户定调流式通道统一 WS 家族（**仍不进 gate /ws**，独立端点 `/api/console/ws` 保留"伪房间"隔离），重连与 lastEventId 续传由前端手动实现（语义同 EventSource） |
| 2 | 日志**单一流 + 过滤器**，不做每来源独立页签 | Jenkins console 是"一次运行的整体叙事"；宿主/插件/Room 事件在时间线上交织才有诊断价值（崩溃 rebind 前后的上下文） |
| 3 | 管理页/Console 是**宿主视图**，不做成插件 | 它们管理插件本身，做成插件自举循环（自己装卸自己）；且须在 /api/apps 之外（对齐 cloudillo"shell 内置 7 应用"的地位） |
| 4 | 进程内插件日志注入面 = **RoomContext.Logger()** | 契约已存在（plugin.go:25），容器侧换实现即可，插件零改动、零新 API |
| 5 | 日志 ring buffer **纯内存、不落盘** | PoC 诊断定位（Jenkins 的 console 同样只随 build 保留）；落盘属 deploy 层（可后续接 systemd/Docker 自带收集） |
| 6 | Console 开关与 EnableDynamicInstall **绑定** | 二者同为"把运行时内部暴露给登录用户"的面；server 多用户形态默认全关，desktop 默认全开——安全姿态一处表达 |
| 7 | 安装进度 = Console 流的内嵌复用 | 单一日志渲染组件（JobConsole），向导进度与事后回看永远一致，避免"两套进度"漂移 |
| 8 | 菜单偏好存 **localStorage**，不做服务端同步（PoC） | PC 端单用户单浏览器，偏好天然本机；服务端 per-user 偏好需要 userprefs 存储面，等 cloudillo settings 模式立项时一并做 |
| 9 | 应用名**双层**：manifest.display_name（全局标准名，安装向导改）vs 侧边栏 label（本机覆盖，整理模式改） | 标准名随包走、所有人一致；显示偏好是个人的——混在一个字段里会导致"改名随重装丢失"或"覆盖别人"两类事故 |
| 10 | 菜单模型 = **置顶区 + 全部应用区**，不引入用户自建分组 | 置顶+折叠已覆盖"菜单过多"的主诉求；自建分组（文件夹式）的维护成本与管理页语义纠缠（分组随卸载失效），收益不成比例，留观察 |

## 10. 登记义务（实施时执行）

1. DYNAMIC-PLUGINS-PLAN.md §8：P4 行替换为"见 PLUGIN-CONSOLE-DESIGN §8（P4a–P4d）"。
2. ARCHITECTURE.md：决策表补一行（Console/管理页为宿主一等视图 + SSE 端点）；
   未决项无需新增（日志落盘明确范围外）。
3. PLUGIN-GUIDE.md：坑 #10（子进程日志走 stderr）补一句"宿主侧经 Console 总线可见"。
