// Package gate 是连接管理与协议入口（设计文档第 3 章 gate 层）：
// 连接管理 + 消息路由到 container。PoC 二合一，router 拆分留待 Phase C。
// 依赖规则：gate 只引用 container/types/core，不直接引用 plugin。
package gate

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"roomillo/runtime/auth"
	"roomillo/runtime/container"
	"roomillo/runtime/core"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"

	"github.com/coder/websocket"
)

// Gate 把 WS 连接变成 Room 成员。
// PoC 约定：一条连接只加入一个 Room；首帧必须是
// {"feature":"container","op":"join","payload":{"room":"...","type":"..."}}。
// type 决定房间的插件/Feature 配方（缺省 doc）——配方来自 spi 注册表
// **即时查询**（动态插件安装/卸载免重启生效，DYNAMIC-PLUGINS-PLAN D6），
// gate 不认识任何具体插件。
type Gate struct {
	cs     *container.ContainerRoom
	auth   *auth.Manager
	log    *slog.Logger
	nextID atomic.Uint64
}

func New(cs *container.ContainerRoom, log *slog.Logger, auth *auth.Manager) *Gate {
	if log == nil {
		log = slog.Default()
	}
	return &Gate{cs: cs, auth: auth, log: log}
}

// configFor 按 Type 即时查注册表组装 RoomConfig。
// 跳过：Upstream 代理插件（数据面在上游，HTTP 由 proxy 层接管）与
// backend=none 纯前端配方（PluginName 为空——只有入口与前端，无 Room）。
func (g *Gate) configFor(typeName string) (container.RoomConfig, bool) {
	for _, r := range spi.All() {
		if r.Type != typeName {
			continue
		}
		if r.Upstream != "" || r.PluginName == "" {
			return container.RoomConfig{}, false
		}
		return container.RoomConfig{
			Type:     r.Type,
			Plugins:  []container.PluginConfig{{Name: r.PluginName}},
			Features: []string{r.FeatureName},
		}, true
	}
	return container.RoomConfig{}, false
}

func (g *Gate) Handler() http.Handler {
	return http.HandlerFunc(g.serveWS)
}

func (g *Gate) serveWS(w http.ResponseWriter, r *http.Request) {
	// 锁页面数据层：WS 升级前校验凭证。三路（FILE-TOKEN-DESIGN §3，T3）：
	//   1. cookie（浏览器/同源，自动携带）；
	//   2. ?ticket=（desktop：WS 直连 127.0.0.1 回环，cookie 不跨 host——全会话票据）；
	//   3. ?token= / ?ticket= 携带 scoped JWT（room:<roomId>:<grade>，收窄后的 app 票据）。
	// 身份随成员入 Room（cN↔identity，审计/展示口径）。
	var identity, scope string
	var scopeOK bool
	if g.auth != nil {
		var ok bool
		if id, ok2 := g.auth.FromRequest(r); ok2 {
			identity, scope, ok = id, "", true
		} else {
			identity, scope, ok = g.auth.QueryCredential(r)
		}
		if !ok {
			// 不再静默：前端只见"连接已关闭"，这里留下服务端一侧的因
			g.log.Warn("gate: ws 鉴权失败（401）", "remote", r.RemoteAddr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if scope != "" { // fail-closed：带 scope 的 token 只放 room 族进数据面
			sc, parseOK := auth.ParseScope(scope)
			if !parseOK || sc.Kind != auth.ScopeRoom {
				g.log.Warn("gate: token scope 不适用于数据面", "remote", r.RemoteAddr, "scope", scope)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			scopeOK = true
		}
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// desktop 的 WS 直连回环时 Origin(wails.localhost)≠Host(127.0.0.1:随机端口)，
		// 默认 Origin 校验必拒（403 → 前端表现为"已断开"）。身份已在上方用
		// cookie/ticket 校验，这里关闭 origin 检查，防 CSRF 语义不损失。
		InsecureSkipVerify: true,
	})
	if err != nil {
		g.log.Warn("gate: ws 升级失败", "remote", r.RemoteAddr, "err", err)
		return
	}
	// 帧读上限 4 MiB —— 对齐 cloudillo 准绳（04-websocket.md §2.4：单帧 4 MiB
	// / 整消息 16 MiB，动机=容纳大型协作文档）。coder/websocket 缺省 32768
	// 会掐断 blockyard 等插件的快照回写（state.put ~50KB）。
	conn.SetReadLimit(4 << 20)
	defer conn.Close(websocket.StatusNormalClosure, "")

	// 首帧：选房
	env, err := readEnv(r.Context(), conn)
	if err != nil {
		g.log.Warn("gate: 首帧读取失败（连接中断/超时）", "remote", r.RemoteAddr, "err", err)
		return
	}
	if env.Feature != "container" || env.Op != "join" {
		g.log.Warn("gate: 首帧不是 container/join", "remote", r.RemoteAddr, "feature", env.Feature, "op", env.Op)
		writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeBadRequest, "first frame must be container/join"))
		return
	}
	var jr struct {
		Room string `json:"room"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(env.Payload, &jr); err != nil || jr.Room == "" {
		g.log.Warn("gate: join 帧载荷非法", "remote", r.RemoteAddr, "err", err)
		writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeBadRequest, "join: need {room,type?}"))
		return
	}
	if jr.Type == "" {
		jr.Type = "doc" // 缺省类型
	}
	cfg, ok := g.configFor(jr.Type)
	if !ok {
		g.log.Warn("gate: join 拒绝——unknown room type", "remote", r.RemoteAddr, "room", jr.Room, "type", jr.Type)
		writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeBadRequest, "unknown room type: "+jr.Type))
		return
	}
	// scoped room token 绑房校验（T3）：token 只开它被铸造的那扇门
	if scope != "" && scopeOK {
		if sc, _ := auth.ParseScope(scope); sc.RoomID != jr.Room {
			g.log.Warn("gate: join 拒绝——token 房间不匹配", "remote", r.RemoteAddr, "token_room", sc.RoomID, "join_room", jr.Room)
			writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeBadRequest, "token scope does not cover this room"))
			return
		}
	}
	cfg.ID = jr.Room

	room, err := g.cs.GetOrCreate(cfg)
	if err != nil {
		g.log.Error("gate: 房间创建失败", "room", jr.Room, "type", jr.Type, "err", err)
		writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeInternal, err.Error()))
		return
	}

	m := core.NewWSMemberWithIdentity("c"+itoa(g.nextID.Add(1)), conn, identity)
	defer room.Leave(m.ID())
	room.Join(m)
	// reqId 必须回显：SDK 侧按 (flags=Response && reqId!=0) 关联 pending（同 errorEnv 惯例、
	// container 分发 room.go:319 亦回显）；缺 reqId 的应答会被客户端当孤儿帧丢弃→join 超时。
	writeEnv(r.Context(), conn, types.Envelope{
		Ver: types.Ver1, Flags: types.FlagResponse,
		Feature: "container", Op: "join", ReqID: env.ReqID,
		Payload: []byte(`{"member":"` + m.ID() + `"}`),
	})
	g.log.Info("ws member connected", "member", m.ID(), "room", jr.Room, "identity", identity)

	// 读循环：信封 → 投递 mailbox。连接断开 → Leave（转 mailbox 消息）。
	for {
		env, err := readEnv(r.Context(), conn)
		if err != nil {
			g.log.Info("gate: ws 读循环退出（连接关闭）", "member", m.ID(), "room", jr.Room, "err", err)
			return
		}
		if err := room.Submit(m.ID(), env); err != nil {
			g.log.Warn("gate: mailbox 投递失败", "member", m.ID(), "room", jr.Room, "err", err)
			writeEnv(r.Context(), conn, errorEnv(env, types.ErrCodeMailboxFull, err.Error()))
		}
	}
}

// ---- 信封读写辅助 ----

func readEnv(ctx context.Context, conn *websocket.Conn) (types.Envelope, error) {
	var env types.Envelope
	_, data, err := conn.Read(ctx)
	if err != nil {
		return env, err
	}
	err = json.Unmarshal(data, &env)
	return env, err
}

func writeEnv(ctx context.Context, conn *websocket.Conn, env types.Envelope) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}

func errorEnv(req types.Envelope, code int, msg string) types.Envelope {
	return types.Envelope{
		Ver: types.Ver1, Flags: types.FlagResponse,
		Feature: req.Feature, Op: req.Op, ReqID: req.ReqID,
		ErrCode: code, Payload: []byte(msg),
	}
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
