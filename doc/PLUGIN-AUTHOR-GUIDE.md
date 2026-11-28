# 插件作者入门手册

> 面向：要开发一个新插件的人。读完能在半小时内跑起一个"hello"插件并挂进宿主。
> 前置区别：本文是**作者视角**（怎么写一个插件）；`PLUGIN-GUIDE.md` 是**装配视角**（怎么把现成插件编进发行集）。
> 契约唯一真相：`roomillo-sdk/`（`types` / `spi` / `dynamic` / `channel` / `manifest`）+ 本文的系统能力速查。

---

## 0. 三个心智模型（先懂这个，别的都顺了）

1. **一个插件 = 一种房间类型**。你在 `spi.Register(Recipe{Type:"xxx", ...})` 里声明房间类型，客户端 join 传 `type`，gate 据此建房间、装你的插件 + Feature。所以第一件事是给你的房间起类型名（小写字母开头，`[a-z0-9_]`，≤64）。

2. **Feature 定义"什么是合法写"，Room 保证"什么时候允许写"**。你写两个东西：`Plugin`（持有数据、定义合法操作）+ `Feature`（把一种消息编排成对 Plugin 的调用）。数据只在 Plugin 方法里改，而 Plugin 方法只在 Room Actor 循环里被 Feature 调——所以你自己**不需要加锁**。

3. **后台任务走 `After` 回流，禁止自起 goroutine**。想要定时清理？用 `ctx.After`。想异步？用 `ctx.After(0, fn)` 把工作投回 Actor 循环。这是"Room 是唯一写作者"的结构保证。

---

## 1. 第一步：Local 最小插件（进程内，最先写这个）

Local 形态最简单：插件和 Room 同进程，普通函数调用。适合从零认识整个契约。

```go
// backend/myapp.go —— 一个完整的 Local hello 插件
package myapp

import (
    "github.com/kennyzhong/roomillo-sdk/spi"
    "github.com/kennyzhong/roomillo-sdk/types"
)

// Plugin 持有数据 + 定义合法写。状态只在这被改。
type MyPlugin struct {
    room  types.RoomContext
    value map[string]string
}

func (p *MyPlugin) Name() string { return "myapp" }

// Init 在 Actor 启动前被调，注入 Room 能力句柄。
func (p *MyPlugin) Init(ctx types.RoomContext) error {
    p.room = ctx
    p.value = map[string]string{}
    return nil
}

func (p *MyPlugin) Close() error { return nil }

// Feature 是编排：把 op 分发给 Plugin 的调用。
type MyFeature struct{ p *MyPlugin }

func (f *MyFeature) Name() string { return "myapp" }
func (f *MyFeature) Requires() []string { return []string{"myapp"} }

func (f *MyFeature) Init(ctx types.RoomContext, plugins map[string]types.Plugin) error {
    f.p = plugins["myapp"].(*MyPlugin)
    return nil
}

// Handle 在 Actor 循环内执行。返回 (应答, nil) 会回给发送者；(nil, nil) 表示无直接回复。
func (f *MyFeature) Handle(from string, env types.Envelope) (*types.Envelope, error) {
    switch env.Op {
    case "set":
        var in struct{ K, V string }
        // 用 encoding/json 解 payload（env.Payload 是 JSON 原文）
        // ...
        f.p.value[in.K] = in.V
        // 广播给所有人（exceptID 空 = 含自己）
        f.p.room.Broadcast(env, "")
        return okReply(env, `{"ok":true}`), nil
    case "get":
        return okReply(env, f.p.value), nil
    default:
        return nil, types.NewStatusError(types.ErrCodeUnknownOp, "unknown op "+env.Op)
    }
}

func (f *MyFeature) Close() error { return nil }

// init 注册：import 即注册
func init() {
    spi.Register(spi.Recipe{
        Type:        "myapp",
        DisplayName: "我的应用",
        PluginName:  "myapp",
        FeatureName: "myapp",
        NewPlugin:   func() (types.Plugin, error) { return &MyPlugin{}, nil },
        NewFeature:  func() types.Feature { return &MyFeature{} },
    })
}
```

**要点**（都是踩过的坑）：
- `NewPlugin` 每次调用必须返回**全新实例**（实例随 Room 生命周期创建，不能复用同一个）。
- `Feature.Requires` 声明了依赖的插件名，`Init` 才拿得到——没声明就拿不到（能力边界）。
- 错误用 `types.NewStatusError(code, msg)` 携带错误码穿透到信封；`0-999` 是容器保留码（`types/envelope.go:81-90`），**插件专用码从 1000 起**自己划分区间并登记（见 §7）。
- `Broadcast(env, exceptID)` 的 `exceptID` 空串 = 含所有人；不空 = 排除某人（常见于"除发起者外扇出"）。

---

## 2. 系统能力速查（RoomContext 全部能力）

| 能力 | 签名 | 用途 | 注意 |
|---|---|---|---|
| 房间 ID | `RoomID() string` | 用房间 id 做命名空间/分桶 | 同 id 寻址（room id == doc id） |
| 日志 | `Logger() *slog.Logger` | 带 room/plugin 字段的日志 | 进 Console 总线 |
| 广播 | `Broadcast(env, exceptID)` | 全员扇出 | 只入出站队列，不同步写连接 |
| 定向 | `Notify(memberIDs, env)` | 只投列出的成员 | 不存在/已离开静默跳过 |
| 定时 | `After(d, fn)` | 定时回调回流 mailbox | 禁自起 goroutine 的唯一替代 |
| 身份 | `IdentityOf(memberID)` | 服务端验证过的成员身份 | `from` 是 conn ID，`IdentityOf(from)` 才是真身份 |
| 属主 | `Owner()` | 首个非空身份进入者，粘滞 | 用做 ACL 属主代理 |

**身份铁律**：`Handle(from, env)` 里的 `from` 是**连接流水号**（cN），不是用户名。要做权限/审计/作者展示，必须 `ctx.IdentityOf(from)` 取真实身份（它是 gate 会话/token 验证后注入的，fail-closed）。**不要信任 payload 里客户端自报的 `by` 字段**——这是全插件审计发现的最大共性问题（20+ 插件作者身份都写成了 conn ID）。

---

## 3. Subprocess 形态（需要隔离/动态安装/独立进程时）

Subprocess 插件跑在独立子进程，经单条 gRPC 双向流与宿主通信。代码量和 Local 相近，但契约是另一套（`sdk/dynamic`）：

```go
// backend/handler.go
package myapp

import (
    "github.com/kennyzhong/roomillo-sdk/dynamic"
    "github.com/kennyzhong/roomillo-sdk/spi"
    "github.com/kennyzhong/roomillo-sdk/types"
)

// Handler 每房间一个实例（本房状态的唯一访问者，无需 mutex）
type Handler struct {
    roomID string
    push   dynamic.RoomPusher
    value  map[string]string
}

func (h *Handler) HandleRoom(from string, env types.Envelope) (*types.Envelope, error) {
    // 逻辑同 Local 的 Feature.Handle；广播用 h.push.Push(env)
    // 定向用 h.push.Notify(ids, env)；定时用 h.push.After(d, fn)（流关闭自停）
    return nil, nil
}

// HandleAPI 是可选 API 面（同 Local 的 APIHandler）
func (h *Handler) HandleAPI(id, identity string, body []byte) (int32, []byte) {
    return 404, nil
}

// 每房间一个 Handler —— 结构隔离，跨房状态不可表达
type Factory struct{}
func (Factory) NewRoom(roomID string, push dynamic.RoomPusher) dynamic.Handler {
    return &Handler{roomID: roomID, push: push, value: map[string]string{}}
}

// 流关闭的存档窗口（可选）：写穿型插件通常不需要，内存态插件在这里 flush
func (h *Handler) CloseRoom() { /* 收尾/存档 */ }

// 进程级生命周期（可选）：配置读/开 DB/起 worker；SHUTDOWN 时 Stop 收尾
type Lifecycle struct{}
func (Lifecycle) Init(cfg *dynamic.Config) error { return nil }
func (Lifecycle) Start(ctx context.Context) error { return nil }
func (Lifecycle) Stop(ctx context.Context) error  { return nil }

func init() {
    spi.Register(dynamic.SubprocessRecipe("myapp", "我的应用"))
}
```

```go
// backend/cmd/myapp-plugin/main.go —— 子进程入口（一行装配）
package main

import (
    "github.com/kennyzhong/roomillo-sdk/dynamic"
    myapp "roomillo/plugin/myapp" // 你的包路径
)

func main() {
    dynamic.NewServerFactory("myapp", myapp.Factory{}).
        SetLifecycle(myapp.Lifecycle{}).
        Serve()
}
```

**Subprocess 与 Local 的对应关系**：

| Local | Subprocess |
|---|---|
| `types.Plugin`（持数据） | `dynamic.Handler`（每房一实例，持数据） |
| `types.Feature.Handle` | `Handler.HandleRoom` |
| `ctx.Broadcast` | `RoomPusher.Push` |
| `ctx.Notify` | `RoomPusher.Notify` |
| `ctx.After` | `RoomPusher.After`（流关闭自停） |
| `ctx.IdentityOf(from)` | `RoomPusher.IdentityOf(from)`（同语义，2026-11-23 补） |
| `ctx.Owner()` | `RoomPusher.Owner()`（同语义，INIT 帧下传） |
| `types.APIHandler.Api` | `Handler.HandleAPI` |
| — | `Lifecycle.Init/Start/Stop`（进程级） |
| — | `RoomCloser.CloseRoom`（流关闭存档窗口） |

**身份源已补（2026-11-23）**：Subprocess 的 `RoomPusher` 现在也有 `IdentityOf(memberID)` 与 `Owner()`，语义同 Local 的 `RoomContext`——`IdentityOf` 查"发过消息的成员"的验证身份（未见过返回空，fail-closed 视同匿名）；`Owner` 是房主验证身份（INIT 帧下传，粘滞）。数据来源：宿主侧 `RemoteFeature.Handle` 用 `ctx.IdentityOf(from)` 解析验证身份，随 SYNC_REQ 帧的 `member_identity` 字段下传，插件侧 recv loop 缓存进身份表。新插件照 §2 的身份铁律，用 `push.IdentityOf(from)` 替代 conn ID 作作者/审计。

---

## 4. 前端接入（极轻）

插件前端是任意静态产物（Vue/React/原生/vite 都行），只需三件事：

1. **握手**（协议 v1）：收到 shell 的 `init` 帧后回 `ready` 帧。约 10 行可内联（`example_crud/frontend/index.html` 是无构建内联先例），或用 `@roomillo/shell-client` 的 `connectShell()`。
2. **数据面**：同源直连 `ws://host/ws`（或 desktop 走 `/api/ws-config` 拿 wsBase+ticket），首帧发 `container/join`。
3. **挂载**：静态产物放到 `/apps/<type>/` 下。三种形态：
   - 编译集成：vite `outDir` 直写 `app/internal/webassets/dist/apps/<type>/`；
   - 动态包：`pluginpack` 打包时带 `www/`；
   - 独立 devhost（standalone）：`boot.Handler(opts)` + `opts.ExtraApps` 挂本仓 dist（boot tag 发布后可用，当前后置）。

**握手最小内联**（无构建形态照抄）：

```js
window.addEventListener('message', (e) => {
  const m = e.data
  if (m && m.sys === 'shell' && m.type === 'init') {
    window.parent.postMessage({ v: 1, sys: 'app', type: 'ready' }, '*')
    // m.props 里有 theme/identity
  }
})
```

---

## 5. API 面（可选，大载荷/一次性请求-应答时用）

Room 面适合广播/串行写；一次性请求-应答（导入/导出/快照/元信息）用 **API 面**：

- 路由：`POST /api/plugin/<type>/<id>`，主干统一会话鉴权，身份以 `X-Roomillo-Identity` 头注入（**禁止客户端自报**）。
- 载荷：`[2 字节 type（大端 uint16）][protobuf 消息]`，type 是唯一分发键（`0x0000`=ApiError，`0xFFFF` 保留）。
- 实现：Local 认 `types.APIHandler` 接口（`Api(ctx, id, identity, body)`）；Subprocess 认 `Handler.HandleAPI(id, identity, body)`。
- 样板照抄 gd_editor（`backend/internal/api/router.go` 是 API 面首落地者的标准形态）。

---

## 6. 持久化与存档（D6 写穿为默认）

**哲学**：写穿（每笔写直接落 SQLite）为默认——进程被强杀也不丢数据，`Stop`/`CloseRoom` 只做 flush。**只有内存态插件才需要在 `CloseRoom`/`Stop` 里全量存档**。

三档：
1. **写穿**（推荐）：每笔写直接 `UPSERT`，参考 diwansheets/store.go 或 innerdb/sqlite.go 的 `rtdb(root,path,val)` 表；
2. **防抖单飞 + CloseRoom flush**：高频编辑价高时，`After(500ms)` 防抖单飞 + `CloseRoom` 原子 tmp+rename 落盘（oskar_grid/sky_scaper/blockyard 的标准形态）；
3. **内存态**：随 Room 生灭（纯 demo/展示可接受，重启丢数据）。

目录约定 env 或 `data/<roomID>/`，按 room 维度键控。

---

## 7. 错误码登记

容器保留 `0-999`（`types/envelope.go` 的 `ErrCode*`）。插件专用码从 `1000` 起**划分区间**，避免多插件撞码。建议在插件 README 或 proto 文件头登记自己的区间（如 gd_editor 的 type 表写在 proto 头 = 唯一注册处）。业务错误用 `types.NewStatusError(code, msg)` 穿透。

---

## 8. 附：形态选择速查

| 需求 | 形态 |
|---|---|
| 高性能、崩溃无所谓、编进二进制 | Local |
| 要隔离（不可信第三方）/ 动态安装 / 重依赖不进主二进制 | Subprocess |
| 插件是独立部署的远端服务 | Upstream（Recipe.Upstream） |
| 纯前端无后端 | `backend=none`（Recipe 里 PluginName 空） |

---

## 9. 独立开发（不 clone 主干）

当前状态（2026-11-26）：
- **后端独立编译**已成立：插件仓 `require github.com/kennyzhong/roomillo-sdk v0.0.0-<pseudo>`（module path 已迁移，分支伪版本引用）；开发期本地联调可用 `go.work` 加 `replace github.com/kennyzhong/roomillo-sdk => ../roomillo-sdk` 指向源码。
- **前端独立起步**：内联握手（§4）+ 自己 vite，不需要任何 npm 包。
- **standalone 单飞 devhost**（`boot.Handler` + 插件自带 www）待 boot tag 发布后可用，当前后置。

三档起步依赖：写码编译 → `require github.com/kennyzhong/roomillo-sdk`；standalone 调试 → `require sdk + boot`；前端 → 零 npm 包。详见 `doc/SUBSYSTEMS.md` 与 `ARCHITECTURE.md §4`。