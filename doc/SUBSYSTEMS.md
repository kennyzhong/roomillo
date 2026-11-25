# 系统设计 — 子系统逻辑展开

> 本文档是 `ARCHITECTURE.md` 的**逻辑展开**：ARCHITECTURE.md §1 划定了子系统的**边界与目录**，
> 本文展开每个子系统的**内部逻辑、数据流、关键机制与契约**。结构真相以 ARCHITECTURE.md 为准，
> 逻辑真相以本文为准。两者冲突时以源码为准（引用 `file:line`）。
>
> 面向读者：要给别人开发提供说明与指导的插件作者、宿主维护者、外部协作团队。
> 基线源码：`app/runtime/`、`roomillo-sdk/`（2026-11-23 审计）。

---

## 0. 全景：一个业务请求的完整旅程

```
浏览器 iframe（插件前端）
   │  ① connectShell 握手（postMessage）—— 只握手，不经数据面
   │  ② WS 连 /ws（同源 cookie 或 ?ticket= 直连）
   ▼
gate（连接管理 + 协议入口）gate.go
   │  ③ 升级前鉴权（三路凭证 + scope fail-closed）
   │  ④ 首帧必须是 container/join（{room, type}）
   │  ⑤ 按 type 即时查 spi 注册表 → RoomConfig
   ▼
container（RoomManager.GetOrCreate）
   │  ⑥ 首次则组装新 Room：Provider.Instantiate 插件 → Init → 注入 Feature → Init → 启动 Actor
   │  ⑦ room.Submit(from, env) —— 非阻塞投 mailbox
   ▼
Room Actor（唯一 goroutine，串行）
   │  ⑧ dispatch：按 env.Feature 找 Feature → Feature.Handle(from, env)
   │  ⑨ Handle 内改 Plugin 状态（合法写）→ 用 ctx.Broadcast / Notify / After
   ▼
WSMember（出站泵，每成员一条 goroutine）
   │  ⑩ 入队 → 独立写 goroutine → conn.Write → 回浏览器
```

**三条贯穿全文的不变量**（来自 `types` 契约与 container 实现）：

1. **Room 是唯一写作者**：业务数据只在 Plugin 方法内被改，Plugin 方法只在 Room Actor 循环内被 Feature 调用（`types/plugin.go:9-10`）。这是结构保证，不是纪律。
2. **绝不同步写连接**：`Broadcast`/`Notify`/`reply` 全部只入成员的出站队列，慢消费者丢弃计数，永不阻塞 Actor（`core/member.go:63-73`）。
3. **定时与后台任务走 After 回流 mailbox**：插件不得自起 goroutine 改数据（`types/room.go:34-35`、`room.go:166-170`）。

---

## 1. 子系统总览

| 子系统 | 包 | 职责 | 状态 |
|---|---|---|---|
| container | `runtime/container` | Room Actor + RoomManager + PluginServer（容器的三块） | ✅ |
| gate | `runtime/gate` | WS 连接 + 升级前鉴权 + 首帧路由 | ✅ |
| core | `runtime/core` | WSMember 出站泵（Subscriber 的 WS 实现） | ✅ |
| auth | `runtime/auth` | 会话 + scoped token + LDAP 身份源 | ✅ |
| provider | `runtime/provider` | 插件三形态分流：local / goplugin | ✅ |
| plugininstall | `runtime/plugininstall` | 动态插件安装/卸载/D23 拷包即装 | ✅ |
| proxy | `runtime/proxy` | Upstream 反代（第三形态 Remote） | ✅ |
| jobs | `runtime/jobs` | 宿主后台任务执行器 | ✅ |
| console | `runtime/console` | 日志总线（宿主+插件+Room 单一时间线） | ✅ |
| bootstrap | `runtime/bootstrap` | 组装根：把所有子系统装配成 http.Handler | ✅ |
| sdk/dynamic | `roomillo-sdk/dynamic` | 子进程侧契约（Handler/Factory/Lifecycle/RoomPusher） | ✅ |

---

## 2. container — Room Actor 串行执行域

**文件**：`container/container.go`（门面）、`manager.go`（生命周期）、`room.go`（Actor 本体）。

### 2.1 三层组成

- **`ContainerRoom`**（`container/container.go:12`）= `RoomManager` + `PluginServer`，是 gate 看到的唯一门面。
- **`RoomManager`**：管 Room 的 map 生命周期（GetOrCreate / Get / Destroy / ActiveByType / RoomSummaries）。
- **`PluginServer`**：管插件与 Feature 的注入（`RegisterFeature`、`newRoom` 组装流程）。

### 2.2 Room Actor 的核心机制

`room.go` 的 `room` 结构是整套无锁模型的落点：

- **mailbox**（`room.go:134-135`）：四类消息共用一条队列 —— `msgEnvelope`（业务）、`msgJoin`、`msgLeave`、`msgTick`（定时回调）。join/leave/定时/业务全串行化，这是"无锁"的结构保证。
- **`run()` 是唯一 goroutine**（`room.go:213`）：所有状态变更只发生在这里。
- **`pushMsg` 背压**（`room.go:200-209`）：mailbox 满返回 `ErrMailboxFull`，由 gate 决定限流/拒绝——慢消费者永不阻塞 Actor。

### 2.3 组装流程（首次 GetOrCreate 时）

`manager.go:57-124 newRoom` 严格按序：

1. 建 Room → 逐插件 `Provider.Instantiate` → `Plugin.Init(ctx)`；
2. 注入 Feature → 校验 `Feature.Requires()` 声明的插件都存在（缺失即失败）→ `Feature.Init(ctx, plugins map)`；
3. **能力边界**：Feature 只能拿到自己 `Requires` 声明的插件（拿不到未声明的）；
4. 启动 Actor（`go r.run()`）。

### 2.4 身份与属主（D5）

- `claimOwner`（`room.go:104`）：**首个以非空身份进入的成员**成为属主，粘滞不改选——保护不因创建者离线失效。
- `identityOf` / `refreshIdentities`（`room.go:89-125`）：成员真实身份（`Subscriber.Identity()`）与连接流水号（cN）分离；cN 是连接号，identity 才是审计/展示/定向口径。
- 注意 `Subscriber` 接口本身不带 `Identity`（`types/room.go:11-15`），身份靠 duck-typing 断言 `interface{ Identity() string }`。

### 2.5 空闲回收

`armIdleTimer`（`room.go:327`）+ Manager 注入 `onIdleTimeout`（`manager.go:222`）：最后一个成员离开后宽限期内无人加入则自毁。关键：销毁动作仍需在 Actor 循环内（避免 Close 等 done 的自等待死锁，`manager.go:224-226` 的注释明说了这个坑）。

### 2.6 API 面入口

`RoomManager.Api`（`manager.go:288`）：按 type 找 Recipe → GetOrCreate（**API 访问催生 Room 是登记过的语义**）→ 断言 `types.APIHandler` 并调用 `Api(ctx, roomID, identity, body)`。roomID == doc id（同 id 寻址）。

---

## 3. gate — 连接管理与协议入口

**文件**：`gate/gate.go`。依赖纪律：gate 只引用 container/types/core，不直接引用 plugin（`gate.go:3`）。

### 3.1 升级前鉴权（三路凭证）

`gate.go:67-97`，对齐 FILE-TOKEN-DESIGN §3：

| 凭证 | 场景 | 语义 |
|---|---|---|
| cookie | 浏览器同源 | `auth.FromRequest` |
| `?ticket=` | desktop WS 直连回环 | 会话票据（全权） |
| `?token=` / `?ticket=` 带 scoped JWT | 收窄凭证 | `room:<roomId>:<grade>` 绑房 |

**scope fail-closed**（`gate.go:88-96`）：带 scope 的 token 只放 `room:` 族进数据面；`app:`/`host:console` 一律 401。

### 3.2 首帧铁律

`gate.go:120-124`：首帧必须是 `{"feature":"container","op":"join",...}`，否则回 `ErrCodeBadRequest` 关闭。这是 fail-closed 的第一道门，所有 SDK/前端都遵守。

### 3.3 按 type 即时查注册表

`configFor`（`gate.go:46-61`）：**每次 join 即时查 `spi.All()`**（不缓存）——动态插件安装/卸载免重启生效。同时跳过两类：Upstream 代理插件（数据面在上游）、`backend=none` 纯前端配方（PluginName 为空，无 Room）。

### 3.4 帧上限 4 MiB

`gate.go:111`：`conn.SetReadLimit(4 << 20)`，对齐 cloudillo 04 §2.4——否则 blockyard 等插件的 50KB 快照会被 coder/websocket 缺省 32KB 掐断（注释指认了这个真实坑）。

### 3.5 scoped room token 绑房校验

`gate.go:144-150`：token 的 `roomId` 必须等于 join 的 `room`，否则拒绝——token 只开它被铸造的那扇门。

### 3.6 reply 回显 reqId

`gate.go:165-169`：join 应答必须回显 `ReqID`，否则 SDK 侧 pending 关联不上 → join 超时（注释明说了缺 reqId 的应答会被当孤儿帧丢弃）。

---

## 4. core — 出站基础设施

**文件**：`core/member.go`。职责红线（`member.go:3-8`）：这里的工作池**不得**复用于 Room 消息处理——每 Room 一个 goroutine 的 Actor 语义不可被破坏。

`WSMember`（`member.go:28`）是 `types.Subscriber` 的 WS 实现：

- **每成员独立出站队列**（容量 64）+ **独立写 goroutine**（writePump）——慢消费者绝不阻塞 Room Actor。
- `Send` 队满丢弃并计数（`dropped` 原子计数，观测用），返回 nil（`member.go:63-73`）。
- `Close` 幂等（closeOnce），关 done + conn。

---

## 5. auth — 会话与 scoped token

**文件**：`auth/auth.go`（会话）、`token.go`（scoped token）、`ldap.go`（LDAP 身份源）。

### 5.1 会话（PoC 简化，记录在案）

- 登录 → 随机 256-bit hex 令牌 → `SessionStore.Save` → HttpOnly cookie（`auth.go:63-96,137`）。
- `MemoryStore` 内存态（重启失效），生产换 SQLite + TTL。**PoC 简化已记录**：仅用户名（或 LDAP）、会话无过期、cookie 未设 Secure（上 TLS 补）。
- 三端点：`GET /api/session`（未登录回空身份而非 401，`auth.go:164-168` 注释解释了原因）、`POST /api/session/login`、`POST /api/session/logout`。

### 5.2 scoped token（file-scoped token，已实施 T1-T4）

`token.go` 是云对齐的 HS256 JWT：

- **六 claims** `{iss, sub, scope, iat, exp}`，secret = 进程启动 `crypto/rand` 32 字节内存持有（`token.go:5`）。
- **scope 白名单三族**（`ParseScope`，`token.go:44`）：`app:<type>:<grade>`（upstream 反代）、`room:<roomId>:<grade>`（gate join）、`host:console`（日志流）。白名单外 fail-closed。
- **三条铁律**（`token.go:6-10`）：scope 白名单 fail-closed、只收不放（scoped 不能换更宽 token）、min(请求, 实际)。
- **per-plugin 验签密钥**（`token.go:79-97`）：app 域 token 用目标插件自己的密钥签，上游凭 `installed/<type>/shared_secret` 自验，宿主全量 secret 永不出进程。
- **两阶段选密钥**（`VerifyToken`，`token.go:133-150`）：先未验签读 scope 选钥匙（app=插件密钥/其余=宿主密钥），再验签——读 scope 只是选钥匙，签名校验始终在后。

### 5.3 server / PC 鉴权分叉（可插拔验证源）

server 与 PC 端的**登录验证**分叉，收敛到 `bootstrap.Options.IdentitySource`（一个接口），引擎（bootstrap/auth/container/gate）**完全零分叉**——它只认 `nil`（免密）还是非 `nil`（要验凭据）：

```go
// auth/auth.go:33 —— 可插拔身份验证源
type IdentitySource interface {
    Verify(user, cred string) (bool, error) // true=通过；error=身份源不可用（区别于凭据错误）
}
```

| 形态 | IdentitySource | 登录行为 | 装配位置 |
|---|---|---|---|
| **PC 端（desktop）** | **恒 `nil`**（main 无 identity flag） | 免密，仅用户名（`LoginCred` 无 source 时等价 `Login`，`auth.go:77-87`） | `cmd/desktop/main.go` 从不设 `opts.IdentitySource` |
| **server 端（dev 默认）** | `nil`（`-identity=local` 默认） | 免密，仅用户名 | `cmd/server/main.go` `-identity` flag |
| **server 端（多人生产）** | `auth.NewLdapSource(...)` | 登录先过 LDAP bind 验证再签会话 | `-identity=ldap -ldap-url=... -ldap-bind-dn=...` |

**LDAP 实现**（`auth/ldap.go`）：bind 模板式验证（`BindDN` 里 `%s` = 用户名），**不同步目录、不建用户库、不做组映射**（显示名/组后置按需）。`Verify` 三段语义（`ldap.go:42-66`）：连接失败 → `error`（身份源不可用——不锁死登录但也不放行）；目录明确拒绝 → `(false, nil)`（凭据错误 → 401）；成功 → `(true, nil)`。`ldapEscape` 防 DN 注入（`ldap.go:69-73`）。

**⚠ 安全标注**：server 默认 `-identity=local` 是**免密开放式**——一个公网监听的 server 若不上 LDAP，任何人知道地址即可用任意用户名登录。这是 dev/PoC 默认，**多人生产容器必须 `-identity=ldap`**。会话层（cookie 签发/验证）与 scoped token 层（JWT）两种形态完全共用——分叉只在"登录凭据怎么验证"这一层。

---

## 6. provider — 插件三形态分流

**文件**：`provider/local/local.go`（进程内）、`provider/goplugin/goplugin.go`（子进程）、`proxy/proxy.go`（远端）。门面是 bootstrap 的 `providerRouter`。

### 6.1 三形态

| 形态 | Provider | 机制 | 何时用 |
|---|---|---|---|
| Local | `provider/local` | 进程内普通函数调用，工厂 map | 高性能（rtdb）、崩溃共享 |
| Subprocess | `provider/goplugin` | hashicorp go-plugin 子进程 + 单条 gRPC 双向流 | 需要隔离、动态安装 |
| Upstream | `runtime/proxy` | HTTP 反代到独立服务 | 插件=别团队远端服务 |

### 6.2 Subprocess 的 v3 语义（一进程多 Room）

`goplugin.go:78-94 Instantiate`：附着该类型的**共享子进程**（不存在则拉起），refcount++，返回 per-Room 远程包装。

- **进程生命周期 = refcount**：首 Room 拉起 / 末 Room SHUTDOWN 优雅停机。
- **每流一个 Handler 实例**：INIT 带 room id，插件侧 `HandlerFactory.NewRoom` 每房建一实例——跨房状态不可表达（结构隔离，P0 教训沉淀）。
- **共享进程**（`launchLocked`，`goplugin.go:97-173`）：握手（ProtocolVersion 3）+ 控制流建立（INIT id=""，是 SHUTDOWN 唯一通道）+ Windows Job Object / Linux Pdeathsig 孤儿防护。
- **gRPC 帧上限 16MiB**（`goplugin.go:37` 注释，两端一致）——容纳大载荷导入。
- **Rebind**（`control.Rebind`，`goplugin.go:354`）：崩溃按类型集体重连，代际号防重复 launch。

### 6.3 providerRouter（bootstrap 内）

`bootstrap.go:841-881`：按 `Recipe.Subprocess` 分流到 goplugin 还是 local；`Instantiate` 统一入口。

---

## 7. sdk/dynamic — 子进程侧契约

这是**插件作者在 Subprocess 形态下唯一需要懂的包**（`roomillo-sdk/dynamic/dynamic.go`）。

| 契约 | 作用 | 关键点 |
|---|---|---|
| `Handler` | 每房业务处理面 | `HandleRoom(from, env)` / `HandleAPI(id, identity, body)` |
| `HandlerFactory` | 每房建一个 Handler | `NewRoom(roomID, push)` ——结构隔离 |
| `RoomPusher` | 房间作用域推送 + 身份源 | `Push` / `Notify` / `After`（流关闭自停）/ `IdentityOf` / `Owner`（2026-11-23 补） |
| `RoomCloser` | 流关闭收尾 | `CloseRoom()`（存档窗口） |
| `Lifecycle` | 进程级生命周期 | `Init/Start/Stop` + SHUTDOWN 帧 |
| `Serve` | 主循环 | `dynamic.NewServerFactory(...).SetLifecycle(...).Serve()` 一行 |

**并发契约**（`dynamic.go:20-21`）：每流一个 recv loop、每流一个 Handler 实例——本房状态的唯一访问者（无 mutex）；跨房状态互不可见由 Factory 结构保证，不靠插件自觉。

---

## 8. plugininstall — 动态安装

**文件**：`plugininstall/install.go`、`drop.go`。装配见 `bootstrap.go:142-171`。

- `installed/` 扫描即注册表（`Scan()`，D4 合格注册、不合格隔离）。
- **D23 拷包即装**：`origin/` 目录 + exe 同级散落压缩包 → 自动装进 installed/，成功归档 origin/installed/、失败 origin/failed/（`bootstrap.go:163-171`）。
- manifest 严格解析（未知字段拒绝 = fail-closed，`manifest/manifest.go`）。
- **动态安装插件仍必须 Subprocess**（D1 约束：Go Windows 无运行时加载）——这决定了形态分流的边界。

---

## 9. proxy — Upstream 反代

**文件**：`proxy/proxy.go`。装配见 `bootstrap.go:102-139`。

- `Recipe.Upstream != ""` → 数据面整树（或 ProxyPrefixes 子前缀）反代到独立服务。
- 身份按 `Permissions.Identity` 分级注入；T2 per-plugin 密钥首次遇到该 upstream 类型时生成落盘 `installed/<type>/shared_secret` 供上游自验（`bootstrap.go:110-129`）。
- 铁律：nginx/反代永远只准反代到 Go 二进制，数据面必须穿过鉴权链。

---

## 10. jobs — 后台任务执行器

**文件**：`jobs/jobs.go`。装配见 `bootstrap.go:177-243`。

- `JobsWorkers>0` 才启用任务面；注册表 + worker 池 + 取消（cancel）。
- 后台任务设计（COLLAB-DESIGN §3）：`cast → 宿主 JobRunner → After(0) 回流源 Room mailbox`（零新通道零新帧型）。
- 三个演示端点 `/api/jobs`、`/api/jobs/{id}`、`POST /api/jobs/demo`，全部过会话鉴权。

---

## 11. console — 日志总线

**文件**：`console/console.go`。装配见 `bootstrap.go:85-88`。

- 宿主日志 + 插件/Room 日志 + 子进程 stderr **汇入单一时间线**（容量 20000 环形）。
- `MultiHandler`：原输出不动 + 总线镜像。
- 流式端点 `GET /api/console/ws`（与 gate 同型三路凭证），SSE 已废改独立 WS（用户定调"流式统一 WS 家族"）。

---

## 12. bootstrap — 组装根

**文件**：`bootstrap/bootstrap.go`。`BuildHandler(log, static fs.FS, opts) http.Handler` 是唯一入口（`cmd/server`、`cmd/desktop` 都只调它）。

**装配顺序**（这是"子系统如何串起来"的权威答案）：

```
console.New(总线)
→ buildProvider（providerRouter = local + goplugin）
→ container.NewContainerRoom（Rooms + Plugins）
→ Rooms.SetIdleGrace(10min)
→ auth.Manager（会话 + 可选 LDAP）
→ proxy（Upstream 反代 + per-plugin 密钥）
→ plugininstall（DynamicDir 非空时：扫描 + D23 拷包即装）
→ jobs.Runner（JobsWorkers>0）
→ 路由注册：sessions 三端点 / /ws(gate) / /healthz / /api/* 兜底 / ws-config / Console WS / 静态前端
```

---

## 13. server vs desktop 形态分叉（"模式即二进制"）

`ARCHITECTURE.md` 的铁律"模式即二进制"——server 与 desktop 是两个 main、无运行参数切换。两形态的**全部差异**收敛到各自 main 对 `bootstrap.Options` 的装配，`BuildHandler` 零分叉。差异总览：

| 维度 | server | desktop | 落点 |
|---|---|---|---|
| **登录验证** | `-identity=local`（免密）或 `-identity=ldap`（验凭据） | 恒免密（无 flag） | `IdentitySource`（§5.3） |
| **网络监听** | `:8090` 公网（`http.ListenAndServe`） | `127.0.0.1:0` 回环随机端口 + Wails assetserver 反代 | `cmd/*/main.go` |
| **WS 连接** | 同源 cookie 直连 | 回环直连 + `?ticket=`（assetserver 不支持 upgrade） | `Options.WSBase` + `/api/ws-config` |
| **插件 exe 定位** | 宿主 exe 旁 `plugins/` | pluginbundle 内嵌 → 首启释放 `%LOCALAPPDATA%/roomillo/plugins` | `Options.ExeDir` |
| **动态安装区** | 工作目录 `installed/` | `%APPDATA%/roomillo/installed`（UserConfigDir，Roaming 语义） | `Options.DynamicDir` |
| **前端产物** | webassets embed | 同左（同一 `webassets.FS()`） | `BuildHandler(log, static, opts)` |

**核心设计结论**：两个 main 只在"装配"不同，`bootstrap.BuildHandler`、`auth`、`container`、`gate`、`provider` 全部零形态分叉。这是 §5.3 鉴权分叉同一原则在全部维度的推广——**形态差异 = Options 装配差异，引擎不感知**。

---

## 14. 形态分流决策表（给插件作者）

| 你要的 | 选 | 理由 |
|---|---|---|
| 高性能、崩溃无关紧要、编译进宿主二进制 | **Local** | 进程内函数调用零开销 |
| 需要隔离（第三方不可信）、动态安装、或重依赖不想进主二进制 | **Subprocess** | go-plugin 子进程 + 单 gRPC 流 |
| 插件本身就是独立部署的远端服务 | **Upstream** | 反代 + scoped token 验签 |
| 编译集成的 Local/Subprocess 之外的动态包 | **必须 Subprocess** | Go Windows 无运行时加载 |

---

## 15. 数据面 vs API 面的分工

| | Room 面（WS Envelope JSON） | API 面（POST /api/plugin/type/id） |
|---|---|---|
| 承载 | `/ws` + join + Submit mailbox | 单条 gRPC 流的 API_REQ/API_RESP（或进程内 Http） |
| 适合 | 需广播/串行写/Actor 内合并 | 一次性请求-应答、大载荷、无 fan-out（导入/导出/快照） |
| 载荷 | Envelope JSON（ctype 0/1/2） | `[2字节 type][protobuf]` 透明转发 |
| 身份 | submit 的 `from`（conn ID）+ IdentityOf | 主干注入 X-Roomillo-Identity 头 |

判据（ARCHITECTURE.md §4.5）：需要广播/串行写 → Room 面；一次性请求-应答、大载荷 → API 面。同 id 寻址（room id == doc id）。