# DYNAMIC-PLUGINS-PLAN — PC 端双模插件发布：编译集成 + 动态安装（方案设计 2026-10-08）

> **本文档是什么**：双模插件发布的方案设计（用户需求：PC 端既支持"随主程序编译集成的插件"，
> 也支持"用户经 shell 插件管理页面上传压缩包、自由加入的插件"）。结构规范以 ARCHITECTURE.md
> 为唯一真相；wire 契约以 cloudillo-reference 为准绳；本文是方案提案，落地时按 §9 登记义务回填
> ARCHITECTURE.md / PLUGIN-GUIDE.md / cloudillo-reference 08 §7。
>
> 现状基线：装配制（编译期 genregistry → blank import → init 注册，PLUGIN-GUIDE §1）、
> 三形态 Provider（Local/goplugin/Upstream 留位）、单条 gRPC 常驻双向流（sdk/proto/plugin.proto）、
> Room 空闲自毁已落地（2026-10-07，末成员离开 10min）。slg_hex_map / slg_perf_catch / gd_editor
> 现为 UI prototype（backend stub），均进程内 Local 形态。

---

## 1. 目标与非目标

**目标**

1. PC（desktop）端交付物保持单执行文件：内置插件开箱即用（编译集成），用户可选装动态插件。
2. 用户通过 shell 内置的**插件管理页面**上传插件 zip → 解压安装 → 入口自动出现（/api/apps），
   无需重启宿主；卸载/更新同样在页面完成。
3. 两种模式共享同一套 types.Plugin/Feature/Room 架构与同一条 gRPC 流协议——差异只在
   **Recipe 的来源**（编译期 init vs 运行时 manifest）与 **exe 的来源**（pluginbundle 内嵌释放 vs 安装目录）。

**非目标（本期不做）**

- 插件市场/在线仓库、自动更新检查；
- **进程内动态加载**（Go 在 Windows 无运行时 dlopen，ARCHITECTURE 决策 #4 同因——动态插件唯一形态是子进程）；
- 签名校验（P6 后置，见 §8）；
- 服务器多用户部署默认开启动态安装（安全默认关闭，见决策 D8）；
- 热更新运行中的插件进程（更新 = 等待 Room 空闲后替换，不做进程内 reload）。

## 2. 现架构接缝盘点（改造就落在这六个点上）

| # | 接缝 | 现状 | 动态化需要什么 |
|---|---|---|---|
| S1 | `sdk/spi.Recipe`（spi.go:22） | Type/DisplayName/PluginName/FeatureName + NewPlugin/NewFeature + Subprocess 契约（Handshake/NewRPCStub/NewRemote） | 运行时安全注册/注销（`Register` 现为 init-only + 冲突 panic）；exe 路径来源字段 |
| S2 | `runtime/provider/goplugin`（goplugin.go:59） | `exe = exeDir/<PluginName>.exe` 硬编码；Handshake/stub/remote 全部来自 Recipe，宿主零插件知识 | Recipe 增 `ExePath`（空 = 走 exeDir 默认）；其余不动 |
| S3 | `runtime/bootstrap` + `runtime/gate`（bootstrap.go:162、gate.go:40） | `buildProvider` **启动期快照** Subprocess 集合；gate 的 recipes map 同为**启动期快照**（动态注册的 Type join 不可达）；/api/apps 与 /api/plugin 已即时读 `spi.All()` | 两处快照都改即时查（或注册钩子）；gate 同时加 backend:none 跳过分支（镜像既有 Upstream 分支 gate.go:42） |
| S4 | `bootstrap.BuildHandler(static fs.FS)` | 前端 = 单一 embed FS（shell/ + apps/） | apps 子树支持 overlay：动态目录优先、embed 兜底 |
| S5 | `internal/pluginbundle`（bundle.go） | desktop 内嵌 exe 释放到 `UserCacheDir()/roomillo/plugins/`（平铺，随宿主更新覆盖） | 与用户安装区**分目录**，避免升级互踩 |
| S6 | 流协议 pluginv1（plugin.proto） | Frame{plugin,type,payload,req_id,err_code,id,identity}；type = INIT/SYNC_REQ/SYNC_RESP/UPDATE/BROADCAST/PING/PONG/API_REQ/API_RESP；payload 不透明 | **零改动**：Room 面走 SYNC_REQ/SYNC_RESP（payload = Envelope JSON 原文），API 面本就字节透传 |

## 3. 对外部 AI 建议的对齐与纠偏

| 参考建议 | 处置 | 理由 |
|---|---|---|
| 双模式定位表（编译集成=Local、动态=gRPC 子进程） | **采纳** | 与现架构三形态完全吻合；进程内动态加载在 Go/Windows 不可行 |
| 插件包 zip + plugin.json + 分平台入口 + staging/installed 两级目录 | **采纳**（改字段） | 结构对；字段裁剪见下 |
| plugin.json 的 `methods` ID 映射、`protocol:"grpc"`、`method:"dispatch"` | **丢弃** | 与"宿主零知识"冲突：我们的流协议帧型由 sdk/proto 定死，宿主从不解释方法表；方法分发完全归插件 recv loop（单 gRPC 流铁律） |
| `capabilities` | 简化为可选展示标签 | 宿主不做依赖检查（依赖检查=插件自己 Requires 语义，动态形态无编译期注入面） |
| `min_host_version` | 采纳 | 安装期 fail-closed 校验（宿主版本号从构建注入） |
| `manifest.sig` 签名 | **后置 P6** | PoC 内部 GM 工具，密钥管理体系成本 > 收益；PC 端信任模型=用户显式上传（与装任意 exe 同级） |
| 安装流程 staging → 校验 → 原子移动 → Reload 注册 | **采纳**（去掉"Reload()"这个不存在的 API 名） | 对齐为 `spi.RegisterDynamic` + 即时注册表查询；无需重启宿主 |
| 卸载前检查活跃 Room | **采纳** | 复用 Room 空闲自毁；引擎加一个"按 type 查活跃 Room"的只读接口 |
| 更新流程（版本号比较 → 停旧 → 替换 → 重注册） | **采纳**（版本比较限三段 semver） | |
| Gate 内部端点接收上传 | **采纳**（改路由名） | 管理面路由集中注册于 bootstrap（端点注册不变式），走会话鉴权 + §3.12 封套 |

## 4. 核心决策（选择 → 驱动 → 证据/约束）

| # | 决策 | 为什么 | 证据/约束 |
|---|---|---|---|
| D1 | 动态插件的**计算形态唯一 = 子进程**（goplugin）；纯前端（无后端）为静态形态，见 D11 | Go 无 Windows 运行时插件加载；子进程还提供崩溃隔离与 per-Room 实例语义 | ARCHITECTURE 决策 #4；goplugin 每 Room 独立进程 + rebind 已验证 |
| D2 | **宿主零知识保持**：一次性实现"通用外挂件"（GenericRemotePlugin / GenericRemoteFeature / 通用 RPCStub），按 manifest 参数化；Room 面 = Envelope 原文透传（SYNC_REQ/SYNC_RESP payload=Envelope JSON），API 面零改动（已字节透传） | 动态插件没有编译进宿主的 Feature/Core 代理；而流协议 payload 本就不透明（plugin.proto:35），透传不需要新帧型。代价：动态插件**不能用**编译期 Feature 的强类型编排（如 Feeder 合并），一切编排必须在插件 recv loop 内完成——这正是既有并发契约 | 单 gRPC 流铁律（plugin.proto 头注释三条纪律）；D1b API 面已验证"字节透传+插件内 router"模式 |
| D3 | **manifest = Recipe 的序列化投影**：plugin.json 只含元信息+入口+版本，无方法表；约定 PluginName=FeatureName=Type（信封路由即 type） | Recipe 的函数字段无法序列化，动态形态由通用件填补；方法自描述会诱导宿主解释、违反零知识 | spi.go Recipe 结构；Envelope.Feature 路由 |
| D4 | **状态即目录**：installed/ 目录扫描即注册表，无 DB/无清单文件；启动时扫 → 逐个校验 → 注册；卸载=删目录 | 目录即真相，崩溃一致性好（安装用临时目录+原子 rename）；不引入存储依赖 | cloudillo manifest 编译期固化（其 01）——我们这是**超出 cloudillo 的新能力**，协议类不冲突，登记见 §9 |
| D5 | exe 解析：`Recipe.ExePath` 字段（动态必填；空 = `exeDir/<PluginName>.exe` 现状不变） | 最小改动，provider 逻辑零分叉 | goplugin.go:59 |
| D6 | **注册表运行时化**：`spi.RegisterDynamic(Recipe) error`（冲突返回 error 而非 panic——安装期用户可见）+ `spi.Unregister(type)`；bootstrap 的 providerRouter/Subprocess 快照改即时查；container/gate join 路径确认即时读 `spi.All()` | panic 只该在构建期（registry-probe）；运行时冲突要变成"安装失败"的友好错误。即时查询后**安装无需重启宿主** | spi.go:62 panic 语义；bootstrap.go:164 快照 |
| D7 | 前端资产 = **overlay FS**：`/apps/<type>/` 先查 `installed/<type>/www/`，再查 embed；入口 HTML no-cache 沿用 | bootstrap 收 fs.FS 参数、不感知 embed（bootstrap.go:43），overlay 是纯 FS 组合，引擎零改动 | appsHandler 伺服逻辑不动 |
| D8 | **管理面默认 desktop-only**：`Options.EnableDynamicInstall`；server 形态默认关（显式开启才挂路由）。**2026-10-10 修订（用户定调"默认是动态的，可以关闭动态"）：server 默认翻转为开**——`-dynamic` 旗标默认 true，`-dynamic=false` 关闭（管理面整个不注册）；RCE 面收敛转由会话鉴权 + 管理面门槛（§14 admin 组）承接 | 原判断：多用户服务器上"上传可执行文件"= RCE 面。修订考量：单机/自用部署动态是主形态，默认关造成的"起服忘带旗标=插件消失"困惑实测反复发生；真多人 server 部署时以 `-dynamic=false` 收面 + admin 组门槛（评审拾遗 §14）补防 | nginx 铁律同源思维：一切数据面穿鉴权链；此处鉴权挡不住"恶意负载本身" |
| D9 | 目录分区：bundled（pluginbundle 释放区，随宿主更新覆盖）与 installed（用户安装区，跨宿主更新保留）**物理分开** | 宿主升级重释放 bundled exe 会覆盖/混淆用户文件 | bundle.go Extract 同名同尺寸跳过逻辑 |
| D10 | 签名后置（P6 可选），manifest v1 预留 `signature` 字段但不校验 | 见 §3 签名行 | |
| D11 | **前端与后端正交**（2026-10-08 用户定调"至少支持纯前端"）：manifest 增 `backend` 字段（`none` / 内置引擎名 / `subprocess`），www 与 backend 互相独立——纯前端包（npm run build 交付物）、headless 包、全栈包三种都合法 | 大量交付物就是静态 SPA；正交化后"三档使用模式"变成安装向导里的一个单选 | 三档模式讨论（example_innerdb README） |
| D12 | **backend 可绑定内置引擎**（如 `"backend":"innerdb"`）：动态 Recipe 填 PluginName/FeatureName 指向 builtin 注册名，容器按名复用工厂——**零引擎改动** | gate/manager 按 FeatureName 从 spi 表回落查工厂（gate.go:48、manager.go:88-95），provider 按 PluginName 走工厂 Instantiate，全部现成；纯前端应用由此直接获得协作/存档能力 | example_innerdb"纯数据应用照抄接线"的机制化 |
| D13 | **无 manifest 的 zip 可安装**（按纯前端假设）：探测 index.html → 自动生成 id（`app_`+8 位 base62）与随机显示名，向导内**可编辑**后落 manifest 走标准安装；包内检测到 exe 只警告不执行 | 用户定调"没有 plugin.json 也支持，自动生成 app id、名字随机可改"；fail-closed：未声明的 exe 永不运行 | 信任模型同 D10 签名行 |
| D14 | **Upstream 第三形态落地 = 宿主内建反代**（internal/proxy，httputil.ReverseProxy），不是 nginx | 铁律"nginx 只准反代到 Go、一切数据面穿过鉴权链"——反代必须长在宿主内（会话鉴权后转发）；"类似 nginx 的动态管理"由动态注册表承担（注册表即路由表）；gate.go:42 既有 Upstream 跳过分支（"HTTP 面由 proxy 层接管"）就是为今天留的 | ARCHITECTURE §3 铁律 + 决策 #6；spi.go:32 Upstream 字段 |
| D15 | **URL 透明默认 strip-prefix**（`/apps/<type>/activities` → 上游 `/activities`，去掉 app id），同时透传 `X-Forwarded-Prefix`/Proto/Host；兼容矩阵 L1 相对路径=零改动、L2 可配 base=改配置、L3 读转发头=框架支持、L4 硬编码绝对根路径=不可适配 | 用户诉求"前端 url 不变、对 url 透明"：strip-prefix 让应用视角路径原样；L4 唯一出路是子域名（cloudillo cl-o.<租户> 模式），需要 DNS+证书，**server 形态后置可选**、PC 形态不可用 | cloudillo-reference S1 §1（app 域 ServeDir permissive 模式） |
| D16 | **Upstream 自带后端两种鉴权模式**：自带鉴权（roomillo 只当壳+入口，iframe 里是应用自己的登录）与信任宿主（upstream 不可绕过宿主直连，注入 `X-Roomillo-Identity`，与 D1b API 面同款；剥 roomillo 会话 cookie 不转发） | 用户诉求"允许应用不走我们的后端"；fail-closed：信任头的上游必须网络层保证不可绕过（PC=localhost 天然成立，server=内网隔离），否则头可伪造 | ARCHITECTURE §4.5 身份注入约定 |
| D17 | **manifest-only 注册**（最轻插件形态）：无 zip，管理页表单（type/名称/upstream URL/鉴权模式/前缀策略）→ 服务端生成 manifest → RegisterDynamic；路由即注册表，动态增删 | 独立部署的应用连包都不用打——"作为插件只是一个壳"的极致形态；与 §5.4 无 manifest 包同属"向导生成 manifest"家族 | D13 同族 |
| D18 | **upstream 从"形态"降级为"可叠加能力"（修订 D14 的"无 Room"语义）**：backend 决定 Room 形态（none/innerdb/subprocess），`upstream` URL + `proxyPrefixes` 是可选叠加的反代能力——**F4 混合形态**（完整 room+plugin rpc + 部分自建后端）由此合法：join 正常 + `/apps/<type>/<prefix>/**` 反代自建服务 | 用户 2026-10-09 定调四形态分类；gate 的 Upstream 跳过分支改为"仅无 Room 形态才跳过" | gate.go:42 分支细化 |
| D19 | **微信小程序式集中授权**：manifest 增 `permissions` 声明（identity 粒度 / network 出口白名单 / storage / jobs），安装向导"权限节"逐项展示并确认；执法点分层——L1 声明+展示（本期）、L2 宿主可执法处强执法（反代出口白名单、identity 注入分级，本期）、L3 subprocess 出站强隔离（**宿主层不可行**，后置 OS/容器层——微信有 OS 级沙箱我们没有） | 用户定调"外在连接需要集中授权（微信小应用模式）"；诚实边界：PoC 信任模型下 subprocess 是全功能进程，宿主只能声明审计不能断网 | §11.3 信任头不可绕过原则 |
| D20 | **身份源可插拔（落点在 auth 装配点，不做 Room 插件）；LDAP 仅做客户端**——`Verify(user, cred)` 对目录 bind 验证即完成登录授权，**不同步目录、不建用户库、不做组映射**（显示名/组后置按需）；server 形态（多人容器）登录必须过 LDAP，PC 形态默认自输入用户名（现状）、可配置改用 LDAP；登录端点扩展密码字段；反代身份注入按 permissions.identity 分级（id / profile） | 用户 2026-10-09 收窄定调"我们只是 LDAP 的客户端"；**登录先于任何 Room**，LDAP 放 Room 插件体系在生命周期上不成立——auth 装配点可替换 provider（对外叙述仍是"身份源插件"） | runtime/auth SessionStore 接口既有缝 |
| D21 | **proxy 观测分层**：ERROR/不可达 → Console 总线常驻（进 ring）；**全量访问日志默认关**，管理页"上游访问日志"开关（本机偏好）打开后经 SSE 活跃订阅直推（不进 ring，防刷爆）；管理页 upstream 行加健康视图（计数器/最近错误） | 用户定调"代理信息设置里开 debug 或单独选项、输出到 Console、要有管理查看页"；访问日志是高频流，ring 只留错误才能保诊断价值 | PLUGIN-CONSOLE-DESIGN §4.4 ring 策略 |
| D22 | **存量应用两 main 布局为受支持标准形态**：核心 internal/ 零 sdk 依赖 + 壳（cmd/plugin + adapter）sdk-coupled——"插件是个壳"指 cmd/plugin 层；F3/F2/F4 三路径按改造量选型；壳内不共享状态（核心内部并发是黑盒） | 用户 2026-10-09 git 管理发现"插件不能独立于插件系统开发"；容器只是承载方式之一，存量 go backend + vue/react 必须能低代价融入；壳依赖 sdk 不可避免（它就是协议适配层） | §13；PORTING-NOTES 三分类策略 |
| D23 | **拷包即装（drop 目录监视）+ 内置精简可配置**（2026-10-12 用户定调）：①压缩包（zip/tar/tar.gz/tgz/rar）拷入 `origin/`（exe 同级固定目录）或 exe 同级，轮询 5s 自动装进 installed/；**不可重复安装**（同 Type 已装/已注册 → 跳过归档，ErrExists 哨兵归一 spi 冲突）；成功/已装归档 `origin/installed/`、失败 `origin/failed/`（原因进 Console）。②**内置集精简为系统级**（plugins.lock 默认态 = ui-template + innerdb/timer 内置引擎——F1+引擎插件绑定的 Feature 引擎必须随宿主）；6 个 subprocess 插件转动态（`make packages` 打包 origin/）；**内置集的配置 = plugins.lock**（改 lock + make gen + 重编），开发全量 = `make gen-all`/`PLUGINS=`。③Scan 语义修正：动态目录与已注册插件同 Type = 配置重叠 → **跳过不隔离**（隔离是坏包语义） | 普通用户不应会走管理页上传流；"起服忘带旗标/目录不对=插件消失"类困惑的彻底解；gen-all 的 DEV_PLUGINS 续行 TAB 会把 -plugins 值在 shell 拆散（单行定义） | D8 修订（默认开）；§7 精简 lock；Makefile packages/gen-all | 用户定稿 |

## 5. 插件包格式 v1

### 5.1 zip 布局（根目录即包根，禁止外层目录包装）

```
slghexmap-0.1.0.zip
├── plugin.json              # 可选（无 manifest 见 §5.4，按纯前端假设安装）
├── slghexmap-plugin.exe    # 当前 GOOS 入口（仅 backend=subprocess 需要）
├── slghexmap-plugin        #   （Linux/macOS，可选存在）
└── www/                    # 前端构建产物（vite outDir，base=/apps/<type>/）
                            # 可选：backend≠none 且无 www = headless；
                            # backend=none 且有 www = 纯前端（D11 正交化）
```

### 5.2 plugin.json

```json
{
  "type": "slg_hex_map",
  "display_name": "SLG 六边形地图",
  "version": "0.1.0",
  "backend": "subprocess",
  "protocol_version": 2,
  "min_host_version": "0.1.0",
  "entrypoints": {
    "windows": "slghexmap-plugin.exe",
    "linux": "slghexmap-plugin",
    "darwin": "slghexmap-plugin"
  },
  "www": "www",
  "capabilities": [],
  "signature": null
}
```

字段规则：

- `type`：`^[a-z][a-z0-9_]{0,63}$`，全局唯一（对编译集成 + 已安装双查）；PluginName=FeatureName=type（D3 约定）。
- `backend`（D11/D12）：`"subprocess"`（包内有 exe，走通用透传契约）| `"none"`（纯前端，join 一律拒绝，无 Room）| 内置引擎注册名（如 `"innerdb"`，Recipe 的 PluginName/FeatureName 指向该 builtin，按名复用工厂）| `"upstream"`（D14：应用独立部署自带后端，宿主内建反代，无 Room）。缺省：包内有当前 GOOS exe → `subprocess`，否则 `none`；manifest 带 `upstream` URL 字段时 → `upstream`。
- `protocol_version`：与 go-plugin `Handshake.ProtocolVersion` 同源（现值 2）——**变协议必须升版本**，旧 exe 与新宿主握手期响亮失配（PLUGIN-GUIDE 坑 #2 复用）；仅 backend=subprocess 时必填。
- `min_host_version`：三段版本，安装期比较；宿主版本号由构建注入（`-ldflags "-X ..."`）。
- 未知字段**拒绝**（fail-closed，防拼写静默失效）；`signature` 保留字段、当前必须为 null。
- 安装校验清单（全部 fail-closed）：manifest 可解析且字段合法 / entrypoints 含当前 GOOS 且文件在包内（仅 backend=subprocess）/ backend=none 时 www 存在且含 index.html / zip 条目路径禁 `..` 与绝对路径（zip-slip）/ 解压总大小上限（默认 256MiB）/ type 冲突 / protocol_version 匹配 / min_host_version 满足。

### 5.4 无 manifest 包（自动生成，D13）

没有 plugin.json 的 zip 按**纯前端假设**安装，向导内自动补全：

1. **入口探测**：zip 根有 index.html → www=根；否则扫一层子目录（dist/、build/ 等常见构建目录名）取含 index.html 的目录；都找不到 → 拒绝并展示包内容清单。
2. **自动生成**：`type = "app_" + 8 位随机 base62`、`display_name = 随机名`（从形容词+名词池取，如"琥珀看板"），version 固定 "0.1.0"、backend 按探测结果定（有 exe → 警告"检测到可执行文件但无 manifest，已按纯前端安装，后端不会运行"；用户可在此改选 backend=内置引擎名）。
3. **可编辑**：向导预览步骤（PLUGIN-CONSOLE-DESIGN §3.2）里 id 与名称均可改，改完冲突检查通过才允许继续。
4. **落盘即标准包**：确认后服务端把生成的 plugin.json 写进包根，之后与声明式包走完全同一条安装/卸载/更新路径（无特例分支）。

### 5.3 目录布局（desktop）

```
UserCacheDir()/roomillo/
├── plugins/          # pluginbundle 释放区（编译集成子进程 exe，随宿主更新）——现状不动
├── installed/        # 动态安装区（用户数据，跨宿主更新保留）
│   └── slg_hex_map/
│       ├── plugin.json
│       ├── slghexmap-plugin.exe
│       └── www/
└── staging/          # 上传/解压中转（安装失败即整目录废弃）
```

## 6. 管理面 API（bootstrap 集中注册，会话鉴权，§3.12 JSON 封套）

| 方法+路由 | 说明 |
|---|---|
| `GET /api/plugins` | 全量列表：编译集成（source=builtin）+ 已安装（source=dynamic，含 version/path/installed_at），供管理页与 /api/apps 区分来源 |
| `GET /api/plugins/{type}` | 详情：manifest + 安装状态 + 活跃 Room 数 |
| `POST /api/plugins/{type}/rename` | **装后改名**（D13 补充，2026-10-10）：编辑动态插件 manifest 的 display_name（白名单字段——仅身份展示，不触形态/入口/权限）+ 重注册（无 Room 形态秒生效）；UTF-8 非法字节拒绝（fail-closed，不静默替换）。与侧边栏本机标签（P7）分层：manifest 名全局，标签本机 |
| `POST /api/plugins/install` | multipart zip 上传（无 manifest 包可附带 `meta` 表单字段：id/name/backend，服务端生成 manifest 落包）→ 校验 → 原子落位 installed/<type>/ → RegisterDynamic → 返回 manifest。**同 type 重装 = 409**（先卸载再装，保持幂等简单） |
| `POST /api/plugins/{type}/uninstall` | 活跃 Room 检查（有则 409 + 列出 room id）→ Unregister → 杀子进程（goplugin.Close by-name）→ 删目录 |
| `POST /api/plugins/{type}/update` | 上传新 zip → 同套校验 + 版本必须大于现装（三段 semver）→ 等价"卸载+安装"（目录替换原子化） |

- 上传体积上限沿用 8MiB 量级起评（API 面先例），上限值进 Options（PC 端默认 256MiB，覆盖 zip 体）。
- 404/409/413/401 走统一封套；**恶意输入只报类别不回显内部路径**。

## 7. 四个流程时序

**安装**：页面选 zip → POST install → 写 staging/<uuid>/ → 解压+校验清单（§5.2）→ rename 为 installed/<type>/（原子）→ `spi.RegisterDynamic(Recipe)`（失败即回滚目录）→ 管理页与主页入口即时出现（/api/apps 即时读注册表，无需重启）。

**启动扫描**：bootstrap（EnableDynamicInstall=true 时）在 buildProvider 前扫 installed/ → 逐包校验 → 合格注册、**不合格隔离**（rename `installed/<type>` → `installed/<type>.invalid` + 启动日志响亮 WARN，不阻塞宿主启动——坏插件不能砸掉整个应用，fail-closed 体现在"拒绝加载"而非"拒绝启动"）。

**卸载**：检查该 type 活跃 Room（cs.Rooms 只读查询，引擎加 `ActiveByType(type)`）→ 有则 409（用户可等待空闲自毁 10min 或主动关页）→ Unregister → 杀该插件全部子进程 → 删目录。已 join 的 WS 在 Room 自毁时按既有语义收尾。

**更新**：等价卸载+安装；版本必须严格大于现装；等待活跃 Room 清空后目录原子替换。

## 8. 落地切片（每片可独立验收，风格对齐 diwan D1-D6）

| 片 | 内容 | 验收 |
|---|---|---|
| P1 契约层（sdk） | plugin.json manifest 类型与严格解析（含 `backend` 枚举）+ 无 manifest 自动生成器（id/名称规则，§5.4）；`sdk/dynamic`：插件侧通用 kit（Envelope 透传 recv loop + INIT 握手 + API Router 样板）；`spi.RegisterDynamic/Unregister`（error 语义）；`Recipe.ExePath`；**适配器模式样例（§13/D22）：core sdk-free 的最小 legacy app（cmd/server + cmd/plugin 两 main）经动态安装跑通 echo 与事件推送** | 单测：manifest 校验矩阵全绿（三档 backend × 有无 www/exe）；spi 冲突返回 error；适配器样例全链路绿 |
| P2 引擎层（runtime） | bootstrap：Options 增 `DynamicDir`/`EnableDynamicInstall`/上传上限；providerRouter 与 **gate recipes 即时查**（去快照）；gate 加 backend:none 跳过守卫；goplugin 支持 ExePath；内置引擎绑定 wiring（D12：PluginName/FeatureName 指向 builtin 注册名）；apps overlay FS；container `ActiveByType` | 手工放置一个合法 installed/<type>/ → 免重启 join 往返成功；backend:none 的 type join 被拒但 /api/apps 列出；backend=innerdb 的纯前端包 join 后 set/get/sync 可用 |
| P3 安装面（trunk internal） | `internal/plugininstall`：staging/解压/zip-slip/上限/原子落位/启动扫描隔离；**无 manifest 纯前端分支**（探测/生成/警告）；gate 管理端点五条（§6）+ 封套 | curl 全流程：install → /api/apps 出现 → join/echo → uninstall 409（活跃）→ 空闲后卸载成功；拖一个 vite dist zip（无 manifest）→ 向导生成 manifest → /apps/<id>/ 打开 |
| P4 管理页（web/shell） | shell 内置"插件管理"页：来源分组列表（builtin 不可卸载标灰）、安装（拖拽 zip）、卸载/更新（活跃 Room 提示） | 浏览器全链路：上传 zip → 主页入口出现 → 打开 iframe 正常 |
| P5 打包与文档 | `sdk/cmd/pluginpack`（或插件仓 Makefile 片）：构建 exe×平台 + 收 www/ + 生成 plugin.json → zip；PLUGIN-GUIDE 增"动态安装"章 | 把 sheets 或新示例打成 zip 走完 P2-P4 全链路 |
| P6 后置（可选） | 签名校验（Ed25519，manifest.sig）、headless 插件（无 www/，联动 rt 议题）、per-type 载荷上限策略 | 另行设计 |
| P8 Upstream 反代（§11） | internal/proxy：httputil.ReverseProxy（strip-prefix / WS upgrade / SSE flush / 502 策略）+ 转发头与 cookie 剥离 + manifest-only 表单注册 + Console upstream 来源；**增补（§12）**：permissions 展示与 identity 分级注入、F4 混合 proxyPrefixes、观测开关与健康视图 | 外部已有应用（自带后端）零改造挂入：入口出现 → iframe 打开 → 自身路由与 WS 正常 → 绕过宿主直连 upstream 被网络策略拒绝；F4：join 正常且声明前缀反代；debug 开关行为符合 D21 |
| P9 身份源（§12.3） | `IdentitySource{Verify}` 接口 + LocalStatic + **LDAP 客户端**（bind 验证；配置 URL/BaseDN/bind 模板/TLS，登录端点密码字段）+ 反代身份注入分级 | server 形态 LDAP 登录成功/失败路径；PC 自输入行为与现状一致（可选 LDAP）；未授权 identity 的 upstream 注入头被剥离 |

依赖关系：P1→P2→P3→P4 串行；P5 依赖 P3 产物；P6 不阻塞；P8 可独立先行（编译期 Upstream
Recipe 即可验证反代链路），manifest-only 动态注册依赖 P3。

**对现有三个原型插件的含义**：slg_hex_map / slg_perf_catch / gd_editor 现为 Local 进程内形态——**动态安装对它们暂不适用**；待各自 backend 落地时若要走动态分发，需先子进程化（cmd/<name>-plugin + sdk/dynamic kit），或保持编译集成。

## 9. 登记义务（落地时执行，本文先记账）

1. ARCHITECTURE.md：决策记录表加一行（双模发布 + D1-D10 要点）；§3 产物矩阵 desktop 行补"动态安装区"；未决项补 headless/签名。
2. cloudillo-reference/08-mapping §7：登记偏离——"cloudillo manifest 编译期固化（16 应用，无动态安装）；本项目新增运行时 manifest 装配，属超出准绳的新能力，协议类（WS 帧/凭证/沙箱）零偏离"。
3. PLUGIN-GUIDE.md：新增"动态安装（路线 C）"章（包格式、打包、安装端点、坑清单）。
4. 本文档在每片落地后更新状态（对齐 MIGRATION-STATUS.md 惯例）。
5. Upstream 落地（P8）时在 cloudillo-reference/08 §7 补对照结论：cloudillo 的 proxy crate
   只管跨站信任，roomillo 的 internal/proxy 反代 = Upstream 形态的 roomillo 化，语义不偏离。

## 10. 安全边界汇总（fail-closed 清单）

zip-slip 拒绝 / 上传上限 / manifest 未知字段拒绝 / type 冲突拒绝 / protocol_version 失配拒绝 / min_host_version 不满足拒绝 / 启动扫描不合格隔离不启动 / 卸载须无活跃 Room / 管理面会话鉴权 + 封套 / server 形态默认关闭 / 子进程崩溃只影响本 Room（rebind 既有语义）。

## 11. Upstream 第三形态落地：宿主内建反代（URL 透明 + 自带后端，2026-10-08 增补）

> 用户诉求：插件应用独立开发、**独立部署**（有自己的服务与 URL）；进 roomillo 只是加个壳，
> **前端 URL 对应用透明**；应用可以完全不走 roomillo 后端、用**自己的后端**。
> 这就是 ARCHITECTURE 决策 #6 预留的 Provider 第三形态（Recipe.Upstream，gate.go:42
> 已留跳过分支）+ internal/proxy 留位的落地定义。

### 11.1 模型与铁律

```
浏览器 iframe /apps/<type>/** ──> Go 宿主（会话鉴权）──> internal/proxy ──> 上游应用（自带前后端）
                                      │                                   （独立部署：
                                      └─ 无 Room、无 join、无 hub/innerdb     自有 DB/WS/登录）
```

- **反代长在宿主内**（internal/proxy），不放 nginx——铁律"nginx 只准反代到 Go、一切
  数据面穿过鉴权链"（ARCHITECTURE §3）不变；用户说的"类似 nginx 可动态管理的去掉
  app id"，就是宿主内这个反代 + 动态注册表当路由表（装一个 Upstream 插件 = 多一条
  反代规则，卸载即删）。
- Upstream 应用**不创建 Room**（gate.go:42 既有分支）：无 WS join、无 hub/innerdb、
  无任务——roomillo 给它的是：侧边栏/主页入口、iframe 承载、统一会话门禁、
  Console 可观测、（可选）身份注入。**应用保留 100% 自有后端**（自有 DB/WS/登录）。
- `/apps/<type>/**` 之下的一切路径（页面、静态资源、自有 /api、自有 /ws、SSE）
  全部反代——上游应用视图里自己的 URL 结构不变。

### 11.2 URL 透明：去 app id 的策略与兼容矩阵（D15）

| 策略 | 机制 | 适用 |
|---|---|---|
| **A. strip-prefix（默认）** | `/apps/<type>/activities` → 上游 `/activities`；上游视角路径原样（"去掉 app id"） | 部署在自身根路径的应用；SPA 相对路由 |
| B. prefix 保留 + 头协商 | 路径原样转发 + `X-Forwarded-Prefix: /apps/<type>`（应用用它生成链接） | Spring 等原生支持 forwarded 头的框架 |
| 子域名（后置） | `app-X.host` 每应用独立 origin，URL 彻底透明 | **server 形态可选**（需 DNS+证书，cloudillo cl-o.<租户> 同款）；PC 无 DNS 不可用 |

**兼容矩阵（诚实列出，装前向导里提示）**：

- L1 零改动：应用全部相对路径（vite `base:'./'` + 相对 API base）——strip-prefix 下直接可用；
- L2 改配置：应用支持 base path / API base URL 配置（正规应用大都有）——配置成 `/apps/<type>/`；
- L3 读转发头：应用消费 `X-Forwarded-Prefix`；
- L4 不可适配：硬编码根绝对路径（如 fetch `/api/...` 会撞宿主 /api）——**拒绝安装**并
  指出原因，或等子域名方案。
- 附加约定：反代统一注入 `X-Forwarded-Proto/Host/For` + `X-Forwarded-Prefix` +
  `X-Roomillo-Identity`（模式 B，见 11.3）；**剥离 roomillo 会话 cookie 不转发上游**。

### 11.3 自带后端的鉴权双模式（D16）

| 模式 | 行为 | 适用 |
|---|---|---|
| 自带鉴权 | roomillo 只当壳：宿主会话过门禁后，iframe 里是应用自己的登录页；反代不注入身份 | 应用有自己的用户体系，独立部署且对外服务 |
| 信任宿主 | 上游**不可绕过宿主直连**（PC=localhost 天然；server=内网隔离），宿主鉴权后注入 `X-Roomillo-Identity`，应用免登录拿身份 | roomillo 统一登录体验；GM 内部工具 |

fail-closed：信任模式的上游若可被直连访问，注入头即可伪造——安装向导必须提示
"信任模式要求上游仅可达宿主反代"，server 形态建议网络策略兜底。

### 11.4 manifest-only 注册（最轻形态，D17）

独立部署的应用连 zip 都不用打：管理页表单（type、显示名、upstream URL、鉴权模式、
前缀策略 A/B）→ 服务端生成 manifest（`backend:"upstream", upstream:"http://…"`）→
RegisterDynamic。装 = 加一条反代规则 + 一个入口；卸 = 删规则。注册表即路由表，
**动态管理**；type 冲突、URL 私网地址校验（禁 metadata/环回滥用按部署形态定）照旧。

### 11.5 反代实现要点（internal/proxy）

- `httputil.ReverseProxy`（Rewrite API）：Director 里 strip-prefix；**WS upgrade 透传**
  （标准库原生支持，上游自有 WebSocket 直接可用）；SSE 设 `FlushInterval: -1`；
  上游不可达 → 502 + Console ERROR + 管理页状态灯红。
- Console 来源树加 `upstream/<type>`（访问日志：方法/路径/状态/耗时）——与
  PLUGIN-CONSOLE-DESIGN 的 P4a 总线复用。
- 超时与 body 上限沿 API 面既有量级起步（8MiB 量级、per-type 可调留给上游应用声明）。

### 11.6 安全分层（与未决项 #1 勾连，诚实声明）

- **第一方可信应用**（GM 自有、内网）：同源 iframe 现状可用——本期 Upstream 的目标场景。
- **真第三方应用**：同源无沙箱 iframe 里跑不可信代码 = 可读宿主 cookie/DOM，**禁止**；
  必须等未决项 #1 的 sandbox opaque origin + scoped token 凭证改造落地后再开
  （cloudillo 03 的 file-scoped token 即为此设计）。P8 的范围先锁第一方/内网。

## 12. 应用形态四分类、微信式授权与身份源（2026-10-09 增补，D18-D21）

### 12.1 四形态总表（用户的分类 ↔ 本设计的字段）

| 形态 | backend | Room 面（join/rpc） | 自带后端 | 反代 | 典型例 |
|---|---|---|---|---|---|
| **F1 纯静态** | `none` | 无 | 无 | — | npm run build 的 React/Vue 产物；添加时自动生成 plugin 信息（D13），管理器装配后入口才显示（装配制语义不变） |
| **F1+ 引擎** | `innerdb` 等 | 有 | 无 | — | 纯前端骑协作底座（D12） |
| **F2 全栈插件** | `subprocess` | **完整 room+plugin rpc**（单 gRPC 流） | 无（逻辑全在插件进程） | — | diwansheets |
| **F3 纯壳代理** | `upstream` | 无 | **全部自有** | 全部路径 | 独立部署的既有应用（§11） |
| **F4 混合**（新，D18） | `subprocess` + `upstream` | **完整 room+plugin rpc** | **部分自有**（`proxyPrefixes` 声明的路径反代自建服务，其余走 Room 面/静态 www） | 按前缀 | 完整 rpc 编排 + 重计算/遗留服务 |

- F4 的 manifest：`backend:"subprocess"` + `upstream:"http://…"` + `proxyPrefixes:["/svc"]`
  → `/apps/<type>/svc/**` 反代自建服务，其余照常（www 静态 + Room 面 join）。
- F4 的另一种合法实现（更简单，宿主零改动）：插件进程**出站调用**自建后端（worker
  goroutine + 自带凭证，COLLAB-DESIGN 任务 worker 同款纪律）——不需要反代时优先用这个。
- 四形态共享同一套：装配制入口（/api/apps）、管理页、Console 观测、授权模型（§12.2）。

### 12.2 微信小程序式集中授权（D19）

manifest v1 增 `permissions`：

```json
"permissions": {
  "identity": "profile",                     // "none" | "id" | "profile"（id+显示名+组）
  "network": ["http://127.0.0.1:9100"],      // 自建后端/外部连接出口声明（upstream URL 即首条）
  "storage": "innerdb",                      // 绑内置引擎即隐含，声明用于展示
  "jobs": true
}
```

- **授权时机**：安装向导"权限节"逐项列出（含用途说明），确认即授权；运行时索权
  （微信式二次弹窗）后置。
- **执法点分层（诚实）**：
  - L1 声明+展示——所有形态，本期；
  - L2 宿主可执法处**强执法**——F3/F4 反代出口白名单（只准访问声明的目标，redirect
    跟随拒绝）、identity 注入分级（未授权 identity → 剥头），本期；
  - L3 subprocess 出站强隔离——**宿主层不可行**（插件是全功能进程，宿主无法断其
    网络），后置 OS/容器层（真第三方与未决项 #1 sandbox+token 绑定）。
- PC 端授权者=自己（单用户），server 端授权者=安装者/管理员，使用者受授权结果约束。

### 12.3 身份源可插拔（D20，2026-10-09 收窄：LDAP 仅客户端）

- **需求界定（用户原话级）**：server 是多人容器，登录前就要完成授权（会话门禁本就
  先于一切）；**我们只是 LDAP 的客户端**——`Verify` 时对目录做一次 bind 验证即为
  登录授权，**不同步目录、不建用户库、不做组映射**（要显示名/组再后置按需加）。
- **落点**：`runtime/auth` 增 `IdentitySource{Verify(user, cred)}`；bootstrap Options
  选择实现。**不做 Room 插件**——登录发生在任何 Room 之前，必须挂 auth 装配点
  （对外叙述仍可称"身份源插件"，实现是可替换 provider 包）。
- **实现**：① LocalStatic（现状：仅用户名自输入——PC 默认，"本来就只有自己"）；
  ② LDAP 客户端（配置：URL / BaseDN / bind 模板 / TLS；登录端点扩展 password 字段，
  密码必填性随 provider）。PC 也可配置改用 LDAP（可选，非默认）。
- **消费路径**：F3/F4 信任模式反代按 `permissions.identity` 分级注入
  `X-Roomillo-Identity`（id）+ `X-Roomillo-User`（profile 级，取 LDAP 属性若有）；
  F2 subprocess 经既有 props/Envelope `by` 字段（不新增面）。
- 与 cloudillo 03 的关系：凭证体系（JWT/scoped token）准绳不动，LDAP 只是
  `Verify` 的实现替换——token 铸造点不变。

### 12.4 proxy 观测（D21）

- **开关**：管理页顶部"上游访问日志（debug）"开关（localStorage 本机偏好）——
  不放全局设置页，因为它只影响 proxy 观测且属于管理语境。
- **分层**：4xx/5xx/上游不可达 → Console 总线（ERROR，进 ring 常驻）；2xx/3xx 访问
  日志 → 默认**不产生**，开关打开后经 SSE 活跃订阅**直推**（不进 ring，防高频刷爆
  诊断缓冲）。
- **查看页**：不新增独立页面——管理页 upstream 行内嵌健康视图：健康灯（最近探测）、
  请求数/错误数计数器（内存）、最近错误展开（最近 20 条）+ `[Console]` 跳转预过滤。

## 13. 存量 Go 应用适配：两 main 布局与适配器壳（2026-10-09 增补，D22）

> 用户发现（git 管理时）：各插件**不能独立于插件系统开发**。判定：核心可以 sdk-free，
> 壳必然 sdk-coupled（壳就是协议适配层）——把"存量 go backend + vue/react frontend
> 轻松融入"定为受支持的仓库标准形态。

### 13.1 判定：容器只是一种方式，壳是适配层

- **核心（internal/）零 sdk 依赖**：业务逻辑、存储、自有并发（HTTP handler、连接池、
  缓存）全部保持传统 Go 后端写法。
- **插件仓 go.mod 置于 backend/**（2026-10-09 定，两端对称独立开发：backend 自带
  go.mod、frontend 自带 package.json，仓根只是项目容器）；module 路径不含 backend
  段（module 根 = backend/，包在 module 根下）；`go.work use 仓/backend`；`replace
  roomillo/sdk => ../../app/sdk`；Go 构建在 backend/ 目录跑。单样例仓 package 直接
  在 backend/，多样例仓 backend/<样例>/ 子包（example_innerdb 即此形态）。
- **壳（cmd/plugin/main.go + adapter/）依赖 sdk**：按插件接口 init（types.Plugin/
  Feature 的适配器）、经单条 gRPC 流暴露服务（plugin.Serve + sdk/dynamic kit）。
  壳依赖 sdk 不可避免——它存在的意义就是把核心翻译成宿主协议。
- **两 main 同仓**：`cmd/server/main.go` = 存量启动模式（init/start 自己的端口与
  生命周期，独立运行/独立部署）；`cmd/plugin/main.go` = roomillo 壳。同一份核心，
  两种启动，git 上完全独立开发。

### 13.2 标准布局与三条融入路径（按改造量）

```
legacy-app/（完全独立仓，git 自管）
├── cmd/server/main.go   # 存量启动（自己的一切）
├── cmd/plugin/main.go   # 壳：plugin.Serve + 适配器注册
├── adapter/             # Envelope op → core 服务调用；core 事件 → 推送帧
├── internal/            # 业务核心 —— 零 sdk 依赖
└── web/ → www/          # Vue/React build 产物
```

| 路径 | 改造量 | 获得 | 代价 |
|---|---|---|---|
| **F3 纯壳代理**（manifest-only） | **零**（连壳都不写） | 入口/门禁/Console 观测/身份注入 | 独立部署；无协作底座；无单文件分发 |
| **F2 动态子进程 + 壳** | 写一个壳（adapter 翻译 op） | 核心不动 + 单文件分发 + 协作底座（backend=innerdb 绑定或 hub） | 适配层代码；op 面要在壳里定义一遍 |
| **F4 混合** | 壳 + 自建后端保留 | 完整 rpc + 部分自建（proxyPrefixes 或插件出站调用） | 两套边界要维护 |

### 13.3 边界规则与冲突结论

- **壳内不共享状态**：mailbox 串行只保证在 Envelope 边界；核心内部并发是黑盒
  （self-contained，与 subprocess 隔离同构）。适配器把核心调用结果经 recv loop
  回复、把核心事件经推送帧发出——不把核心的 goroutine/锁漏进宿主语义。
- **无结构性矛盾**：Room/容器从来只是承载方式之一（三形态 + Upstream）；"零知识"
  不破（宿主仍不解释核心）；装配制入口不变（动态安装后 /api/apps 才显示）。
- **两处诚实说明**：① 实现差距——零改造路径（manifest-only/P8）与壳路径（动态
  子进程/P1-P3）都是设计就绪、**尚未实施**，今天能跑的只有编译期装配（需 trunk
  import）；② 小遗留缺口——**动态多插件 Room**（F2 壳 + 宿主侧 innerdb/hub 同 Room
  组合）需要 Recipe 从单 PluginName 列表化，列入 P1 范围（未决项 #3 关联）。

### 13.4 落地动作

1. P1 验收标准追加：**适配器模式样例**——一个 core sdk-free 的最小 legacy app
   （cmd/server + cmd/plugin 两 main）经动态安装跑通 echo 与一次事件推送。
2. PLUGIN-GUIDE 增"路线 D：存量应用适配"章（两 main 布局、adapter 三分类
   搬/shim/丢 与 PORTING-NOTES 呼应、F 路径选型）。
3. 术语对齐：对外统一口径 = "插件是个壳"指 cmd/plugin 这一层；核心是否用
   Room Actor 由应用自己决定。

## 14. 补充事项（2026-10-09 评审拾遗，实施时逐项落）

1. **PC 用户数据目录选型（真风险）**：§5.3 把 installed/ 放 `UserCacheDir`——cache 语义
   意味着系统清理工具可以合法清掉它，**用户装的应用和存档数据不能放 cache**。修订：
   bundled 释放区留 UserCacheDir（可再生），`installed/` 改 `UserConfigDir`（Roaming
   语义）；server 形态 CWD 不变。→ P2/P3 实施时定。
2. **manifest_version 字段**：plugin.json 的 protocol_version 只管子进程流协议，manifest
   格式自身演进无版本可判（未知字段拒绝能防拼写、防不了语义变更）。加
   `"manifest_version": 1`，严格解析校验。→ P1。
3. **server 形态管理面角色门槛**：动态安装启用后"谁能装/卸"没有执法——LDAP 的
   groups（D20）正好承接：`admin` 组才可见管理页写操作，PC 单用户天然跳过。与 D19
   授权模型是两回事（那个管应用能力，这个管管理动作）。→ P4b/P9 实施。
4. **更新的原子换目录在 Windows 有短暂 404 窗口**（旧目录 rename 出 → 新目录 rename
   入，两步之间）：更新流程文档注明"切换瞬间个别请求可能 404"，入口 HTML 本就
   no-cache，前端重试即可。→ P3 实施注脚。
5. **应用实例上限提级**：动态插件 + 多用户化后，"每 Room 一子进程"在 server 上需要——**✅ 已落地（2026-11-07 v3 一进程多 Room，ARCHITECTURE 决策 #9 反转）**：
   进程数帽（cloudillo：上限 100 + 1h 逐出；我们已有 10min 空闲自毁，缺上限）。
   未决项 #2 从"单机 PoC 无压力"升为"多用户形态必做"。→ 视 server 形态需求，挂
   批次 3/4 之后。
6. **新形态的 e2e 覆盖**：F3 反代 smoke（入口 200 + 自有 WS 透传）与 F1 安装 smoke
   进 app/e2e 目录——卸载/更新/隔离的回归不能只靠浏览器手测。→ P3/P8 验收增补。
