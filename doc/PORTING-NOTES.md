# PORTING-NOTES — React / Vue 插件移植实战笔记

> **定位**：PLUGIN-GUIDE.md 讲"怎么装配一个插件"，本篇讲"**移植一个现成应用会踩什么、重点改什么、怎么改**"。
> 上半篇是 React（diwan SheetsEditor，已实测落地，app v0.1.2–v0.1.3）；下半篇是 Vue（slg_map）的手动移植路线图——写给动手的人。
> 证据纪律与两套文档准绳（cloudillo / diwan）见根 AGENTS.md；`doc/AGENTS/`（SLG 自己的 11 份治理文档）作为该插件**内部宪法**继续有效，全局规则叠加其上。
> **红线：一切本地。不 push 远程、不把代码交给外部服务**（no-cloud-upload，2026-09-28 起生效）。

---

## 一、React（diwan SheetsEditor → roomillo.plugin.diwansheets，实测）

### 1.1 总策略：搬主体、换底座、丢弃层

移植一个现成应用，先把它切成三类，**只搬第一类**：

| 类 | 判据 | diwan 实例 |
|---|---|---|
| **搬** | 纯应用逻辑，不碰平台（网络/存储/身份） | 编辑器主体 31 文件、overlay 六模块、面板、presence 纯组件、样式管线 |
| **shim** | 平台接缝——按原模块签名写个小实现 | filesStore/api/authStore/flags/useCollabFabric（5 个，~300 行） |
| **丢弃** | 被我们架构整体替代的层 | WebRTC fabric、 substrate WASM、opLogSync、endpoints failover、authStore（~7000 行） |

**判据一句话**：这个文件 import 的东西，我们的架构里存在吗？存在→搬；不存在→shim；被替代→丢。

### 1.2 重点改什么、怎么改

① **传输底座：保留接口、换实现**（最重要的一条）
- diwan 的 `GridSession`（EventTarget：setCell/clearCell/cells/saveLocal/`remoteOp` 事件）是编辑器的唯一数据依赖。
- **新写 `RoomGridSession`**：同公开面 + 自持 WebSocket（join room=docId）+ 本地乐观应用 + 服务端 (ts,by) LWW 合并 + 快照装载。
- 编辑器只在引擎选择分支改一行 `new RoomGridSession(opts)`。

② **自动保存 → Room 权威**：`doSave → PUT rev-CAS` 整文档保存被 Room Actor 唯一写作者替代；shim 的 `saveFileWithDraft` 只走 draft→saved 状态机，无网络。

③ **身份**：authStore/endpoints → `connectShell()`（握手 props.identity），随 payload `by` 字段上行。

④ **开关切层**：flags shim 把 substrateSyncEnabled/updateLogEnabled 置 false——**一刀切掉 WASM 引擎/yjs/opLogSync 约 7000 行**，从构建里消失。

### 1.3 踩到的问题（现象 → 根因 → 修法）

| # | 现象 | 根因 | 修法 |
|---|---|---|---|
| 1 | 编辑后网格不显示新值 | **fortune-sheet 1.0.4 的 onChange 发 `data`（二维矩阵）而非 `celldata`**——移植代码的 celldata 守卫落空 | handleChange 加矩阵→稀疏单元格换算（celldata 形态仍兼容） |
| 2 | 远端推送/刷新后网格空白 | **fortune-sheet 的 data-watch effect 依赖 `config.rowlen`**——纯内容 setData 不触发重画；且矩阵/celldata 双形态混写使内部状态漂移 | **远端变更一律 `loadDocument`（重挂载）**——这是 diwan 自己注释认可的整装载通道；增量 setData 只用于网格内部起源的编辑 |
| 3 | 快照装载后整格空白 | 快照键 `"0:4:2"` 用双冒号 slice 只剩列号 `"2"` → `{r:2,c:NaN}` **幽灵格毒化整个 celldata**，fortune-sheet 解析崩 | 键提取只剥 sheet 前缀：`k.slice(k.indexOf(':')+1)` → `"4:2"` |
| 4 | 文本单元格渲染为空 | celldata 合并硬编码 `ct:{t:'n'}`（数字类型） | 按值推断 `t: isNum ? 'n' : 'g'` |
| 5 | 会话无限销毁重建、写路径全丢 | shim 每次渲染返回新对象，而引擎 effect 依赖 `[id, fabric]` | shim 返回**模块级冻结常量**（引用稳定） |
| 6 | WAVE-61：fortune 归一化丢 overlay 字段 | 库的设计 | 快照-回贴合并链（diwan 已有）+ **补 DV/namedRanges 两环**（diwan 缺失，不修则刷新即丢） |
| 7 | formula-parser 找不到 | 幽灵依赖（diwan 也没声明） | package.json 显式声明 |
| 8 | npm/构建接线 | 独立仓不进主干 workspace（决策 #12） | `file:` 依赖 + 目标包必须有 `exports` 字段（纯 `main: *.ts` rollup 不解析）；vite outDir 跨仓直写 + emptyOutDir:true |
| 9 | tsc 与 vendored 代码打架 | 移植树类型严格度未知 | **vendored 文件全部 `// @ts-nocheck`**，自研代码 strict——类型治理留给后续 |
| 10 | cua 自动化输入翻倍 | 测试工具伪影（double_click+type 重复触发），非应用 bug | 自动化验证时人工核对 |

### 1.4 tsc 策略

移植树 `@ts-nocheck` + 自研代码 strict，二者靠 import 相互可见。**不要**试图让 vendored 代码过 strict——治理是后续独立事项。

---

## 二、Vue（slg_map → 插件，手动移植路线图）

### 2.0 前置实测结论（2026-10-04）

| 需求 | 结论 |
|---|---|
| WebSocket | ✅ 同源 `/ws` + cookie，零冲突（diwansheets 全链路已验证） |
| Web Worker | ✅ 零冲突。Vite worker 打进插件 bundle，iframe 内同源加载 |
| **SAB** | ⚠️ **服务端头已就绪（COOP same-origin + COEP credentialless，bootstrap.setStaticHeaders），但 ZCode 内嵌浏览器不生效**（credentialless / require-corp 均实测 `crossOriginIsolated=false`）。**在自己的 Chrome 打开应用页验证**，预期 true。代码照写，只影响 ZCode 内的验证环境 |

### 2.1 改什么（按层）

> **移植纪律（2026-10-27 用户定案）**：原工程 slg_map **只读不动**；拷贝进插件后改拷贝；**只有 UI 模块可变**。
> 分层判据：① 冻结件原样拷贝（core/hex-linear、sab-layout、sabProtocol、binProtocol、workers/*、leaflet/deckgl 集成层 use-leaflet/MapCanvas 渲染管线/use-viewport）；② 数据逻辑层（stores/composables 非 UI 部分）拷贝尽量不动；③ 传输层是**唯一协议改造点**（本节 ② + ③ 的形态接入）——数字 api 码的语义保留、映射成 Envelope op，上层不感知；④ UI 壳重写。
> 口诀：**改 UI 不改数据，改信封不改语义，渲染管线不碰**。
> 推论：后端内部行为问题（如 G-021 AfterFunc）**不阻塞 UI 移植**——接入 roomillo 形态时原样带过来，修复作为独立小任务（修法见 SLG doc/AGENTS GOTCHAS G-021）。

**① 入口壳（新写，~50 行）**
- `main.ts`：`connectShell()` 握手取 identity → 挂载 SLG 根组件（Vue3 createApp 不变）。
- vite：`base:'/apps/<type>/'`、outDir、`@roomillo/shell-client`（file: 依赖 + 目标包有 exports 字段）。

**② 传输层：api 层 shim（保住 store/SAB/worker 零改动）**
- SLG 的 WS 客户端（protobuf 数字 api 码）收进一个 transport 模块，替换为：同源 `/ws` + **首帧 join `{room,type:'slg'}`** + Envelope。
- 消息编码二选一（见 §三 ctype）：**protojson（推荐，无 base64）** 或 base64(protobuf)（`ctype:2`）。
- SLG 的 `doc/AGENTS/CONTRACTS.md` 本来就定了 WS JSON 消息契约（代码漂移成 protobuf 数字码）——**回到文档契约 = 改代码适应文档**，正好合规。

**③ 后端：Room Actor 状态 → Plugin + Feature（迁移红利最多的一步）**
- SLG 后端已是 Room Actor（mailbox + loop）——**与我们同款模式**，映射自然：
  - Actor 内状态（地图/会话/Feeder 队列）→ `Plugin`（types.Plugin，Init 拿 RoomContext）；
  - 编排（消息路由、订阅关系）→ `Feature`（Requires 注入）；
  - **定时器迁移红利**：G-021 禁 `time.AfterFunc` ↔ 我们的 `RoomContext.After` 就是"转投 mailbox"的合规定时器——`feeder.go:73` 的违规点在迁移中**天然修复**；
  - 瓦片路由 `/tiles/{mapId}/{layer}/{z}/{x}/{y}.png` → bootstrap 静态路由或插件 API 面。
- 形态：**进程内插件起步**（`genregistry -plugins` 挂载即可，参照 `roomillo.plugin.example_innerdb`（innerdb 样例）的装配）；量大后再考虑子进程。

**④ 治理**
- `doc/AGENTS/` 11 份文档保留为插件内部宪法（OWNERSHIP/DECISIONS 冻结不动）；roomillo 全局 AGENTS.md 叠加其上；两套冲突时：架构/协议类以 roomillo 为准，游戏语义类以 SLG DECISIONS 为准。

### 2.2 SLG 特有问题预警（来自 doc 核对结论，动手前先读）

> 2026-10-27 复核（用户自调服务器+leaflet/deckgl 后）：未修项基本原样；新增两件事——
> ① `frontend/src/core/apiProtocol.ts` 已扩到 **8 个数字码**（含 `MARCH_UPDATE 0x0008` 行军线、`CHUNK_DEL/SUBSCRIBE_SUCCESS/ERROR/ALLIANCE_LIST/VIEWER_INFO`），SLG doc/AGENTS/CONTRACTS.md 未记录，移植做 op 对照表时以此文件为准；
> ② **生产模式瓦片路由是真 bug**：`main.go` 只伺服 `/assets` + NoRoute 兜底返回 index.html，`/tiles/L1/*` 在 prod 下会拿到 HTML（dev 靠 vite 伺服 `frontend/public/tiles` 才正常）——移植时给插件形态补 `/tiles/:layer/:z/:x/:y` 路由。

1. `feeder.go:73` 的 `time.AfterFunc`——按移植纪律**不阻塞 UI 移植**，作为后端独立修复任务（用 `RoomContext.After` 重写 `EvAccumulateFlush`，照看门狗模式）；
2. SAB 读取机制（rAF 轮询 vs postMessage）——**需要你拍板**，两案皆可，迁移不强制；
3. WS 数字 api 码 → 按 §2.1② 做成 transport adapter 映射 Envelope op，语义不变；编码选 protojson 或 base64（见 §三）；
4. `viewport.worker.ts`/`aggregation.worker.ts` 是 0 字节空文件（契约定稿未实现）——移植时跳过或补实现，别当现成依赖；
5. 瓦片接口实际是 `SaveTile/LoadTile`（文档写的 TileImageStore 签名已漂移）——以代码为准；
6. 生产模式瓦片路由缺失（见上方复核 ②）。

### 2.3 建议切片

- S1 前端壳：src 拷贝 + shell-client + WS 换 /ws（**静态渲染跑通，mock 数据**，SAB/worker 原样）；
- S2 后端 Feature/Plugin 化（Actor 状态 + Feeder + 定时器迁移）；
- S3 实时推送双窗口验证（SAB 在真实 Chrome 里验证）。

---

## 三、Envelope ctype（2026-10-04 新增）

`types.Envelope` 新增 `Ctype int`（`json:"ctype,omitempty"`，缺省 0 = JSON 值）——**宿主/gate 零解释**，解包语义归收发双方（按 feature/op 契约）。

| 常量 | 值 | Payload 编码 | 何时用 |
|---|---|---|---|
| `CtypeJSON` | 0 | JSON 值 | 缺省；现有插件不受影响 |
| `CtypeProtoJSON` | 1 | protobuf 的 protojson 编码 | 想保留 .proto 单一契约源、无 base64 开销（**SLG 推荐**） |
| `CtypeProtobufB64` | 2 | base64(protobuf 二进制) | 语义显式但 +33%，一般不选 |

注意三条：
1. **加 ctype 不消除 base64**——JSON 文本线上二进制必须转码；真正零开销要等二进制 WS 帧（Envelope 注释预留的生产路径，动 gate，需登记偏离）；
2. 原始 protobuf 字节**不能**直接塞 Payload（非法 UTF-8 会被 MarshalJSON 破坏）——必须 base64 或 protojson；
3. 子进程流透传时 ctype 由插件内层协议携带（`pluginv1.Frame.payload` 不透明，宿主不过问）。
