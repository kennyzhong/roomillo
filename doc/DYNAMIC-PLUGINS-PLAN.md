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
| S3 | `runtime/bootstrap`（bootstrap.go:162） | `buildProvider` **启动期快照** Subprocess 集合；/api/apps 与 /api/plugin 已即时读 `spi.All()` | providerRouter 改为每次 Instantiate 即时查注册表（去快照） |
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
| D1 | 动态插件**唯一形态 = 子进程**（goplugin） | Go 无 Windows 运行时插件加载；子进程还提供崩溃隔离与 per-Room 实例语义 | ARCHITECTURE 决策 #4；goplugin 每 Room 独立进程 + rebind 已验证 |
| D2 | **宿主零知识保持**：一次性实现"通用外挂件"（GenericRemotePlugin / GenericRemoteFeature / 通用 RPCStub），按 manifest 参数化；Room 面 = Envelope 原文透传（SYNC_REQ/SYNC_RESP payload=Envelope JSON），API 面零改动（已字节透传） | 动态插件没有编译进宿主的 Feature/Core 代理；而流协议 payload 本就不透明（plugin.proto:35），透传不需要新帧型。代价：动态插件**不能用**编译期 Feature 的强类型编排（如 Feeder 合并），一切编排必须在插件 recv loop 内完成——这正是既有并发契约 | 单 gRPC 流铁律（plugin.proto 头注释三条纪律）；D1b API 面已验证"字节透传+插件内 router"模式 |
| D3 | **manifest = Recipe 的序列化投影**：plugin.json 只含元信息+入口+版本，无方法表；约定 PluginName=FeatureName=Type（信封路由即 type） | Recipe 的函数字段无法序列化，动态形态由通用件填补；方法自描述会诱导宿主解释、违反零知识 | spi.go Recipe 结构；Envelope.Feature 路由 |
| D4 | **状态即目录**：installed/ 目录扫描即注册表，无 DB/无清单文件；启动时扫 → 逐个校验 → 注册；卸载=删目录 | 目录即真相，崩溃一致性好（安装用临时目录+原子 rename）；不引入存储依赖 | cloudillo manifest 编译期固化（其 01）——我们这是**超出 cloudillo 的新能力**，协议类不冲突，登记见 §9 |
| D5 | exe 解析：`Recipe.ExePath` 字段（动态必填；空 = `exeDir/<PluginName>.exe` 现状不变） | 最小改动，provider 逻辑零分叉 | goplugin.go:59 |
| D6 | **注册表运行时化**：`spi.RegisterDynamic(Recipe) error`（冲突返回 error 而非 panic——安装期用户可见）+ `spi.Unregister(type)`；bootstrap 的 providerRouter/Subprocess 快照改即时查；container/gate join 路径确认即时读 `spi.All()` | panic 只该在构建期（registry-probe）；运行时冲突要变成"安装失败"的友好错误。即时查询后**安装无需重启宿主** | spi.go:62 panic 语义；bootstrap.go:164 快照 |
| D7 | 前端资产 = **overlay FS**：`/apps/<type>/` 先查 `installed/<type>/www/`，再查 embed；入口 HTML no-cache 沿用 | bootstrap 收 fs.FS 参数、不感知 embed（bootstrap.go:43），overlay 是纯 FS 组合，引擎零改动 | appsHandler 伺服逻辑不动 |
| D8 | **管理面默认 desktop-only**：`Options.EnableDynamicInstall`；server 形态默认关（显式开启才挂路由） | "上传可执行文件"在多用户服务器上 = 任何会话用户可执行任意代码（RCE 面）；PC 单用户回环场景风险自担，与用户装任意 exe 同级 | nginx 铁律同源思维：一切数据面穿鉴权链；此处鉴权挡不住"恶意负载本身" |
| D9 | 目录分区：bundled（pluginbundle 释放区，随宿主更新覆盖）与 installed（用户安装区，跨宿主更新保留）**物理分开** | 宿主升级重释放 bundled exe 会覆盖/混淆用户文件 | bundle.go Extract 同名同尺寸跳过逻辑 |
| D10 | 签名后置（P6 可选），manifest v1 预留 `signature` 字段但不校验 | 见 §3 签名行 | |

## 5. 插件包格式 v1

### 5.1 zip 布局（根目录即包根，禁止外层目录包装）

```
slghexmap-0.1.0.zip
├── plugin.json              # 必需
├── slghexmap-plugin.exe    # 当前 GOOS 入口（其他平台文件可并存）
├── slghexmap-plugin        #   （Linux/macOS，可选存在）
└── www/                    # 前端构建产物（vite outDir，base=/apps/<type>/）
                            # v1 要求存在（无前端插件暂不支持，与 rt headless 议题联动后置）
```

### 5.2 plugin.json

```json
{
  "type": "slg_hex_map",
  "display_name": "SLG 六边形地图",
  "version": "0.1.0",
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
- `protocol_version`：与 go-plugin `Handshake.ProtocolVersion` 同源（现值 2）——**变协议必须升版本**，旧 exe 与新宿主握手期响亮失配（PLUGIN-GUIDE 坑 #2 复用）。
- `min_host_version`：三段版本，安装期比较；宿主版本号由构建注入（`-ldflags "-X ..."`）。
- 未知字段**拒绝**（fail-closed，防拼写静默失效）；`signature` 保留字段、当前必须为 null。
- 安装校验清单（全部 fail-closed）：manifest 可解析且字段合法 / entrypoints 含当前 GOOS 且文件在包内 / zip 条目路径禁 `..` 与绝对路径（zip-slip）/ 解压总大小上限（默认 256MiB）/ type 冲突 / protocol_version 匹配 / min_host_version 满足。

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
| `POST /api/plugins/install` | multipart zip 上传 → 校验 → 原子落位 installed/<type>/ → RegisterDynamic → 返回 manifest。**同 type 重装 = 409**（先卸载再装，保持幂等简单） |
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
| P1 契约层（sdk） | plugin.json manifest 类型与严格解析；`sdk/dynamic`：插件侧通用 kit（Envelope 透传 recv loop + INIT 握手 + API Router 样板）；`spi.RegisterDynamic/Unregister`（error 语义）；`Recipe.ExePath` | 单测：manifest 校验矩阵全绿；spi 冲突返回 error |
| P2 引擎层（runtime） | bootstrap：Options 增 `DynamicDir`/`EnableDynamicInstall`/上传上限；providerRouter 即时查；goplugin 支持 ExePath；apps overlay FS；container `ActiveByType` | 手工放置一个合法 installed/<type>/ → 免重启 join 往返成功（借用 examples/sheets 打的 exe + 透传样例） |
| P3 安装面（trunk internal） | `internal/plugininstall`：staging/解压/zip-slip/上限/原子落位/启动扫描隔离；gate 管理端点五条（§6）+ 封套 | curl 全流程：install → /api/apps 出现 → join/echo → uninstall 409（活跃）→ 空闲后卸载成功 |
| P4 管理页（web/shell） | shell 内置"插件管理"页：来源分组列表（builtin 不可卸载标灰）、安装（拖拽 zip）、卸载/更新（活跃 Room 提示） | 浏览器全链路：上传 zip → 主页入口出现 → 打开 iframe 正常 |
| P5 打包与文档 | `sdk/cmd/pluginpack`（或插件仓 Makefile 片）：构建 exe×平台 + 收 www/ + 生成 plugin.json → zip；PLUGIN-GUIDE 增"动态安装"章 | 把 sheets 或新示例打成 zip 走完 P2-P4 全链路 |
| P6 后置（可选） | 签名校验（Ed25519，manifest.sig）、headless 插件（无 www/，联动 rt 议题）、per-type 载荷上限策略 | 另行设计 |

依赖关系：P1→P2→P3→P4 串行；P5 依赖 P3 产物；P6 不阻塞。

**对现有三个原型插件的含义**：slg_hex_map / slg_perf_catch / gd_editor 现为 Local 进程内形态——**动态安装对它们暂不适用**；待各自 backend 落地时若要走动态分发，需先子进程化（cmd/<name>-plugin + sdk/dynamic kit），或保持编译集成。

## 9. 登记义务（落地时执行，本文先记账）

1. ARCHITECTURE.md：决策记录表加一行（双模发布 + D1-D10 要点）；§3 产物矩阵 desktop 行补"动态安装区"；未决项补 headless/签名。
2. cloudillo-reference/08-mapping §7：登记偏离——"cloudillo manifest 编译期固化（16 应用，无动态安装）；本项目新增运行时 manifest 装配，属超出准绳的新能力，协议类（WS 帧/凭证/沙箱）零偏离"。
3. PLUGIN-GUIDE.md：新增"动态安装（路线 C）"章（包格式、打包、安装端点、坑清单）。
4. 本文档在每片落地后更新状态（对齐 MIGRATION-STATUS.md 惯例）。

## 10. 安全边界汇总（fail-closed 清单）

zip-slip 拒绝 / 上传上限 / manifest 未知字段拒绝 / type 冲突拒绝 / protocol_version 失配拒绝 / min_host_version 不满足拒绝 / 启动扫描不合格隔离不启动 / 卸载须无活跃 Room / 管理面会话鉴权 + 封套 / server 形态默认关闭 / 子进程崩溃只影响本 Room（rebind 既有语义）。
