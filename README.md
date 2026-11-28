# app —— 主干仓库（三库架构）

Room 框架（Actor + Plugin + Feature + Provider）+ 自研 iframe 微前端的 Vue3 shell。
架构规范唯一真相：[ARCHITECTURE.md](ARCHITECTURE.md)（改结构前必读）。
cloudillo 已验证语义参考：`../roomillo.doc/cloudillo-reference/`。

## 三库分层

| 库 | module | 职责 | 谁依赖 |
|---|---|---|---|
| **sdk** | `github.com/kennyzhong/roomillo-sdk` | 契约：Envelope/Room/Plugin/Feature/Provider、Recipe 注册表、子进程协议。零依赖，tag = 契约版本（独立仓，分支伪版本引用） | 所有人 |
| **runtime** | `roomillo/runtime` | 宿主引擎：container(Room Actor)/gate/core/auth/provider/bootstrap。插件团队 devhost 可依赖 | 主干、插件 dev |
| **trunk**（本仓主体） | `roomillo` | 发行装配：cmd/*、registry、webassets、pluginbundle | 终端用户 |

```
sdk ◄── runtime ◄── trunk(cmd/*)
sdk ◄── plugins/*（插件 submodule；dev 期另依赖 runtime 跑 devhost）
sdk ◄── examples/*（参考插件，各自独立 module）
```

## 目录结构

```
app/
├── cmd/                            # 全部可执行物
│   ├── server/                     #   服务器形态（单执行文件，前端内嵌）
│   ├── desktop/                    #   Wails 形态（单执行文件，插件 exe 内嵌+首启释放）
│   ├── genregistry/                #   生成 internal/registry/gen_plugins.go（构建工具）
│   └── registry-probe/             #   执行真实注册表 dump JSON（构建工具）
├── internal/
│   ├── registry/gen_plugins.go     #   ★ 构建生成的 blank-import 清单（默认仅 ui-template）
│   ├── webassets/                  #   //go:embed all:dist —— 前端产物唯一 embed 源
│   ├── pluginbundle/               #   desktop 专用：插件 exe 内嵌与首启释放
│   └── rules/                      #   规则引擎占位（= 子进程插件，不做 core 旁路）
├── runtime/                        # ★ 引擎库（container/gate/core/auth/provider/bootstrap）
│                                   #   （sdk 已提取为独立仓 ../roomillo-sdk，module path 未改）
├── plugins/ui-template/            # ★ 主干示范插件（进程内形态；backend+frontend+go.mod 自包含）
├── examples/                       # 参考插件（doc/realtime/mapcollab/gsmonitor/feed/files/profile/auth/sheets）
│   └── sheets/                     #   Subprocess 形态完整模板（含自己的 cmd/sheets-plugin main）
├── web/                            # 前端源码（shell/、libs/shell-client/）
├── deploy/                         # 可选 nginx 前门等部署配置
├── plugins.lock                    # 发行插件清单（主干评审；生成器与构建脚本的数据源）
└── e2e/                            # 全链路冒烟（对运行中的 server）
```

## 快速开始（make，Git Bash 运行）

```bash
make            # 全量：前端 → genregistry → probe → 插件 exe → server + desktop
make run        # 启动服务器   http://localhost:8090
make test       # go test（全部 module）
make smoke      # 起服务器跑 e2e 冒烟（登录 + echo + sheets），自动停止
make work       # go.work 收编 ./plugins 下全部 submodule（挂新 submodule 后执行）
make clean      # 清理 bin/ build/
```

不用 make：`bash build.sh` 等价 `make build`。

## 插件团队流程（不 clone 主干也能开发）

1. 插件仓库 = 自包含 module：`backend/`（Plugin+Feature，`init()` 里 `sdk/spi.Register`）
   + `frontend/`（Vue3，import `@roomillo/shell-client`）+ `go.mod`（require `github.com/kennyzhong/roomillo-sdk@版本`）。
   Subprocess 形态另含 `cmd/<name>-plugin/main.go` 与 `Recipe.Subprocess/Handshake/NewRPCStub/NewRemote`。
2. 本地测试：require `roomillo/runtime@tag`，仓库里放 10 行 devhost main（bootstrap.BuildHandler）——
   不需要主干。或者：clone 主干 + `git submodule add` 到 `plugins/<name>/` + `make work` +
   `make dev-server PLUGINS=app/.../feature`。
3. 交付 = 提 submodule PR + 主干 `plugins.lock` 加一行 → `make build` 出包。

## 关键不变式（摘自 ARCHITECTURE.md，违反前先登记）

- NewPlugin 必须返回全新实例（实例随 Room 生命周期）；goplugin 每个 Room 独立子进程。
- Register 的 Type 冲突 panic（构建期暴露）；gate 不引用具体插件。
- nginx 只准反代到 Go 二进制；一切数据面穿过鉴权链。
- 对外 ID 不用自增；ApiResponse 信封统一。
