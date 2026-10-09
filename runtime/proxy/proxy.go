// Package proxy 是 Upstream 第三形态的反代（D14-D18，PLUGIN-CONSOLE-DESIGN 关联）：
// /apps/<type>/** → 宿主内建反向代理到独立部署的应用（自带后端）。
//
// 铁律不变：反代长在宿主内（会话鉴权后转发），nginx 边缘只准反代 Go。
// URL 透明：默认 strip-prefix（上游视角路径原样）；透传 X-Forwarded-Prefix/
// Proto/Host 与 X-Roomillo-*（按 permissions.identity 分级注入）；剥离
// roomillo 会话 cookie 不转发。WS upgrade 与 SSE 由 httputil.ReverseProxy +
// FlushInterval=-1 承载。观测：4xx/5xx 进 Console 总线（ERROR）。
package proxy

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"roomillo/runtime/console"
)

// Target 是一次反代决策。
type Target struct {
	URL         string   // 上游 base（http://host:port）
	Prefixes    []string // 空 = 整树反代；非空 = 仅这些子前缀（F4 混合）
	Identity    string   // "none" | "id"（默认） | "profile"
	IdentityID  string   // 注入 X-Roomillo-Identity 的值（会话身份）
	DisplayName string
}

// Lookup 按 /apps/<type> 的 type 查目标（宿主实现：即时读 spi 注册表）。
// 传入 r 供宿主提取会话身份（IdentityID）。
type Lookup func(typeName string, r *http.Request) (Target, bool)

type handler struct {
	lookup Lookup
	log    *slog.Logger
	bus    *console.Bus
}

// Handler 返回 /apps/<type>/** 的反代处理器；返回 false = 该请求不归反代
//（非 upstream 类型 / F4 非声明前缀）——调用方回落到静态 apps 处理器。
func Handler(lookup Lookup, bus *console.Bus, log *slog.Logger) func(w http.ResponseWriter, r *http.Request) bool {
	if log == nil {
		log = slog.Default()
	}
	return func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.Trim(strings.TrimPrefix(r.URL.Path, "/apps/"), "/")
		seg := strings.SplitN(p, "/", 2)
		typeName := seg[0]
		rest := ""
		if len(seg) > 1 {
			rest = seg[1]
		}
		t, ok := lookup(typeName, r)
		if !ok {
			return false
		}
		// F4 混合：声明了 Prefixes 时仅反代命中前缀的路径（其余归静态 www）
		if len(t.Prefixes) > 0 && !matchPrefix(rest, t.Prefixes) {
			return false
		}

		up, err := url.Parse(t.URL)
		if err != nil {
			http.Error(w, "upstream 配置不合法", http.StatusInternalServerError)
			return false
		}
		identity := ""
		if t.Identity != "none" && t.IdentityID != "" {
			identity = t.IdentityID
		} else if t.Identity != "none" {
			// D16 fail-closed：信任模式未登录 = 401（统一登录体验，不静默匿名转发）
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return true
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
				switch t.Identity {
				case "profile":
					pr.Out.Header.Set("X-Roomillo-Identity", identity)
					pr.Out.Header.Set("X-Roomillo-User", fmt.Sprintf(`{"id":%q,"display_name":%q}`, identity, identity))
				case "id", "":
					pr.Out.Header.Set("X-Roomillo-Identity", identity)
				}
				stripSessionCookie(pr.Out.Header, "roomillo_session")
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				log.Error("upstream 不可达", "type", typeName, "err", err)
				if bus != nil {
					bus.Publish("ERROR", "upstream/"+typeName, "上游不可达: "+err.Error())
				}
				http.Error(w, "upstream unavailable", http.StatusBadGateway)
			},
		}
		log.Info("upstream request", "type", typeName, "method", r.Method, "path", "/"+rest)
		proxy.ServeHTTP(w, r)
		return true
	}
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
