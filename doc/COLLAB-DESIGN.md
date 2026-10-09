# COLLAB-DESIGN — Room 内 URI 主题·在场·定向通知 与 gen_server 式后台任务（设计 2026-10-08）

> **本文档是什么**：回应两个架构诉求的设计——①传统 CRUD 管理后台的 1对1 请求-响应
> （删除一条数据没必要广播）+ 页面级在场（路由相同显示谁在看/谁在操作）+ URI 订阅与
> 在线审批通知；②是否要通用后台任务执行。
> **框架定调（用户 2026-10-08）**：Room 就是 **Erlang gen_server**——1对1 只在 Room 内
> （不跨 Room）；跨 Room 语义只留给后台任务（cast 给任务，处理完回你）。
> 结构规范以 ARCHITECTURE.md 为唯一真相；单条 gRPC 流/单条 WS 铁律不变。

---

## 1. 先纠偏：Room 面本来就是 call 语义，缺的不是"1对1 传输"

现状（runtime/container/room.go）：

| Erlang gen_server 概念 | roomillo 现状 | 状态 |
|---|---|---|
| gen_server 进程 | Room Actor（mailbox 串行） | ✓ |
| `handle_call`（请求-应答回调用方） | 客户端 Envelope{op, reqId} → Feature.Handle 返回值 → **`room.reply(from, env)` 只回发送者**（room.go:211） | **✓ 已有** |
| `cast`（异步投递） | Broadcast(env, exceptID)——全房间扇出 | ✓ |
| 进程间消息回流 | ctx.After 转投 mailbox（AfterFunc→pushMsg，room.go:84-88） | ✓ |
| **消息定向投给某几个进程** | **无**（Broadcast 只有"排除一个人"，没有"只给某几人"） | ✗ 补 |
| 后台任务 worker | 契约已 sanction（plugin.proto 头注释："重活走 worker，结果经 channel 回流 recv loop"） | 有纪律无通用件 |

**结论**：CRUD"删一条不广播"今天就能写——Feature.Handle 里处理完直接 return reply，
不调 Broadcast 即可。真正缺的是三件事：**①Room 内定向通知原语**（变更事件只给订阅者
而不是全房间）、**②页面级在场**、**③任务 cast/reply 通用件**。全部不新增通道。

## 2. 设计一：hub 组件 —— Room 内 URI 主题 + 在场 + 定向通知

### 2.1 URI 约定（Room 内命名空间）

```
page/<route>                 # 页面在场：谁在哪个路由（view/edit）
<collection>/<id>            # 业务数据路径（CRUD 应用的资源地址，如 activities/act01）
jobs/<jobId>                 # 任务进度与结果（见 §3）
```

URI 同时是"数据地址"与"主题"——订阅 `activities/act01` = 收这条资源及其子路径的
变更事件；订阅 `page/admin/activities` = 收该页面在场变化。

### 2.2 hub 组件（进程内 builtin，Feature 经 Requires 复用）

| op | payload | 语义 |
|---|---|---|
| `watch` | `{uri}` | 注册订阅（member→URI 集合，**服务端过滤**，hub 内部状态只在 Actor 循环） |
| `unwatch` | `{uri}` | 退订；成员离开 Room 自动清理（Feature.Close/成员离开钩子） |
| `publish` | `{uri, event}` | 发布：只投给该 URI（含前缀）的订阅者——**不走 Broadcast** |
| `here` | `{page, mode}` | 页面在场登记（mode=view/edit），推 page/<route> 在场变化给订阅者 |
| `heartbeat` | `{page}` | 10s 心跳续期；25s 无心跳 = 离开（After 自续期定时器清理，timer 样例同款姿势） |

- 在场载荷：`{identity, mode, at}`——"谁在当前页面查看（view）或操作（edit）"。
- hub 同时向订阅者推"进入/离开/心跳超时"事件，前端页面角落直接渲染在场名单。
- **审批在线通知**（活动管理页有审批）：发布 `publish{uri:"activities/act01",
  event:{kind:"approval_requested",…}}` → 正在看该活动页的人实时收到；
  审批人若在同一 Room 但在别的页面 → hub 定向提醒（`Notify` 给该成员，见下）。
- **审批人不在本 Room** = 超出本期（跨 Room 通知只留给后台任务，见 §3）；
  per-user 全局通道维持 ARCHITECTURE 未决项 #5 挂起，不在本设计。

### 2.3 引擎增量：RoomContext.Notify（Room 内定向单播）

```
Notify(memberIDs []string, env Envelope)
```

- 语义与 Broadcast 同一纪律：只入各成员出站队列，绝不同步写连接；对不存在/已离开的
  成员静默跳过。
- 这是 Broadcast 之后的第二个扇出原语，补齐"消息定向投给某几个进程"；hub 的
  publish/watch/审批提醒都落在它上面。实现 = room.go 遍历 members 命中即 Send，
  约十行。
- CRUD 的标准套路由此闭环：**mutation = call（reply 回发起者）→ 变更事件 =
  publish 到受影响 URI → 只有看着这块数据的页面收到**。删一条数据，全房间无广播。

## 3. 设计二：后台任务 —— gen_server cast 模型（跨 Room 的唯一合法场景）

### 3.1 模型（用户定调：Room=gen_server，任务=另一个进程）

```
客户端                   源 Room（gen_server）              任务执行器（宿主级）
  │  call: 导出报表(reqId)     │                                │
  ├──────────────────────────>│ Feature.Handle:                │
  │                           │   建任务 → jobs.Cast(job, me)  │ ── cast ──> worker goroutine
  │<──── reply: {jobId} ──────│   reply {jobId} 不阻塞 mailbox  │            （脱 mailbox，
  │                           │                                │            禁碰状态）
  │  watch jobs/<jobId>       │        ◄── 进度/完成: ctx.After(0) 回流源 Room mailbox ──┤
  ├──────────────────────────>│ Feature 在 Actor 循环内:        │
  │<──── push: 进度 % ─────────│   publish jobs/<jobId>         │
  │<──── push: 结果 ───────────│   （或 reply 原请求）           │
```

- **cast**：Feature 调 `JobRunner.Cast(spec)` —— 异步，mailbox 立即返回 jobId 继续处理
  其他消息（不阻塞 Room）。
- **回你**：worker 完成/进度 → **`ctx.After(0, fn)` 回流源 Room mailbox**（这是既有
  的合法 mailbox 回注路径，room.go:84-88）→ Feature 在 Actor 循环内拿到结果 →
  publish 到 `jobs/<jobId>` 主题 / reply 关联请求。串行与"唯一写作者"纪律原样保持。
- **Room 看作 gen_server 的完整对应**：call=Envelope reqId；cast=JobRunner.Cast；
  任务完成消息=After(0) 注入 mailbox 的 Actor 消息；worker 崩溃=JobRunner 捕获后
  以失败结果回流（对应 Erlang 的 down 消息）。

### 3.2 JobRunner（宿主级通用件）

- **注册表**：jobId（24 位 base62）、kind、status（queued/running/done/failed/canceled）、
  progress（0-100 + 一行消息）、owner（room+member）、提交/结束时间、错误摘要。
  内存即可；**终态结果可选由 Feature 落 innerdb**（要存档的应用自己决定）。
- **执行**：宿主级 worker goroutine 池（并发度 Options 可调，默认 2）；worker 内禁止
  碰任何 Room 状态——结果只能经 After(0) 回流（plugin.proto 三纪律的宿主版）。
- **进度节流**：worker 汇报频率高于 1/s 时由 runner 合并，避免 mailbox 被 tick 刷爆。
- **取消**：`Cancel(jobId)` → worker context 取消；插件 fn 协作检查 ctx.Done()。
- **Room 自毁边界（诚实）**：源 Room 10 分钟空闲自毁时，其未完 job 被取消（注册表记
  canceled）；已完成结果保留在注册表供任务中心轮询查询（推送通道随 Room 消失，
  轮询兜底）。任务不跨宿主重启（诚实边界，不做持久执行）。
- **子进程插件**：重活在插件自己进程内跑（worker goroutine + recv loop 回流，契约
  既有的宿主版），进度经既有流 UPDATE 帧载荷携带 job 事件——**零新帧型、宿主零感知**。

### 3.3 UI：任务中心（shell 宿主视图）

- 入口：顶栏铃铛（进行中数量角标）+ 任务列表抽屉（进行中/历史，进度条、取消按钮、
  失败原因、`[查看日志]` 跳 Console 的 jobs 来源）。
- 进行中的任务提交后 toast 一次（"已开始导出，完成后通知你"），完成/失败经
  `jobs/<id>` 订阅或 owner 通知弹 toast。
- Console（PLUGIN-CONSOLE-DESIGN §4）来源树加 `jobs` 一支——任务日志与宿主/插件
  日志同一条时间线。

## 4. 判据与反模式

| 场景 | 用什么 |
|---|---|
| 单条 CRUD（删除/改一条） | call：Room 面 reqId reply（或 API 面 POST，无 fan-out 时）——**不广播** |
| 变更要让"正在看这块数据"的人知道 | hub.publish 到资源 URI |
| 页面在场（谁在看/操作） | hub here/heartbeat + watch page/<route> |
| 在线审批提醒（人在本 Room） | publish 资源 URI + Notify 指定成员 |
| 通知不在本 Room 的人 | **本期不做**（未决项 #5 另立） |
| 导出/导入/批处理等 >1s 操作 | JobRunner.Cast + jobs/<id> 订阅 |
| 全房间广播 | 仅"真正的全员事件"（如房间关闭公告）——CRUD 变更不属于此类 |

## 5. 组件落位与切片

| 片 | 内容 | 验收 |
|---|---|---|
| C1 引擎原语 | RoomContext.Notify（room.go 十行）；types 注释更新 | 单测：定向单播命中/静默跳过 |
| C2 hub 组件 | watch/unwatch/publish/here/heartbeat + After 自续期清理；落 `roomillo.plugin.example_innerdb` 作姊妹样例（与 innerdb/timer 同仓三样例），正式化时提升 builtin | CRUD 样例：双连接 watch 同一 URI，删改只推订阅者；页面在场名单实时 |
| C3 JobRunner + 任务中心 | 宿主注册表 + worker 池 + After(0) 回流 + jobs/<id> 主题 + shell 任务中心抽屉 | 导出样例任务：提交不阻塞房间、进度实时、取消生效、Room 自毁后注册表可查 |
| C4 Console 接入 | jobs 来源树分支 | 任务日志与宿主/插件日志同时间线 |

依赖：C1→C2 串行；C3 依赖 C1（Notify 不是硬前置，但 jobs/<id> 推送依赖 C2 的主题
习惯用法——C3 可与 C2 并行，先轮询后推送）；C4 依赖 Console（PLUGIN-CONSOLE-DESIGN P4a）。

## 6. 决策记录（选择 → 驱动 → 证据）

| # | 决策 | 为什么 |
|---|---|---|
| 1 | **1对1 不新增传输**：Room 面 reply 即 call 语义，直接用 | room.go:211 已实现定向回发；单通道铁律禁新通道；缺的是订阅过滤不是请求-应答 |
| 2 | **URI 主题/在场收在 Room 内**，不做跨 Room | 用户定调（2026-10-08）：跨 Room 只留给后台任务；GM 后台场景协作方天然同 Room（同一应用的成员） |
| 3 | 引擎增 **RoomContext.Notify** 定向单播原语 | Broadcast 只有"排除一人"；publish/watch/审批提醒都需要"只给某几人"；与 Broadcast 同一队列纪律，约十行 |
| 4 | hub 作为组件（Requires 复用）而非宿主内建语义 | 订阅状态是编排层状态，归 Actor 循环；宿主保持对 URI 零解释（零知识不破） |
| 5 | 后台任务 = **gen_server cast 模型**：宿主级 JobRunner + After(0) 回流源 Room | 用户定调；复用既有 mailbox 回注路径（room.go:84-88），零新通道零新帧型；结果只在 Actor 循环内落地 |
| 6 | 任务进度走 `jobs/<id>` URI 主题而非专用帧型 | hub 主题机制复用；宿主对 payload 零知识；断线重连后 watch 即恢复进度 |
| 7 | Room 自毁 → 未完任务取消，结果留注册表轮询 | 任务与 Room 生命周期绑定最简（无孤儿任务）；任务中心轮询兜底，推送通道随 Room 消失是可接受的诚实边界 |
| 8 | 审批通知的"离线/跨 Room"部分**不做** | 维持未决项 #5 挂起，等 per-user 通道立项；本期审批人定位在同 Room |

## 7. 登记义务（实施时执行）

1. ARCHITECTURE.md：决策表补一行（Notify 原语 + hub + JobRunner）；未决项 #5 注明
   "范围收窄：跨 Room 通知仅后台任务 cast/reply（COLLAB-DESIGN §3），per-user 通道仍挂起"。
2. sdk/types/plugin.go：RoomContext.Notify 注释与并发纪律（只入出站队列）。
3. PLUGIN-GUIDE.md：增"CRUD/任务套路"小节（§4 判据表收编）。
4. example_innerdb README：姊妹样例 hub 的占位与三档模式第 2 档（混合应用）勾连。
