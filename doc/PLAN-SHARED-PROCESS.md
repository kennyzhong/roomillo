# PLAN — 子进程插件一进程多 Room（共享进程批次，v2 修订版）

> 制定：2026-11-06 v1；2026-11-07 v2（ZCode 自审修正 5 处 + 用户重新划 scope）。
> 执行：另一 agent（按本计划逐步实施，每阶段报验收）。审查：ZCode（按 §5 审查清单）。
> **用户定调（2026-11-07）**：三个内置插件保持进程内不走进程；其余业务插件**全部照旧（Subprocess）**；
> 本批次唯一核心改动 = **一个插件子进程承载多个 Room**（反转 ARCHITECTURE 决策 #9 的 per-Room 进程）。

---

## 0. 范围定调（先读，防止扩scope）

- **不做**：业务插件转 Local 形态、remote gRPC + 服务发现、三形态 mode 配置——均已讨论并明确**缓期**（见 §6，含低成本转换说明，防止未来重新发明或误以为没讨论过）。
- **做**：
  1. 子进程插件从"每 Room 一进程"改为"**每插件类型一进程**"，多 Room 承载，隔离靠 Room 模型（每流一个 Handler 实例 = 结构保证，非纪律约定）。
  2. 生命周期（Init/Start/Stop）+ SHUTDOWN 优雅停机——与协议变更同批（都动 sdk/channel+proto，分开做重复改协议）。
  3. slg_hex_map Ergo 节点配置状态机（P2 前置块，worker 骨架）。
- desktop 运行时与 server 共用同一套 bootstrap——共享进程对 desktop 同样生效（进程更少），pluginbundle 打包机制不变。

## 1. 现状事实（执行者先核对锚点，不符则停下回报）

| # | 事实 | 位置 |
|---|---|---|
| F1 | goplugin `Instantiate` 每调用启动独立子进程（=每 Room）；`all []*proc` 无 refcount | `app/runtime/provider/goplugin/goplugin.go:58-66` |
| F2 | rebind 为 per-launch（control.Rebind 重拉本实例）；`control.Close()` = `client.Kill()` 强杀 | 同上 `:231-247` |
| F3 | Room 组装：`provider.Instantiate` → `p.Init`；Room.Close → Plugin.Close → ctl.Close 杀进程 | `app/runtime/container/manager.go:57-124` |
| F4 | **kit 全进程单 Handler**：两条流都调 `ss.s.h.HandleRoom` → 共享进程一开状态即串 | `app/sdk/dynamic/plugin.go:125` |
| F5 | **kit 写泵单槽**：`cs.s.send = send` 一个字段，rebind 换流即替换 → 只支持单流/进程 | `app/sdk/dynamic/plugin.go:107-118` |
| F6 | `HandleRoom(from, env)` **无 room 参数**；`Server.Push(env)` 无房间定向 | `app/sdk/dynamic/dynamic.go`（Handler 接口） |
| F7 | `Serve()` 阻塞到被 Kill（go-plugin 强杀，无收尾窗口） | `app/sdk/dynamic/dynamic.go:123-127` |
| F8 | Frame 字段：`plugin/type/payload/req_id/err_code/id/identity`；`id` 注释"API_REQ 专用：文档 ID（room id == doc id）" | `app/sdk/proto/plugin.proto:28-41` |
| F9 | 自持 rpc 两仓：diwansheets `channelServer{impl Core}` **构造时单 impl**（跨流共享→串房）；`remote.Close` = 断流 + `ctl.Close()` 杀进程 | `roomillo.plugin.diwansheets/backend/diwansheets/rpc.go:137-165`、`remote.go:44-49` |
| F10 | diwansheets/sheets 各有**自有 HandshakeConfig**（ProtocolVersion: 2 + 自有 cookie），与 dynamic kit 的 Handshake（同 v2）并存 | diwansheets rpc.go:30-34、sheets backend rpc.go、dynamic.go |
| F11 | 订阅账本按 member 键控（`subs map[member]…`）——member ID 是房间内计数器（c1/c2…），跨房间键碰撞 | `roomillo.plugin.slg_hex_map/backend/handler.go:455-474` |
| F12 | Ergo 链路现状：唯一查询 get_sprites_by_small_chunks；get_point_info Erlang 已实现 detail=none；插件后端无 Ergo fetch | `roomillo.plugin.slg_hex_map/doc/ERGO-STAT-LINK.md` |
| F13 | 装配现状：plugins.lock 已恢复 3 条 + gen_plugins.go 已重新生成（2026-11-06）；业务插件开发装配 = `make gen-all` | `app/plugins.lock` |
| F14 | 10 个子进程插件：**8 个 dynamic kit**（example_crud/admin_template/gd_editor/slg_hex_map/slg_perf_catch/slg_big_perf/forma/tail_log）；**2 个自持 rpc**（diwansheets/sheets） | 已盘点（grep sdk/dynamic + channel.Serve） |

## 2. 设计定稿（v2，含自审修正）

### 2.1 隔离模型（三条不变式 + 结构保证）

| 不变式 | 内容 | 本批次怎么保证 |
|---|---|---|
| I1 | Room = mailbox actor，消息按 room id 路由 | 宿主侧不变 |
| I2 | 插件实例随 Room 生命周期 | **插件侧镜像宿主语义：HandlerFactory**——每流（INIT 带 room id）调工厂新建 Handler 实例，recv loop = 该实例唯一访问者（无锁契约不变）；流关闭 = 销毁钩子（存档）。插件代码**拿不到**别的房间的状态——P0 是"无法写出"不是"防住" |
| I3 | 数据面 per-room | 每 Room 一条流（同一进程同一 gRPC 连接）；**流 = 房间**；API 面 `cs.Api` 定位 Room 的流不变 |

### 2.2 协议最小变更（app/sdk/proto + channel）

1. **INIT 帧携带 room id**：复用现有 `id` 字段（F8：id 语义本就是"room id == doc id"），注释更新为"INIT 与 API_REQ 共用：Room/文档 ID"。**不新增字段、不每帧带 room**（流=房间，上下文隐含在流上）。
2. **新增 SHUTDOWN 帧**（宿主→插件，进程级优雅停机）：宿主在 refcount 归零/卸载/宿主退出时发 → 插件 `lc.Stop(ctx)`（全 Room 收尾+关资源）→ 关流 → 进程自行退出；宿主轮询 `client.Exited()` 带超时，超时 `Kill()` 兜底。
3. **ProtocolVersion 2→3，两处 Handshake 同步升**（F10：dynamic kit 的 `Handshake` + diwansheets/sheets 各自的 `HandshakeConfig`）。效果：新宿主+旧 exe 握手期响亮失配（fail-loud）——**全量插件 exe 必须随本批重编**。
4. `channel.go` 加 `FrameShutdown` 常量；plugin.proto 头注释补并发契约："多 Room 每流一个 recv loop = 每 Room 唯一状态访问者；SHUTDOWN 是唯一跨 Room 收尾点"。

### 2.3 宿主 goplugin（app/runtime/provider/goplugin + container）

1. **共享进程 + refcount**：`map[pluginName]*proc`；`Instantiate(name)` = 附着（proc 不存在则 launch）→ refcount++ → 返回 per-room 包装；Room 关 → refcount--；**归零 → 发 SHUTDOWN → 等待（超时兜底 Kill）→ 从 map 删除**。可选优化（不强制）：归零后保活宽限 N 秒防快速重开。
2. **RemoteControl.Close 语义改为 detach**（v1 自审修正 #1）：`control.Close()` 从 `Kill()` 改为"断本 Room 流 + refcount--"——**10 个插件的 remote.Close 一行不用改**。
3. **rebind 竞态防护**（v1 自审修正 #4）：进程崩溃 → 多房间并发检测 `Exited()` 并请求 rebind → `g.mu` 串行下**首个 rebind 重 launch 并换绑共享 proc（proc 代际号+1），其余房间按代际号发现已换绑则只重开自己的流**，绝不多 launch。
4. `KillByName`：杀该类型进程（动态卸载）；`ProcInfo` 语义变"每类型一进程"。
5. `container/manager.go`：`newRoom` 失败清理、Room.Close 走 detach（不再杀共享进程）。

### 2.4 kit（app/sdk/dynamic）

1. **每流写泵**（v1 自审修正）：删 `cs.s.send` 单槽；每流持有自己的 `send chan` + 泵 goroutine。
2. **HandlerFactory**：`Server` 持 `func(roomID string, push RoomPusher) Handler`（+ 可选销毁钩子 `func(roomID)`）；INIT（带 room id）→ 工厂建实例绑定该流；流关闭 → 销毁钩子。无工厂的旧式单 Handler 仍支持（单 Room 兼容，但 v3 握手下不混跑）。
3. **HandleRoom 签名**：`HandleRoom(room, from string, env)`（8 个 kit 插件机械改）。
4. **每 Room Pusher**（v1 自审修正 #2）：工厂发 room 级 `RoomPusher`（绑定本流写泵）；后台 goroutine 捕获自己房间的 Pusher → 推送只进该房间。**进程级引擎需要扇出的（tail_log 类）**：订阅表进程级但 **room 键控**，逐房间 Pusher 发——每个插件的推送归属在阶段 0 盘点表里逐一定死。
5. **Lifecycle**：`SetLifecycle(lc)`——`Init(cfg)` 配置读/开资源、`Start(ctx)` 起 worker、`Stop(ctx)` 收尾；SHUTDOWN 帧触发 Stop。
6. 配置注入：宿主启动子进程时注入 `ROOMILLO_PLUGIN_CONFIG=<path>`（env，替代各插件 env 散件的规范落点；旧 env 继续兼容）。

### 2.5 自持 rpc 两仓（diwansheets / sheets）——P0 风险点重点

1. `channelServer.Channel(stream)`：**per-stream 创建 Core**（替换构造时单 impl，F9）；INIT 的 id → room 状态键；流关闭 → 该 Room 收尾。
2. `remote.go`：`NewRemote(raw, ctl)` 签名不变（raw 来自共享 proc 的 Dispense）；`Init` 开流 + INIT（带 room id）；rebind 重开本流（进程级重连由 goplugin 代际机制协调）；Close 走 detach（2.3.2，零改动）。
3. 自有 Handshake ProtocolVersion 2→3 同步升。
4. **SQLite 键核实**（阶段 0）：D6 写穿的表键是否已含 room 维度（决策 #14 的 `root=RoomID` 先例在，diwansheets 未实证）；不含则本批补。

### 2.6 兼容矩阵

| 组合 | 结果 |
|---|---|
| 新宿主 + 新 exe（v3） | 正常，多 Room 共享进程 |
| 新宿主 + 旧 exe（v2） | **握手期失配 fail-loud**（ProtocolVersion 挡住，不静默串房） |
| 旧宿主 + 新 exe | 同上失配 |
| 部署纪律 | 本批合入后**全量插件 exe 重编**（`make plugins` / `make packages`） |

## 3. 分阶段执行（每阶段独立可验收；阶段 2 是宿主+插件**同批集成**——v1 拆两段的时序耦合已修正）

### 阶段 0：盘点与基线（半天）
1. 逐仓产出 `PHASE0-inventory.md`（存 app/doc/），每插件三列：**进程级资源**（DB/worker/缓存）、**Room 级状态**（须进工厂实例）、**推送归属**（room 级 Pusher / 进程级扇出+room 键控订阅表）。
2. 列出全部 HandshakeConfig 位置（F10，升版本不漏）。
3. 核实 diwansheets/sheets SQLite 键是否含 room 维度（§2.5.4）。
4. 基线：`cd app && make gen-all && go build ./... && go test ./...` 全绿记录（DEV_PLUGINS 缺 taillog/slgbigperf/forma，测它们临时 `-plugins` 补）。

### 阶段 1：sdk 协议与通道（app/sdk）
1. plugin.proto：INIT.id=room id 注释、SHUTDOWN 帧、ProtocolVersion→3、头注释（§2.2）；Windows protoc 坑见 §4.8。
2. channel：FrameShutdown 常量。
3. dynamic：每流写泵、HandlerFactory、HandleRoom(room,...)、每 Room Pusher、Lifecycle、SHUTDOWN 处理、ROOMILLO_PLUGIN_CONFIG（§2.4）。
4. 验收：`go build ./...` 绿；**新增多流单测**——两个流并发 Push/应答/工厂实例隔离断言。

### 阶段 2：宿主 + 插件同批集成
1. goplugin：共享 proc + refcount + detach + rebind 代际 + KillByName + ProcInfo（§2.3）。
2. container：Close 走 detach（§2.3.5）。
3. 8 个 kit 插件：签名机械改 + 按盘点表拆"进程服务/Room 状态"（Style/subs/Mock 等进工厂实例）+ 有 DB/worker 的接 Lifecycle。
4. diwansheets/sheets：per-stream Core + 附着式 remote + Handshake 升 v3（§2.5）。
5. **验收（P0 防线，本批次核心）**：
   - 同类型两房间 join → 断言**同一子进程 pid**；
   - 房间 A 写状态、房间 B 读 → 断言互不串（kit 插件与 diwansheets **都要测**）；
   - 关 A → B 存活且 pid 不变（detach 语义）；关 B → 进程退出（refcount 归零）；
   - 杀子进程 → 两房间 rebind 到**新 pid**（代际机制，无重复进程）。
   - `go test ./...` 全绿。

### 阶段 3：slg_hex_map 生命周期 + Ergo 节点配置（P2 前置块）
1. 配置持久化：进程级 `data/slg_hex_map/ergo.json`：`{node, status: unconfigured|ok|fail, last_error, updated_at}`。
2. 状态机：`unconfigured → ergo_configure{node} → connecting → connected | failed{error}`；`connected → ergo_switch{node}`；`failed → ergo_reconnect / ergo_configure`。
3. op 四连（进 DATA-OPS.md op 表）：`ergo_configure` / `ergo_switch` / `ergo_reconnect` / `ergo_status`；失败推 `ergo_status{ok:false,error}`，**不自动重试**（用户判读重走）。
4. Lifecycle 配合：Init 读 ergo.json 只记 node 不连接；Start 有 node 才起 fetch worker（无 node 零外部依赖）；Stop 停 worker+写回。worker 骨架 = fetch 池 + **回流 channel**（结果回 recv loop，生产-回流闭环，不加 mutex 例外）；P2 数据面留空。
5. 文档：ERGO-STAT-LINK.md 加"节点配置与 worker 生命周期"节。
6. 验收：configure→状态流转；重启进程 config 记住；无 node 不启动 worker；status 回读正确。

### 阶段 4：文档与登记（AGENTS.md 铁律 #3，必须）
1. **ARCHITECTURE.md**：决策 #9 反转（每类型一共享进程 + HandlerFactory 结构隔离 + refcount/SHUTDOWN 生命周期）；新增决策条目（生命周期、SHUTDOWN 帧）；顺手对齐 `ARCHITECTURE.md:15` 的 `module app` → 实际 **`module roomillo`**。
2. **08-mapping §7 决策记录表**：日期 2026-11-07、场景=server 多 Room 子进程、偏离=每类型共享进程替代每 Room 独立、理由=进程爆炸/Windows 孤儿（DEV-PLAN.md:88）/规模（DYNAMIC-PLUGINS-PLAN.md:427）、附"HandlerFactory 结构防 P0 复发"说明。
3. **PLUGIN-GUIDE.md**：子进程形态表更新（一进程多 Room + Lifecycle + SHUTDOWN + ROOMILLO_PLUGIN_CONFIG）；坑清单补（推送归属、rebind 代际、v3 lockstep 全量重编）。
4. **DYNAMIC-PLUGINS-PLAN.md:427** "每 Room 一子进程需提级"更新为已落地。
5. **记录缓期决策**（防重新发明）：业务插件转 Local（低成本可随时做）、remote gRPC + 服务发现、三形态 mode 配置——2026-11-07 讨论过，用户定调"其他照旧"，触发条件见 §6。
6. PLAN.md 记一笔。

## 4. 坑清单（执行者必读）

1. **P0 结构防线**：隔离靠 HandlerFactory（每流实例），不靠插件自觉键控——kit 层强制是本批次与决策 #9 原始修复的本质区别。
2. **member ID 是房间内计数器**（c1/c2…）：任何"只按 member 键"的状态跨房间必碰撞——进工厂实例即自动解决（F11）。
3. **每流写泵改完必须测并发**（两流同时 Push+应答）。
4. **rebind 代际**：多房间并发 Exited 检测，绝不能多 launch（§2.3.3）。
5. **ProtocolVersion 2→3 两处 Handshake 同步**（kit + diwansheets/sheets 自有的）；合入后全量 exe 重编，漏一个 = 握手失配。
6. go-plugin v1.8.0：无 GRPCPlugins 字段（协议自动探测）；插件必须嵌入 `NetRPCUnsupportedPlugin`；`Kill` 是强杀——优雅路径走 SHUTDOWN + 超时兜底。
7. 子进程日志走 stderr（stdout 是 go-plugin 握手通道）。
8. protoc Windows：`protoc-gen-go` 在 PATH；输出根目录先 mkdir；改 pb.go 后 go.work 内全部依赖方重编。
9. e2e 缓存：改装配后 `go test -count=1`。
10. Windows 孤儿：Job Object 已有；共享进程下 refcount==0 才杀，Room 关不杀。
11. 管理页进程观测（V1 行内 pid/内存/CPU）：ProcInfo 语义变"每类型一进程"，展示文案同步。
12. 开发验证（go build/test、make smoke）可跑；**发行构建/打包/部署用户自跑**——只给命令手册不代跑；**不提交**（用户自管），改动清单交用户。
13. plugins.lock 已是 3 条发行默认：开发装配 `make gen-all`；测 taillog/slgbigperf/forma 临时 `-plugins` 补，勿落 lock。

## 5. 审查清单（ZCode 最终审查用）

- [ ] 阶段 0 盘点表三列齐全（进程级/Room 级/推送归属），Handshake 位置无遗漏。
- [ ] 阶段 1 多流单测：工厂实例隔离 + 每流写泵并发。
- [ ] **阶段 2 P0 防线 e2e 全套通过**（同 pid / 不串房 / detach 存活 / 归零退出 / rebind 单进程）——kit 插件与 diwansheets 都实测。
- [ ] `go test ./...`（app 全 module + 10 插件仓）绿；`make smoke` 绿。
- [ ] 无新增 mutex 例外（Ergo worker 走回流 channel；已登记例外不变）。
- [ ] v3 握手：旧 exe fail-loud 实证一次。
- [ ] 文档登记全项完成（含缓期决策记录、module roomillo 对齐）。
- [ ] 未提交事项：执行者不提交，改动清单交用户。

## 6. 范围外（本批次不做；均已讨论，勿重新发明）

- **业务插件转 Local（进程内）**：2026-11-07 讨论并给出 10 插件分配表与判据（外部进程依赖/崩溃隔离/内存峰值），用户定调"其他照旧"。转换成本低（HandlerFactory + Local 适配层落地后 ≈ Recipe 一行 + 服务拆分），**触发条件**：某插件性能/部署需要时单插件转换。
- **remote gRPC 形态 + 服务发现**（resolver SPI / 文件发现 / PSK / 版本协商）：同日讨论，缓期。其"一服务多 Room"内核与本批次的每流机制同构，落地时复用。
- **subprocess 共享进程的替代实现**（宿主以 server 模式拉起 exe + dial localhost）：remote 形态的一种部署方式，随上条缓期。
- **/legacy 路由删除**：随 Ergo 数据面收拢（P2）。
- 动态插件安装（installed/origin）机制：不动（动态包仍必须 Subprocess，D1 约束不变）。
