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
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"context"

	"github.com/coder/websocket"

	"roomillo/runtime/auth"
	"roomillo/runtime/console"
	"roomillo/runtime/container"
	"roomillo/runtime/gate"
	"roomillo/runtime/jobs"
	"roomillo/runtime/plugininstall"
	"roomillo/runtime/provider/goplugin"
	"roomillo/runtime/proxy"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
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
	// ---- 动态插件（P3，DYNAMIC-PLUGINS-PLAN §6；desktop 默认开、server 默认关）----
	// DynamicDir 是动态安装区（installed/）。空 = 不启用。
	DynamicDir string
	// StagingDir 是上传/解压中转目录（空则用 DynamicDir 同级 staging/）。
	StagingDir string
	// EnableDynamicInstall 开启管理写操作（安装/卸载/更新）与启动扫描；
	// Console 观测不受影响（日志只读）。
	EnableDynamicInstall bool
	// MaxUploadBytes 上传 zip 上限（默认 256MiB）。
	MaxUploadBytes int64
	// HostVersion 宿主版本号（min_host_version 校验用）。
	HostVersion string
	// IdentitySource 身份验证源（D20）：nil = PoC 免密（PC 端默认）；
	// server 多人容器配 LDAP（auth.NewLdapSource）。
	IdentitySource auth.IdentitySource
	// JobsWorkers 宿主任务执行器并发数（默认 2；0 = 不启用任务面）。
	JobsWorkers int
}

// apiMaxBodyBytes 插件 API 面请求体上限（8MiB，量级参考 diwan updatelog 帧；
// ARCHITECTURE.md §4.5：per-type 可调留给插件侧）。
const apiMaxBodyBytes = 8 << 20

// startTime 宿主进程起点（/api/system uptime 用）。
var startTime = time.Now()

// pluginListEntry 是管理列表条目：注册表 Info + 进程观测摘要（行内直读，
// 免 N+1 详情拉取）。Procs 只含子进程实例；upstream 端口来自注册的 URL。
type pluginListEntry struct {
	plugininstall.Info
	Procs []goplugin.ProcStatus `json:"procs,omitempty"`
	Port  string               `json:"port,omitempty"`
}

// BuildHandler 组装全部路由。
// static 是前端产物根（shell/、apps/<type>/ 两棵子树），由调用方提供。
func BuildHandler(log *slog.Logger, static fs.FS, opts Options) http.Handler {
	// Console 总线（P4a，PLUGIN-CONSOLE-DESIGN §4）：宿主日志与插件/Room 日志
	// 汇入单一时间线——log 包裹多路 handler（原输出不动 + 总线镜像）。
	bus := console.New(20000)
	log = slog.New(console.MultiHandler(log.Handler(), bus.SlogHandler("host")))

	provider := buildProvider(opts.ExeDir, bus)
	cs := container.NewContainerRoom(provider, log)
	// 空闲回收（ARCHITECTURE.md §6.2 落地）：最后一名成员离开 10 分钟后自毁。
	// 子进程插件随 Plugin.Close 退出——进程不再累积。
	cs.Rooms.SetIdleGrace(10 * time.Minute)

	// 会话认证（系统能力）：HTTP 端点 + gate WS 升级校验。
	// IdentitySource 非 nil 时登录须先过凭据验证（LDAP 客户端，D20）。
	sessions := auth.NewWithSource(auth.NewMemoryStore(), opts.IdentitySource)

	// 反代处理器（P8）：/apps 分流用；Stats 供管理页/插件视角读取。
	// lookup 即时读 spi 注册表（动态安装免重启）；身份按 permissions.identity 分级。
	upstreamSecretWritten := map[string]bool{} // 已落盘密钥的 upstream 类型（幂等护栏）
	upstreamLookup := func(typeName string, req *http.Request) (proxy.Target, bool) {
		for _, rec := range spi.All() {
			if rec.Type == typeName && rec.Upstream != "" {
				grade := "id"
				if rec.Permissions != nil && rec.Permissions.Identity != "" {
					grade = rec.Permissions.Identity
				}
				// T2（FILE-TOKEN-DESIGN §4）：per-plugin 验签密钥——首次遇到该
				// upstream 类型时生成并落盘 installed/<type>/shared_secret，
				// 上游启动读取自验；宿主全量 secret 永不出进程。
				if opts.DynamicDir != "" {
					if !upstreamSecretWritten[typeName] {
						if b64, err := sessions.EnsurePluginSecret(typeName); err != nil {
							log.Warn("upstream 密钥生成失败", "type", typeName, "err", err)
						} else {
							dir := filepath.Join(opts.DynamicDir, typeName)
							if mkErr := os.MkdirAll(dir, 0o755); mkErr == nil {
								if wErr := os.WriteFile(filepath.Join(dir, "shared_secret"), []byte(b64), 0o600); wErr != nil {
									log.Warn("upstream 密钥落盘失败", "type", typeName, "err", wErr)
								} else {
									upstreamSecretWritten[typeName] = true
									log.Info("upstream 验签密钥已分发", "type", typeName, "path", filepath.Join(dir, "shared_secret"))
								}
							}
						}
					}
				}
				identity, _ := sessions.FromRequest(req)
				return proxy.Target{
					URL: rec.Upstream, Prefixes: rec.ProxyPrefixes,
					Identity: grade, IdentityID: identity,
				}, true
			}
		}
		return proxy.Target{}, false
	}
	proxyH := proxy.New(upstreamLookup, bus, log, sessions)

	// 动态插件（P3）：installed/ 扫描即注册表；管理写操作受 EnableDynamicInstall 门禁。
	var installer *plugininstall.Manager
	if opts.DynamicDir != "" {
		staging := opts.StagingDir
		if staging == "" {
			staging = filepath.Join(filepath.Dir(opts.DynamicDir), "staging")
		}
		installer = plugininstall.New(opts.DynamicDir, staging, log, opts.HostVersion, opts.MaxUploadBytes)
		installer.SetRuntimeHooks(
			func(backend string) bool { // 内置引擎判定：注册表里有同名进程内插件
				for _, r := range spi.All() {
					if r.PluginName == backend && !r.Subprocess && r.Upstream == "" {
						return true
					}
				}
				return false
			},
			provider.KillPlugin,
			cs.Rooms.ActiveByType,
		)
		installer.Scan() // 启动扫描（D4：合格注册、不合格隔离）

		// D23 拷包即装（2026-10-10 用户定调）：origin/（exe 同级固定目录）+
		// exe 同级散落的压缩包（zip/tar/tar.gz/rar）→ 自动装进 installed/。
		// 成功/已存在归档 origin/installed/，失败 origin/failed/；事件进 Console。
		origin := filepath.Join(filepath.Dir(opts.ExeDir), "origin")
		_ = os.MkdirAll(origin, 0o755)
		stopDrop := make(chan struct{})
		go plugininstall.StartDropWatcher(installer, origin, []string{origin, filepath.Dir(opts.ExeDir)},
			func(level, source, msg string) { bus.Publish(level, source, msg) }, stopDrop)
	}

	mux := http.NewServeMux()

	// 宿主任务执行器（C3，COLLAB-DESIGN §3）：注册表 + worker 池 + 取消。
	// JobsWorkers=0 时不启用任务面。演示任务端点仅用于任务中心联调。
	var runner *jobs.Runner
	if opts.JobsWorkers > 0 {
		runner = jobs.New(opts.JobsWorkers)
		mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			plugininstall.HTTPData(w, runner.List())
		})
		mux.HandleFunc("/api/jobs/", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			id := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), "/api/jobs/"), "/")
			if strings.HasSuffix(id, "/cancel") {
				id = strings.TrimSuffix(id, "/cancel")
				if !runner.Cancel(id) {
					plugininstall.HTTPError(w, http.StatusConflict, "任务不存在或已到终态")
					return
				}
				plugininstall.HTTPData(w, map[string]string{"id": id, "status": "canceled"})
				return
			}
			j, ok := runner.Get(id)
			if !ok {
				plugininstall.HTTPError(w, http.StatusNotFound, "任务不存在")
				return
			}
			plugininstall.HTTPData(w, j)
		})
		mux.HandleFunc("POST /api/jobs/demo", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			identity, _ := sessions.FromRequest(r)
			id, err := runner.Submit(jobs.Spec{
				Kind:  "demo",
				Owner: identity,
				OnDone: func(j jobs.Job, _ any) {
					log.Info("job finished", "id", j.ID, "kind", j.Kind, "status", j.Status, "err", j.Err)
				},
				Run: func(ctx context.Context, report func(int, string)) (any, error) {
					for p := 0; p <= 100; p += 10 {
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						report(p, fmt.Sprintf("进度 %d%%", p))
						select {
						case <-time.After(400 * time.Millisecond):
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					return "演示任务完成", nil
				},
				Post: func(fn func()) { fn() }, // 宿主任务无源 Room 可回流——直接完成
			})
			if err != nil {
				plugininstall.HTTPError(w, http.StatusInternalServerError, err.Error())
				return
			}
			plugininstall.HTTPData(w, map[string]string{"id": id})
		})
	}

	sessions.RegisterRoutes(mux, log)
	mux.Handle("/ws", gate.New(cs, log, sessions).Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// /api/* 未匹配路径兜底：JSON 404，绝不落 SPA HTML（对齐 diwan 01 §4.5——
	// "API 404 被当成功"是一类真实事故；最长前缀匹配不会遮蔽上面已注册的具体路由）。
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{"code": "not_found", "message": "unknown api path: " + r.URL.Path},
			"time":  time.Now().Unix(),
		})
	})

	// WS 连接配置：server 模式空 wsBase（前端用 location.host + cookie）；
	// desktop 模式下发回环地址 + 会话票据（gate 以 ?ticket= 校验）。
	// T4（FILE-TOKEN-DESIGN）：?scope= 非空时改发 scoped JWT 票据（收窄 query
	// 泄露面——泄露损失=单资源×单等级×短时效）；无 scope 仍发全会话票据
	//（鸡生蛋：拿 scoped 票据前总得有一次全权传递，由 cookie 会话承担）。
	mux.HandleFunc("/api/ws-config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if opts.WSBase == "" {
			_ = json.NewEncoder(w).Encode(map[string]string{"wsBase": ""})
			return
		}
		identity, ok := sessions.FromRequest(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		token := ""
		if q := r.URL.Query().Get("scope"); q != "" {
			sc, scopeOK := auth.ParseScope(q)
			if !scopeOK {
				plugininstall.HTTPError(w, http.StatusBadRequest, "scope 不在白名单")
				return
			}
			ttl := 3600 * time.Second
			if sc.Kind == auth.ScopeApp {
				ttl = 300 * time.Second
			}
			t, err := sessions.MintToken(identity, q, ttl)
			if err != nil {
				plugininstall.HTTPError(w, http.StatusInternalServerError, err.Error())
				return
			}
			token = t
		} else {
			token = sessions.TokenFromRequest(r)
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		// httpBase：desktop 下 WebView→assetserver 不支持流式响应（SSE 与 WS 同因，
		// WS 已绕行直连回环）——Console 的 EventSource 也直连此地址 + ticket。
		_ = json.NewEncoder(w).Encode(map[string]string{
			"wsBase":   opts.WSBase,
			"ticket":   token,
			"httpBase": strings.Replace(opts.WSBase, "ws://", "http://", 1),
		})
	})

	// access-token（T4，对齐 cloudillo GET /auth/access-token 的会话分支——03 §10.4）：
	// 会话持有者按需铸 scoped token，scope 白名单 fail-closed；min(请求, 实际) 在
	// PoC 无 per-room ACL 时=会话存在即满（D5 protected ranges 落地后收口）。
	// 只收不放：scoped token 本身不带会话语义，无升级路径可走。
	mux.HandleFunc("GET /api/access-token", func(w http.ResponseWriter, r *http.Request) {
		identity, ok := sessions.FromRequest(r)
		if !ok {
			plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		q := r.URL.Query().Get("scope")
		sc, scopeOK := auth.ParseScope(q)
		if !scopeOK {
			plugininstall.HTTPError(w, http.StatusBadRequest, "scope 不在白名单（app:<type>:<grade> | room:<id>:<grade> | host:console）")
			return
		}
		ttl := 3600 * time.Second
		if sc.Kind == auth.ScopeApp {
			ttl = 300 * time.Second
		}
		token, err := sessions.MintToken(identity, q, ttl)
		if err != nil {
			plugininstall.HTTPError(w, http.StatusBadRequest, err.Error())
			return
		}
		plugininstall.HTTPData(w, map[string]string{"token": token, "scope": q})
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
	// 前端生命周期日志（浏览器侧 → Console，分级）：shell 的登录/登出/
	// 沙盒打开关闭等事件，来源 web/<source>。静默失败不影响页面。
	mux.HandleFunc("POST /api/console/client-log", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.FromRequest(r); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			Level  string `json:"level"`
			Source string `json:"source"`
			Msg    string `json:"msg"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || strings.TrimSpace(req.Msg) == "" {
			http.Error(w, "need {level,source,msg}", http.StatusBadRequest)
			return
		}
		switch strings.ToUpper(req.Level) {
		case "DEBUG", "INFO", "WARN", "ERROR":
			req.Level = strings.ToUpper(req.Level)
		default:
			req.Level = "INFO"
		}
		src := "web/shell"
		if s := req.Source; s != "" {
			var b strings.Builder
			for _, c := range strings.ToLower(s) {
				if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
					b.WriteRune(c)
				}
			}
			if b.Len() > 0 {
				src = "web/" + b.String()
			}
		}
		bus.Publish(req.Level, src, req.Msg)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/console/ws", func(w http.ResponseWriter, r *http.Request) {
		// Console 日志流走 WebSocket（2026-10-10 由 SSE 迁移——用户定调：流式通道
		// 统一 WS 家族，消灭 SSE 分支）。凭证双路与 gate 同型：
		//   server：同源 cookie；
		//   desktop：?ticket=（WebView→assetserver 不支持 upgrade/流式，前端直连回环）。
	// 协议：首帧客户端 {"op":"subscribe","level":..,"sources":[..],"lastEventId":N}
	// → 服务端回放 ring（lastEventId 之后）再转实时；每条 {"op":"entry","e":{...}}；
	// 15s keepalive {"op":"keep"}；慢消费被总线断开→关连接，客户端带 lastEventId 重连补齐。
	// T4（FILE-TOKEN-DESIGN）：带 scope 的 token 必须是 host:console——fail-closed；
	// cookie / 全会话票据照旧（scope 空 = 全权）。
	identity, scope, ok := "", "", false
	if id, ok2 := sessions.FromRequest(r); ok2 {
		identity, ok = id, true
	} else {
		identity, scope, ok = sessions.QueryCredential(r)
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if scope != "" {
		if sc, parseOK := auth.ParseScope(scope); !parseOK || sc.Kind != auth.ScopeConsole {
			log.Warn("console ws: token scope 不适用", "scope", scope)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	_ = identity // 身份暂不参与日志流过滤（Console 是宿主级视图）；留作审计接入点
		conn, err := websocketAccept(w, r)
		if err != nil {
			log.Warn("console ws 升级失败", "err", err)
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")

		// 首帧订阅参数
		var subReq struct {
			Op          string   `json:"op"`
			Level       string   `json:"level"`
			Sources     []string `json:"sources"`
			LastEventID uint64   `json:"lastEventId"`
		}
		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		if err := json.Unmarshal(data, &subReq); err != nil || subReq.Op != "subscribe" {
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"op":"error","msg":"first frame must be subscribe"}`))
			return
		}
		if subReq.Level == "" {
			subReq.Level = "INFO"
		}

		writeMsg := func(v any) bool {
			b, err := json.Marshal(v)
			if err != nil {
				return false
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second) // 单条写超时防慢消费者拖死
			defer cancel()
			return conn.Write(ctx, websocket.MessageText, b) == nil
		}

		for _, e := range bus.Replay(subReq.LastEventID, subReq.Sources, subReq.Level) {
			if !writeMsg(map[string]any{"op": "entry", "e": e}) {
				return
			}
		}
		sub := bus.Subscribe(subReq.Sources, subReq.Level)
		defer bus.Cancel(sub)
		keep := time.NewTicker(15 * time.Second)
		defer keep.Stop()
		for {
			select {
			case e, ok := <-sub.Chan():
				if !ok {
					return // 慢消费被断开：客户端带 lastEventId 重连补齐
				}
				if !writeMsg(map[string]any{"op": "entry", "e": e}) {
					return
				}
			case <-keep.C:
				if !writeMsg(map[string]any{"op": "keep"}) {
					return
				}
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

	// 系统信息（PC 端系统视图）：运行时元数据 + 反代规则/计数。只含宿主结构性
	// 信息（观测边界同管理页——rtdb 内容与任务内容不在此展示）。
	mux.HandleFunc("GET /api/system", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.FromRequest(r); !ok {
			plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		rules := []map[string]any{}
		for _, rec := range spi.All() {
			if rec.Upstream == "" {
				continue // 反代规则只列 upstream 形态（F3/F4）
			}
			grade := "id"
			if rec.Permissions != nil && rec.Permissions.Identity != "" {
				grade = rec.Permissions.Identity
			}
			st := proxyH.Stats(rec.Type)
			rules = append(rules, map[string]any{
				"type": rec.Type, "name": rec.DisplayName,
				"upstream": rec.Upstream, "prefixes": rec.ProxyPrefixes,
				"identity": grade, "requests": st.Requests, "errors": st.Errors,
			})
		}
		plugininstall.HTTPData(w, map[string]any{
			"host": map[string]any{
				"version":    opts.HostVersion,
				"goos":       runtime.GOOS,
				"goarch":     runtime.GOARCH,
				"numCPU":     runtime.NumCPU(),
				"goroutines": runtime.NumGoroutine(),
				"heapMB":     int64(ms.HeapAlloc) >> 20,
				"sysMB":      int64(ms.Sys) >> 20,
				"uptimeSec":  int64(time.Since(startTime).Seconds()),
			},
			"proxy": rules,
		})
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

	// 动态插件管理面（P3，DYNAMIC-PLUGINS-PLAN §6）：读开放；写操作受
	// EnableDynamicInstall 门禁（desktop 默认开、server 默认关，D8）。
	// 响应走 §3.12 封套（{data} / {error:{code,message}}）。
	if installer != nil {
		mux.HandleFunc("/api/plugins", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			// 列表混入进程观测摘要（管理页行内直读：pid/内存/CPU/存活）与
			// upstream 端口——结构性信息，rtdb 内容与任务内容不在此展示。
			infos := installer.List()
			out := make([]pluginListEntry, 0, len(infos))
			for _, info := range infos {
				e := pluginListEntry{Info: info, Procs: provider.ProcInfo(info.Type)}
				if info.Upstream != "" {
					if u, err := url.Parse(info.Upstream); err == nil {
						e.Port = u.Port()
						if e.Port == "" && u.Scheme == "https" {
							e.Port = "443"
						} else if e.Port == "" && u.Scheme == "http" {
							e.Port = "80"
						}
					}
				}
				out = append(out, e)
			}
			plugininstall.HTTPData(w, out)
		})
		mux.HandleFunc("/api/plugins/install", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if !opts.EnableDynamicInstall {
				plugininstall.HTTPError(w, http.StatusForbidden, "当前部署未启用动态安装")
				return
			}
			if r.Method != http.MethodPost {
				plugininstall.HTTPError(w, http.StatusMethodNotAllowed, "POST only")
				return
			}
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				plugininstall.HTTPError(w, http.StatusBadRequest, "需要 multipart 表单")
				return
			}
			meta := readFormMeta(r)
			if file, _, err := r.FormFile("file"); err == nil {
				defer file.Close()
				mf, err := installer.InstallZip(file, meta)
				if err != nil {
					plugininstall.HTTPError(w, http.StatusBadRequest, err.Error())
					return
				}
				plugininstall.HTTPData(w, mf)
				return
			}
			// manifest-only（D17，F3 纯壳代理最轻形态）
			if meta.Type == "" || meta.Name == "" {
				plugininstall.HTTPError(w, http.StatusBadRequest, "manifest-only 注册需要 type/name 字段")
				return
			}
			upstream := r.FormValue("upstream")
			if upstream == "" {
				plugininstall.HTTPError(w, http.StatusBadRequest, "manifest-only 注册需要 upstream URL")
				return
			}
			mf, err := installer.RegisterForm(*meta, upstream, r.FormValue("identity"))
			if err != nil {
				plugininstall.HTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			plugininstall.HTTPData(w, mf)
		})
		mux.HandleFunc("/api/plugins/", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := sessions.FromRequest(r); !ok {
				plugininstall.HTTPError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			// /api/plugins/{type}[/{action}]
			rest := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), "/api/plugins/"), "/")
			seg := strings.SplitN(rest, "/", 2)
			if seg[0] == "" {
				plugininstall.HTTPError(w, http.StatusNotFound, "need plugin type")
				return
			}
			typeName := seg[0]
			action := ""
			if len(seg) > 1 {
				action = seg[1]
			}
			if !opts.EnableDynamicInstall && action != "" {
				plugininstall.HTTPError(w, http.StatusForbidden, "当前部署未启用动态安装")
				return
			}
			switch {
			case action == "":
				for _, info := range installer.List() {
					if info.Type == typeName {
						// 插件视角详情（观测元指标）：进程/房间/反代计数/宿主任务数。
						// 数据全部来自宿主结构性信息——rtdb 内容与任务内容不在此展示。
						var running int
						if runner != nil {
							for _, j := range runner.List() {
								if j.Status == jobs.StatusRunning {
									running++
								}
							}
						}
						plugininstall.HTTPData(w, map[string]any{
							"info":         info,
							"processes":    provider.ProcInfo(info.Type),
							"rooms":        cs.Rooms.RoomSummaries(info.Type),
							"proxy":        proxyH.Stats(info.Type),
							"jobs_running": running,
						})
						return
					}
				}
				plugininstall.HTTPError(w, http.StatusNotFound, "插件不存在")
			case action == "rename" && r.Method == http.MethodPost:
				var req struct {
					Name string `json:"name"`
				}
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
					plugininstall.HTTPError(w, http.StatusBadRequest, "need {name}")
					return
				}
				if err := installer.Rename(typeName, req.Name); err != nil {
					plugininstall.HTTPError(w, http.StatusBadRequest, err.Error())
					return
				}
				plugininstall.HTTPData(w, map[string]string{"type": typeName, "name": req.Name})
			case action == "uninstall" && r.Method == http.MethodPost:
				if err := installer.Uninstall(typeName); err != nil {
					plugininstall.HTTPError(w, http.StatusConflict, err.Error())
					return
				}
				plugininstall.HTTPData(w, map[string]string{"type": typeName, "status": "uninstalled"})
			case action == "update" && r.Method == http.MethodPost:
				if err := r.ParseMultipartForm(32 << 20); err != nil {
					plugininstall.HTTPError(w, http.StatusBadRequest, "需要 multipart 表单")
					return
				}
				file, _, err := r.FormFile("file")
				if err != nil {
					plugininstall.HTTPError(w, http.StatusBadRequest, "需要 zip 文件字段 file")
					return
				}
				defer file.Close()
				mf, err := installer.Update(typeName, file)
				if err != nil {
					plugininstall.HTTPError(w, http.StatusConflict, err.Error())
					return
				}
				plugininstall.HTTPData(w, mf)
			default:
				plugininstall.HTTPError(w, http.StatusNotFound, "unknown action")
			}
		})
	}

	// 前端：shell（/）与插件（/apps/<type>/）。WebDir 为 shell 开发热更时替代。
	shellFS := fs.FS(shellSub(static, opts.WebDir))
	mux.Handle("/", spaHandler(shellFS))

	// /apps/<type>/：upstream 类型先走宿主内建反代（D14），其余走 overlay 静态（D7）。
	// upstreamLookup/proxyH 已在装配段定义（见 provider 创建之后）。
	var appRoots []fs.FS
	if opts.DynamicDir != "" {
		appRoots = append(appRoots, os.DirFS(opts.DynamicDir))
	}
	appRoots = append(appRoots, appsSub(static))

	// 【移植适配】legacy 瓦片直读:slg_hex_map 的瓦片由原 slg_map 服务器(:8080)在
	// 移动时动态生成写盘(feeder→tilegen→SaveTileToDisk,路径硬编码在其源码;
	// 宿主与 8080 同机,直接读同一磁盘目录——不需要 8080 出路由)。
	// TODO(S2): tilegen 移入 slg_hex_map 插件后端后,改由插件伺服并删除本路由;
	// 届时目录进插件配置,并按 mapId 增加隔离维度(设计已定:数据按 mapId 隔离)。
	legacyTilesDir := os.Getenv("SLG_TILES_DIR")
	if legacyTilesDir == "" {
		legacyTilesDir = "E:/Proj/slg_map/frontend/public/tiles"
	}
	// 【S2】插件生成瓦片目录(slg_hex_map 插件后端 tilesvc 的输出,优先于 legacy 静态):
	// 缺省 = 宿主 exeDir/plugins/data/slg_hex_map/tiles,与插件子进程缺省输出
	// (exeDir/data/slg_hex_map/tiles,exe 在 plugins/ 下)落到同一路径;
	// SLGHEXMAP_TILES_DIR 可同时覆盖两侧。
	var genTilesDirs []string
	if d := os.Getenv("SLGHEXMAP_TILES_DIR"); d != "" {
		genTilesDirs = append(genTilesDirs, d)
	} else if exe, err := os.Executable(); err == nil {
		// 候选 1:bin/plugins 布局(插件 exe = exeDir/plugins/slg_hex_map.exe);
		// 候选 2:installed 布局(插件 exe = exeDir/../installed/slg_hex_map/slg_hex_map.exe)。
		genTilesDirs = append(genTilesDirs,
			filepath.Join(filepath.Dir(exe), "plugins", "data", "slg_hex_map", "tiles"),
			filepath.Join(filepath.Dir(exe), "..", "installed", "slg_hex_map", "data", "slg_hex_map", "tiles"),
		)
	}
	// 【移植适配】legacy 数据面反代(HTTP+WS 统一):slg_hex_map 前端的数据 WS 与
	// 动态瓦片仍在原 slg_map 服务器(:8080)——VIEWPORT_SYNC→feeder→瓦片生成、
	// SPRITE_CHUNK_UPDATE 二进制帧、march 等均由它承载。strip /legacy 前缀;
	// WS 升级由 httputil 反代透传(Go 1.12+ 支持)。TODO(S2): 数据面移入插件后删除。
	// 目标显式 127.0.0.1（localhost 在 Linux 会先解析 [::1]，legacy 服务只听 v4 时
	// 会出现 dial tcp [::1]:8080 connection refused 的假故障，2026-11-07 实测）。
	legacyProxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:8080"})
	legacyDirector := legacyProxy.Director
	legacyProxy.Director = func(req *http.Request) {
		legacyDirector(req)
		req.URL.Path = strings.TrimPrefix(req.URL.Path, "/legacy")
		req.Host = "127.0.0.1:8080"
	}
	mux.HandleFunc("/legacy/", legacyProxy.ServeHTTP)

	mux.HandleFunc("/legacy-tiles/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/legacy-tiles/")
		rel = strings.ReplaceAll(rel, "..", "")
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		// S2:插件新生成的瓦片优先(调色板重生成后的色以插件为准),
		// 未生成的仍回退原工程静态瓦片。
		for _, dir := range genTilesDirs {
			genPath := filepath.Join(dir, filepath.FromSlash(rel))
			if st, err := os.Stat(genPath); err == nil && !st.IsDir() {
				http.ServeFile(w, r, genPath)
				return
			}
		}
		http.ServeFile(w, r, filepath.Join(legacyTilesDir, filepath.FromSlash(rel)))
	})

	mux.HandleFunc("/apps/", func(w http.ResponseWriter, r *http.Request) {
		if proxyH.Handle(w, r) {
			return
		}
		appsHandler(appRoots...).ServeHTTP(w, r)
	})

	return mux
}

// buildProvider 按 Recipe 声明组装 Provider：Subprocess 插件走 goplugin
// 子进程，其余走 Local（spi 注册表工厂）。Subprocess 判定**即时查注册表**
// （D6：动态安装/卸载免重启生效）；router 引用保留供卸载杀子进程。
func buildProvider(exeDir string, sink *console.Bus) *providerRouter {
	return &providerRouter{gp: goplugin.New(exeDir, sink), local: spi.NewProvider()}
}

type providerRouter struct {
	gp    *goplugin.GoPlugin
	local types.Provider
}

func (r *providerRouter) subprocessByName(name string) bool {
	for _, rec := range spi.All() {
		if rec.PluginName == name {
			return rec.Subprocess
		}
	}
	return false
}

func (r *providerRouter) Instantiate(name string) (types.Plugin, error) {
	if r.subprocessByName(name) {
		return r.gp.Instantiate(name)
	}
	return r.local.Instantiate(name)
}

// KillPlugin 杀掉某插件全部子进程实例（动态插件卸载，DYNAMIC-PLUGINS-PLAN §7）。
func (r *providerRouter) KillPlugin(name string) { r.gp.KillByName(name) }

// ProcInfo 返回某插件的子进程实例观测（管理页进程查看用）；进程内/无实例返回空。
func (r *providerRouter) ProcInfo(name string) []goplugin.ProcStatus {
	if r.gp == nil {
		return []goplugin.ProcStatus{}
	}
	return r.gp.ProcInfo(name)
}

func (r *providerRouter) Close() error {
	if r.gp != nil {
		return r.gp.Close()
	}
	return nil
}

// readFormMeta 从 multipart 表单提取 meta 字段（无 manifest 包/manifest-only 的可编辑参数）。
func readFormMeta(r *http.Request) *plugininstall.FormMeta {
	meta := &plugininstall.FormMeta{}
	if raw := r.FormValue("meta"); raw != "" {
		_ = json.Unmarshal([]byte(raw), meta)
		return meta
	}
	meta.Type = r.FormValue("type")
	meta.Name = r.FormValue("name")
	meta.Backend = r.FormValue("backend")
	return meta
}

// websocketAccept：Console WS 的升级入口（gate 自有升级器，这里独立一份；
// Origin 校验同 gate 关闭——desktop 的 wails.localhost≠Host，身份已由 cookie/ticket 把守）。
func websocketAccept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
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
func appsHandler(roots ...fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setStaticHeaders(w)
		p := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), "/apps/"), "/")
		if p == "" {
			http.NotFound(w, r)
			return
		}
		seg := strings.SplitN(p, "/", 2)
		app, rest := seg[0], ""
		if len(seg) > 1 {
			rest = seg[1]
		}
		// overlay（D7）：多来源依次探测——动态安装目录优先，embed 兜底
		for _, root := range roots {
			if root == nil {
				continue
			}
			if serveAppRoot(w, r, root, app, rest) {
				return
			}
		}
		http.NotFound(w, r)
	})
}

// serveAppRoot 从单一来源伺服一个 app 子树；命中并写出返回 true。
func serveAppRoot(w http.ResponseWriter, r *http.Request, root fs.FS, app, rest string) bool {
	if _, err := fs.Stat(root, app); err != nil {
		return false // 该来源无此 app → 换下一来源
	}
	target := app
	if rest != "" {
		target = app + "/" + rest
	}
	st, err := fs.Stat(root, target)
	if err != nil {
		if rest == "" || path.Ext(rest) != "" {
			return false
		}
		target = app + "/index.html" // 该插件自己的 SPA 兜底
		st, err = fs.Stat(root, target)
		if err != nil {
			return false
		}
	}
	if st.IsDir() {
		target = path.Join(target, "index.html")
		if st, err = fs.Stat(root, target); err != nil {
			return false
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
		return false
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return false
	}
	http.ServeContent(w, r, path.Base(target), st.ModTime(), rs)
	return true
}
