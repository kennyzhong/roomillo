# FILE-TOKEN-DESIGN — file-scoped token 设计草案（未决项 #1）

> 状态：**T1–T4 已实施（2026-10-10 晚，评审结论并入）——e2e 全绿**。准绳：cloudillo-reference/03-auth-login.md
> §5（凭证交接）、§8（校验链）、§10（Go 最小正确集）；08-mapping §7 偏离登记在实施时补。

## 1. 问题：三个"身份裸奔"入口

多用户 server 形态上线前，当前实现有三处身份凭证不可验证：

| # | 入口 | 现状 | 风险 |
|---|---|---|---|
| A | **upstream 身份头** | 宿主反代注入 `X-Roomillo-Identity: <identity>`（proxy.go:142-148），上游**无法验证**头来自宿主 | 上游若独立可达（nginx 直连混合档），任何人带此头即冒充任意身份 |
| B | **desktop ticket** | `/api/ws-config` 下发的 ticket = **全会话凭证**放 URL query（ws-config/bootstrap、gate、console/ws 都收） | query 泄露（日志/代理/referer）= 整个会话失守 |
| C | **cN 未绑身份** | gate join 后成员 = `c<自增号>`，Room 内 Notify 定向、管理页"成员"均无真实身份 | 多用户 server 下无法审计/定向/限权 |

## 2. cloudillo 方案对照（逐字级沿用的部分）

- **token 形态**：HS256 JWT，claims 六件套 `{iss, sub, scope, iat, exp}`（03 §10.1）；secret
  启动时 `crypto/rand` 32 字节、存库不放配置文件（实施时落 secrets 表）。
- **scope 白名单 fail-closed**（03 §10.2⑥）：中间件对非空 scope 跑白名单，**未识别 scope 直接 401**——
  新路由显式扩表，这是整个体系的安全根。
- **只收不放**（03 §4.2）：scoped token 禁止换更宽 token、禁止换回会话 token（03 §5.2 表末行）。
- **短命 + min(请求, 实际)**：铸出权限 = min(请求等级, 后端实测等级)（03 §5.2 表 ?token= 行）。
- **80% 生命期主动续**（03 §4.1/§5.4）：宿主侧缓存续铸，app/上游无定时器。

**场景差异（为什么不能照抄 §5.3 全套）**：cloudillo 的 app iframe 是 **opaque origin 跨源**
（无 allow-same-origin），必须走 postMessage 凭证交接；roomillo 的 `/apps/<type>/` iframe
由宿主**同源**伺服，数据面同源 cookie 直连，天然无 ambient 凭证泄露问题——**凭证交接协议
（auth:init/token.push）暂不需要**，file-scoped token 在 roomillo 的消费方是 **upstream 上游
与 desktop ticket**，不是 iframe。这条场景差异登记 08 §7（实施时）。

## 3. token 形态与 scope 白名单

```
HS256 JWT { iss: "roomillo:<hostID>", sub: <identity>, scope: <见下表>, iat, exp }
```

| scope 形态 | 授权内容 | 消费方 | 有效期 |
|---|---|---|---|
| `app:<type>:<grade>` | 以 grade（id/profile）访问该 upstream 应用的请求 | upstream 上游验签 | 300s（反代按需现铸，宿主侧缓存至 80% 续铸） |
| `room:<roomId>:<grade>` | 加入指定 Room 的 WS 数据面 | gate join 校验 | 3600s |
| `session`（现状不透明 token 不动） | —— | —— | —— |

中间件规则：token 带 scope → 按上表白名单匹配路由；**白名单外一律 401**；无 scope 的会话
token 行为不变（向后兼容）。`?ticket=` 语义收窄：B 类改发 `room:*`/`app:*` scoped 票据，
全会话 ticket 保留给 ws-config 自身（鸡生蛋问题：拿 scoped 票据前总得有一次全权传递）。

## 4. 上游如何验签（决策点，需拍板）

| 方案 | 分发 | 优点 | 代价 |
|---|---|---|---|
| **per-plugin secret**（manifest 注册时生成，写入 installed/<type>/shared_secret） | 安装即落地，上游启动读取 | 实现最简；HS256 校验一行 | secret 过 init/env 传给 F2 壳；轮换要重装 |
| **宿主 JWKS 公钥**（ES256，`/.well-known/jwks.json` 下发） | 上游拉公钥自验 | 无 secret 分发、可轮换；跨进程/跨机部署友好 | 换 ES256 签名；多一把钥匙管理 |

**建议**：先 per-plugin secret（PoC 三行代码），JWKS 列为 server 多机形态的升级项——
cloudillo 联邦（ES384 PROXY token）只在跨租户才用非对称，单宿主场景 HS256 是其本位。

## 5. 分阶段落地

| 阶段 | 内容 | 验收 |
|---|---|---|
| T1 | secrets 表 + JWT 签发/校验包（runtime/auth/token.go）；scope 白名单中间件（fail-closed） | 单测：伪造 scope 401、min(请求,实际)、过期 401 |
| T2 | 反代注入改 `X-Roomillo-Token`（300s scoped）。**一步到位（2026-10-10 用户拍板）**：不保留 `X-Roomillo-Identity` 明头、不留兼容期——PoC upstream 插件少，明头留着就是留着伪造面 | example upstream 样例验签 demo；明头注入代码删除 |
| T3 | gate join 帧可带 `?token=`（scoped room ticket）；Room 成员记录 identity；cN↔identity 出现在管理页/Console | 两用户 server 形态对开，成员身份正确显示 |
| T4 | desktop ws-config ticket 收窄为 scoped；console/ws 同型 | desktop 回归 |

## 5.5 实施记录（2026-10-10 晚）

| 阶段 | 落点 | 验收 |
|---|---|---|
| T1 | `runtime/auth/token.go`：MintToken/VerifyToken/ParseScope（fail-closed）+ EnsurePluginSecret（per-plugin 密钥，app 域按插件密钥签发，宿主全量 secret 永不出进程）；两阶段选密钥验签（未验签读 scope 选钥→验签） | auth 单测：伪造/篡改/过期/白名单外/匿名/跨宿主密钥全拒 |
| T2 | proxy 注入 `X-Roomillo-Token`（300s，80%=240s 缓存重铸），明头 X-Roomillo-Identity/User 删除；upstreamLookup 首遇分发密钥至 `installed/<type>/shared_secret`（0600） | build/demo-upstream.py 验签上游：穿代理 verified=true identity=dzq scope=app:demo_upstream:id；裸访问（无 token）verified=false |
| T3 | gate 三路凭证（cookie/全会话 ticket/scoped token，QueryCredential）；带 scope 只放 room 族 + join roomId 必须匹配（token 只开被铸的那扇门）；WSMember 携带 identity，RoomSummary.Names 上管理页 | gate_token_test：对房 ack/错房拒/host:console 升级 401/Names=[bob] |
| T4 | `GET /api/access-token?scope=`；ws-config `?scope=`（scoped ticket，server 形态不变仍同源 cookie）；console/ws 带 scope 必须 host:console；前端：slg ws.ts `?scope=room:<id>`、ConsoleView `?scope=host:console` | 升级面四连：console 拒 room 401 / 收 console 101 / gate 收 room token 101 / 无凭证 401 |

## 6. 评审结论（2026-10-10 用户拍板，草案转定稿）

1. **T2 一步到位**：不留 `X-Roomillo-Identity` 明头、无兼容期——上游全部走 `X-Roomillo-Token` 验签。
2. **`room:` scope 绑 roomId（维持原设计，否决"改绑 room type"的评审提议）**：
   - scope 语义单元 = 资源实例，对位 cloudillo `file:<fileId>:<access>`；Room 是 roomillo 的 file 对位物，绑 roomId 才与已设计系统同构；
   - 绑 type = 授权加入该类型全部房间，凭证变宽而非变窄，违背 per-room 访问模型；
   - query 泄露面的担心的正解是"收窄凭证"而非"换绑对象"——cloudillo 自己对 WS/文件流就接受 `?token=`（03 §5.3 步骤 9，middleware.rs:375-381），敢放 query 的前提正是 scoped 短命；现状的问题在"全会话 ticket 进 query"，绑 roomId 的 scoped token 是修复本身。多房间需求照 mintAppToken 姿态：进哪个房、向宿主铸哪个房的 token。
   - 24 位随机 roomId（08 §3.9）落地后 id 即 capability 的一部分。
3. proxy-token（03 §6 跨租户）明确不做——roomillo 无跨租户场景，登记 08 §7。

另见 [[plugin-dual-mode-design]]、[[shell-iframe-handshake]]。
