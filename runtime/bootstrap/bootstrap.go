// Package bootstrap 是宿主运行时的组装根：把 container/gate/auth/provider
// 装配成一个 http.Handler。server 与 desktop 两个形态共用（组装零分叉）。
// 前端静态产物由调用方注入（fs.FS）——本包不感知 embed，保持可独立依赖。
package bootstrap

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"roomillo/runtime/auth"
	"roomillo/runtime/console"
	"roomillo/runtime/container"
	"roomillo/runtime/gate"
	"roomillo/runtime/provider/goplugin"
	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

// Options 是组装参数。
type Options struct {
	// WebDir 非空 = 开发模式：用外部目录替代 static 里的 shell 子树（前端热更）。
	WebDir string
	// WSBase 非空 = desktop 形态：/api/ws-config 下发回环 WS 地址 + 会话票据
	//（Wails assetserver 不支持 upgrade，前端直连回环端口）。
	WSBase string
	// ExeDir 是 Subprocess 插件 exe 所在目录（server：宿主 exe 旁的 plugins/；
	// desktop：pluginbundle 释放目录）。可为空 = 无子进程插件。
	ExeDir string
}

// apiMaxBodyBytes 插件 API 面请求体上限（8MiB，量级参考 diwan updatelog 帧；
// ARCHITECTURE.md §4.5：per-type 可调留给插件侧）。
const apiMaxBodyBytes = 8 << 20

// BuildHandler 组装全部路由。
// static 是前端产物根（shell/、apps/<type>/ 两棵子树），由调用方提供。
func BuildHandler(log *slog.Logger, static fs.FS, opts Options) http.Handler {
	// Console 总线（P4a，PLUGIN-CONSOLE-DESIGN §4）：宿主日志与插件/Room 日志
	// 汇入单一时间线——log 包裹多路 handler（原输出不动 + 总线镜像）。
	bus := console.New(20000)
	log = slog.New(console.MultiHandler(log.Handler(), bus.SlogHandler("host")))

	cs := container.NewContainerRoom(buildProvider(opts.ExeDir, bus), log)
	// 空闲回收（ARCHITECTURE.md §6.2 落地）：最后一名成员离开 10 分钟后自毁。
	// 子进程插件随 Plugin.Close 退出——进程不再累积。
	cs.Rooms.SetIdleGrace(10 * time.Minute)

	// 会话认证（系统能力）：HTTP 端点 + gate WS 升级校验
	sessions := auth.New(auth.NewMemoryStore())

	mux := http.NewServeMux()
	sessions.RegisterRoutes(mux, log)
	mux.Handle("/ws", gate.New(cs, log, sessions).Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// WS 连接配置：server 模式空 wsBase（前端用 location.host + cookie）；
	// desktop 模式下发回环地址 + 会话票据（gate 以 ?ticket= 校验）。
	mux.HandleFunc("/api/ws-config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if opts.WSBase == "" {
			_ = json.NewEncoder(w).Encode(map[string]string{"wsBase": ""})
			return
		}
		token := sessions.TokenFromRequest(r)
		if token == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"wsBase": opts.WSBase, "ticket": token})
	})

	// 契约 #1（shell boot）：节点身份发现
	mux.HandleFunc("/.well-known/cloudillo/id-tag", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"idTag":"localhost"}`))
	})

	// Console（P4a，PLUGIN-CONSOLE-DESIGN §4）：SSE 实时流 + 来源树。会话鉴权；
	// 慢消费被总线断开时客户端 EventSource 自动重连，带 Last-Event-ID 从 ring 补齐。
	mux.HandleFunc("/api/console/sources", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.FromRequest(r); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sources": bus.Sources()})
	})
	mux.HandleFunc("/api/console/stream", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.FromRequest(r); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		q := r.URL.Query()
		var sources []string
		for _, s := range strings.Split(q.Get("sources"), ",") {
			if strings.TrimSpace(s) != "" {
				sources = append(sources, s)
			}
		}
		level := q.Get("level")
		if level == "" {
			level = "INFO"
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		writeSSE(w, console.Entry{}, true) // 重连注释行：立即确立流

		last := uint64(0)
		if v := r.Header.Get("Last-Event-ID"); v != "" {
			last, _ = strconv.ParseUint(v, 10, 64)
		}
		if v := q.Get("lastEventId"); v != "" {
			last, _ = strconv.ParseUint(v, 10, 64)
		}
		for _, e := range bus.Replay(last, sources, level) {
			writeSSE(w, e, false)
		}
		flusher.Flush()

		sub := bus.Subscribe(sources, level)
		defer bus.Cancel(sub)
		keep := time.NewTicker(15 * time.Second)
		defer keep.Stop()
		for {
			select {
			case e, ok := <-sub.Chan():
				if !ok {
					return // 慢消费被断开：客户端重连补齐
				}
				writeSSE(w, e, false)
				flusher.Flush()
			case <-keep.C:
				_, _ = io.WriteString(w, ": keepalive\n\n")
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})

	// 契约 #2：shell 菜单/卡片的数据源 = spi 配方表（import 即注册的插件自动出现）
	mux.HandleFunc("/api/apps", func(w http.ResponseWriter, _ *http.Request) {
		type appInfo struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		apps := []appInfo{}
		for _, r := range spi.All() {
			apps = append(apps, appInfo{Type: r.Type, Name: r.DisplayName})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apps)
	})

	// 插件 API 面（D1b，app/ARCHITECTURE.md §4.5）：
	//   POST /api/plugin/{type}/{id}，载荷 = [2字节 type][protobuf]，
	//   主干只做 鉴权 → 定位 Room 的插件实例 → 字节透传（透明二进制）。
	//   应答 HTTP 状态 = 插件回帧 err_code（0=200），body = 应答 payload 原样。
	mux.HandleFunc("/api/plugin/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if _, ok := sessions.FromRequest(r); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// 路径解析：/api/plugin/{type}/{id}（id 不含 /）
		rest := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), "/api/plugin/"), "/")
		seg := strings.SplitN(rest, "/", 2)
		if len(seg) != 2 || seg[0] == "" || seg[1] == "" {
			http.Error(w, "need /api/plugin/{type}/{id}", http.StatusBadRequest)
			return
		}
		typeName, docID := seg[0], seg[1]

		known := false
		for _, rec := range spi.All() {
			if rec.Type == typeName {
				known = true
				break
			}
		}
		if !known {
			http.Error(w, "unknown plugin type", http.StatusNotFound)
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, apiMaxBodyBytes))
		if err != nil {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}

		identity, _ := sessions.FromRequest(r)
		code, resp, err := cs.Api(docID, typeName, identity, r.Context(), body)
		if err != nil {
			log.Error("plugin api bridge", "type", typeName, "id", docID, "err", err)
			http.Error(w, "plugin api error", http.StatusBadGateway)
			return
		}
		if code == 0 {
			code = http.StatusOK
		}
		w.WriteHeader(int(code))
		_, _ = w.Write(resp)
	})

	// 前端：shell（/）与插件（/apps/<type>/）。WebDir 为 shell 开发热更时替代。
	shellFS := fs.FS(shellSub(static, opts.WebDir))
	mux.Handle("/", spaHandler(shellFS))

	mux.Handle("/apps/", appsHandler(appsSub(static)))

	return mux
}

// buildProvider 按 Recipe 声明组装 Provider：Subprocess 插件走 goplugin
// 子进程，其余走 Local（spi 注册表工厂）——registry 里手写的 providerRouter
// 由此消失，"插件跑在哪"完全由插件自己的 Recipe 声明决定。
func buildProvider(exeDir string, sink *console.Bus) types.Provider {
	sub := map[string]bool{}
	for _, r := range spi.All() {
		if r.Subprocess {
			sub[r.PluginName] = true
		}
	}
	if len(sub) == 0 {
		return spi.NewProvider()
	}
	return &providerRouter{gp: goplugin.New(exeDir, sink), local: spi.NewProvider(), sub: sub}
}

type providerRouter struct {
	gp    *goplugin.GoPlugin
	local types.Provider
	sub   map[string]bool
}

func (r *providerRouter) Instantiate(name string) (types.Plugin, error) {
	if r.sub[name] {
		return r.gp.Instantiate(name)
	}
	return r.local.Instantiate(name)
}

func (r *providerRouter) Close() error {
	if r.gp != nil {
		return r.gp.Close()
	}
	return nil
}

// writeSSE 写一条 Server-Sent Event；comment=true 时输出注释行（用于立即冲开响应头）。
func writeSSE(w io.Writer, e console.Entry, comment bool) {
	if comment {
		_, _ = io.WriteString(w, ": stream\n\n")
		return
	}
	data, _ := json.Marshal(e)
	_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, data)
}

func shellSub(static fs.FS, webDir string) fs.FS {
	if webDir != "" {
		return os.DirFS(webDir)
	}
	sub, err := fs.Sub(static, "shell")
	if err != nil {
		panic(err)
	}
	return sub
}

func appsSub(static fs.FS) fs.FS {
	sub, err := fs.Sub(static, "apps")
	if err != nil {
		panic(err)
	}
	return sub
}

// mimeByExt 显式 MIME 表：Windows 下 Go 的 mime 包会读注册表，
// 注册表里 .css 若被关联成 text/plain 就会把样式表拒之门外（strict MIME checking）。
var mimeByExt = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".html":  "text/html; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".map":   "application/json",
	".wasm":  "application/wasm",
}

func setStaticHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Embedder-Policy", "credentialless")
}

// spaHandler 伺服 shell：MIME 显式化 + SPA 路由兜底（无扩展名且文件不存在 → index.html）。
// 入口 HTML 永远 no-cache：旧 HTML 会引用已被 emptyOutDir 清掉的旧资产。
func spaHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setStaticHeaders(w)
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		serveHTML := p == ""
		if p != "" {
			if _, err := fs.Stat(dist, p); err != nil {
				if path.Ext(p) != "" {
					http.NotFound(w, r)
					return
				}
				r.URL.Path = "/"
				serveHTML = true
			} else {
				if ct, ok := mimeByExt[strings.ToLower(path.Ext(p))]; ok {
					w.Header().Set("Content-Type", ct) // http.serveFile 见已设置则不覆盖
				}
				serveHTML = strings.EqualFold(path.Ext(p), ".html")
			}
		}
		if serveHTML {
			w.Header().Set("Cache-Control", "no-cache") // 入口不缓存，杜绝旧版本引用
		}
		fileServer.ServeHTTP(w, r)
	})
}

// appsHandler 伺服插件前端（/apps/<type>/...）：按插件目录做 SPA 兜底——
// /apps/<type>/ 深路由回落到该插件自己的 index.html，互相不串。
// 注意：不用 http.FileServer——它对 /index.html 结尾的路径会强制 301 回目录，
// 在 /apps/<type>/ 前缀下会形成循环。这里用 ServeContent 直出。
func appsHandler(root fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setStaticHeaders(w)
		p := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), "/apps/"), "/")
		if p == "" {
			http.NotFound(w, r)
			return
		}
		seg := strings.SplitN(p, "/", 2)
		app := seg[0]
		rest := ""
		if len(seg) > 1 {
			rest = seg[1]
		}
		if _, err := fs.Stat(root, app); err != nil {
			http.NotFound(w, r)
			return
		}
		target := app
		if rest != "" {
			target = app + "/" + rest
		}
		st, err := fs.Stat(root, target)
		if err != nil {
			if rest == "" || path.Ext(rest) != "" {
				http.NotFound(w, r)
				return
			}
			target = app + "/index.html" // 该插件自己的 SPA 兜底
			st, err = fs.Stat(root, target)
			if err != nil {
				http.NotFound(w, r)
				return
			}
		}
		if st.IsDir() {
			target = path.Join(target, "index.html")
			if st, err = fs.Stat(root, target); err != nil {
				http.NotFound(w, r)
				return
			}
		}
		if ct, ok := mimeByExt[strings.ToLower(path.Ext(target))]; ok {
			w.Header().Set("Content-Type", ct)
		}
		if strings.EqualFold(path.Ext(target), ".html") {
			w.Header().Set("Cache-Control", "no-cache") // 入口 HTML 不缓存
		}
		f, err := root.Open(target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		rs, ok := f.(io.ReadSeeker)
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, path.Base(target), st.ModTime(), rs)
	})
}
