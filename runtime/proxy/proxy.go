// Package proxy 是 Upstream 第三形态的反代（D14-D18，PLUGIN-CONSOLE-DESIGN 关联）：
// /apps/<type>/** → 宿主内建反向代理到独立部署的应用（自带后端）。
//
// 铁律不变：反代长在宿主内（会话鉴权后转发），nginx 边缘只准反代 Go。
// URL 透明：默认 strip-prefix（上游视角路径原样）；透传 X-Forwarded-Prefix/
// Proto/Host，身份注入 = 签名 X-Roomillo-Token（FILE-TOKEN-DESIGN T2，无明头）；剥离
// roomillo 会话 cookie 不转发。WS upgrade 与 SSE 由 httputil.ReverseProxy +
// FlushInterval=-1 承载。观测：4xx/5xx 进 Console 总线（ERROR）。
package proxy

import (
	"log/slog"
	"sync/atomic"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"roomillo/runtime/console"
)

// Target 是一次反代决策。
type Target struct {
	URL         string   // 上游 base（http://host:port）
	Prefixes    []string // 空 = 整树反代；非空 = 仅这些子前缀（F4 混合）
	Identity    string   // "none" | "id"（默认） | "profile"
	IdentityID  string   // 会话身份（写入 X-Roomillo-Token 的 sub）
	DisplayName string
}

// Lookup 按 /apps/<type> 的 type 查目标（宿主实现：即时读 spi 注册表）。
// 传入 r 供宿主提取会话身份（IdentityID）。
type Lookup func(typeName string, r *http.Request) (Target, bool)

// TokenMinter 宿主签发 scoped token 的能力（结构化接口，auth.Manager 天然满足；
// FILE-TOKEN-DESIGN §3：scope=app:<type>:<grade>，300s）。
type TokenMinter interface {
	MintToken(identity, scope string, ttl time.Duration) (string, error)
}

type handler struct {
	lookup Lookup
	log    *slog.Logger
	bus    *console.Bus
}

// UpstreamStats 是一个 upstream 类型的请求计数（管理页/插件视角观测用）。
type UpstreamStats struct {
	Requests atomic.Int64
	Errors   atomic.Int64
}

// Snapshot 是对外 JSON 形状（普通 int64）。
type Snapshot struct {
	Requests int64 `json:"requests"`
	Errors   int64 `json:"errors"`
}

// Handler 是反代处理器实例（持有 per-type 计数器）。用 New 构造；
// Handle 返回 false = 该请求不归反代（非 upstream 类型 / F4 非声明前缀）——
// 调用方回落到静态 apps 处理器。Stats(typeName) 读取该类型的请求/错误计数。
type Handler struct {
	lookup Lookup
	bus    *console.Bus
	log    *slog.Logger
	minter TokenMinter
	mu     sync.Mutex
	stats  map[string]*UpstreamStats
	tokens map[string]cachedToken // key=identity|type|grade —— 80% 生命期内复用
}

// cachedToken 签名头缓存项（300s token，240s 后重铸）。
type cachedToken struct {
	val       string
	refreshAt time.Time
}

// Stats 读取某类型的计数快照（无记录返回零值）。
func (h *Handler) Stats(typeName string) Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.stats[typeName]; ok {
		return Snapshot{Requests: s.Requests.Load(), Errors: s.Errors.Load()}
	}
	return Snapshot{}
}

func (h *Handler) count(typeName string, failed bool) {
	h.mu.Lock()
	if h.stats == nil {
		h.stats = map[string]*UpstreamStats{}
	}
	s, ok := h.stats[typeName]
	if !ok {
		s = &UpstreamStats{}
		h.stats[typeName] = s
	}
	h.mu.Unlock()
	s.Requests.Add(1)
	if failed {
		s.Errors.Add(1)
	}
}

// New 构造反代处理器。
// New 构造反代处理器。minter 为宿主 token 签发能力（auth.Manager）；
// nil = 不注入身份头（纯静态回落形态）。
func New(lookup Lookup, bus *console.Bus, log *slog.Logger, minter TokenMinter) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{lookup: lookup, bus: bus, log: log, minter: minter}
}

// identityToken 取（或缓存续铸）该身份对该 upstream 的 scoped 签名头。
// 300s token、240s（80%）重铸——cloudillo 03 §4.1 的宿主侧对应物；
// 签发失败 fail-closed（宁可 500 也不裸转发）。
func (h *Handler) identityToken(typeName, identity, grade string) (string, error) {
	key := identity + "|" + typeName + "|" + grade
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.tokens[key]; ok && time.Now().Before(c.refreshAt) {
		return c.val, nil
	}
	tok, err := h.minter.MintToken(identity, "app:"+typeName+":"+grade, 300*time.Second)
	if err != nil {
		return "", err
	}
	if h.tokens == nil {
		h.tokens = map[string]cachedToken{}
	}
	h.tokens[key] = cachedToken{val: tok, refreshAt: time.Now().Add(240 * time.Second)}
	return tok, nil
}

// Handle 处理一条 /apps/<type>/** 请求；返回 false = 不归反代（调用方回落静态）。
func (h *Handler) Handle(w http.ResponseWriter, r *http.Request) bool {
	p := strings.Trim(strings.TrimPrefix(r.URL.Path, "/apps/"), "/")
	seg := strings.SplitN(p, "/", 2)
	typeName := seg[0]
	rest := ""
	if len(seg) > 1 {
		rest = seg[1]
	}
	t, ok := h.lookup(typeName, r)
	if !ok {
		return false
	}
	h.count(typeName, false)

	up, err := url.Parse(t.URL)
	if err != nil {
		http.Error(w, "upstream 配置不合法", http.StatusInternalServerError)
		return true
	}
	identity := ""
	if t.Identity != "none" && t.IdentityID != "" {
		identity = t.IdentityID
	} else if t.Identity != "none" {
		// D16 fail-closed：信任模式未登录 = 401（统一登录体验，不静默匿名转发）
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return true
	}
	// T2（FILE-TOKEN-DESIGN）：身份注入 = 签名 token，一步到位无明头。
	// 上游验签后从 sub 取身份、scope 取 app:<type>:<grade>。签发失败 = 拒绝转发。
	token := ""
	if identity != "" {
		grade := t.Identity
		if grade == "" {
			grade = "id"
		}
		token, err = h.identityToken(typeName, identity, grade)
		if err != nil {
			h.log.Error("upstream token 签发失败", "type", typeName, "err", err)
			h.count(typeName, true)
			http.Error(w, "identity token unavailable", http.StatusInternalServerError)
			return true
		}
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1, // SSE/流式即时冲刷
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up)
			// strip-prefix（D15）：去掉 /apps/<type>，上游视角路径原样
			pr.Out.URL.Path = singleSlash(up.Path, rest)
			pr.Out.Host = ""
			pr.Out.Header.Set("X-Forwarded-Prefix", "/apps/"+typeName)
			pr.Out.Header.Set("X-Forwarded-Proto", schemeOf(r))
			if token != "" {
				pr.Out.Header.Set("X-Roomillo-Token", token)
			}
			stripSessionCookie(pr.Out.Header, "roomillo_session")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			h.log.Error("upstream 不可达", "type", typeName, "err", err)
			if h.bus != nil {
				h.bus.Publish("ERROR", "upstream/"+typeName, "上游不可达: "+err.Error())
			}
			h.count(typeName, true)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		},
	}
	h.log.Info("upstream request", "type", typeName, "method", r.Method, "path", "/"+rest)
	proxy.ServeHTTP(w, r)
	return true
}

// matchPrefix：rest 以任一声明前缀开头（前缀归一为不带尾斜杠）。
func matchPrefix(rest string, prefixes []string) bool {
	for _, p := range prefixes {
		p = strings.Trim(p, "/")
		if p == "" || rest == p || strings.HasPrefix(rest, p+"/") {
			return true
		}
	}
	return false
}

// stripSessionCookie 从转发头剔除宿主会话 cookie（ hygiene：上游不需要，
// 也不该让第三方应用看到会话令牌）。
func stripSessionCookie(h http.Header, name string) {
	c := h.Get("Cookie")
	if c == "" {
		return
	}
	var keep []string
	for _, part := range strings.Split(c, "; ") {
		if !strings.HasPrefix(strings.ToLower(part), strings.ToLower(name)+"=") {
			keep = append(keep, part)
		}
	}
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	} else {
		h.Del("Cookie")
	}
}

func singleSlash(a, b string) string {
	s := strings.TrimSuffix(a, "/") + "/" + strings.TrimPrefix(b, "/")
	if !strings.HasPrefix(s, "/") {
		s = "/" + s // 请求行必须以 / 开头（strip-prefix 后 up.Path 可能为空）
	}
	return s
}

func schemeOf(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		return p
	}
	return "http"
}
