// Package auth 是系统能力级的会话认证（不是一个 Room 插件——认证不是业务实体）。
// 流程对齐 cloudillo：boot 会话检查 → 登录 → HttpOnly cookie → 守卫（HTTP + WS 升级）→ 登出。
//
// PoC 简化（记录在案）：
//   - 登录凭据目前仅用户名（dev 模式），passkeys/WebAuthn 仪式下一步接 go-webauthn；
//   - 会话无过期时间；生产需 TTL + 续期；
//   - cookie 未设 Secure（localhost HTTP 调试）；上 TLS 后必须补。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"errors"
	"sync"
)

const CookieName = "roomillo_session"

// SessionStore 持久化接口（接口归使用方）。实现必须并发安全；生产换 SQLite 等。
type SessionStore interface {
	Save(token, identity string) error
	Load(token string) (identity string, ok bool, err error)
	Delete(token string) error
}

// IdentitySource 是可插拔身份验证源（D20，2026-10-09 收窄：LDAP 仅客户端 bind
// 验证）。nil = PoC 免密模式（仅用户名，PC 端默认）。实现见 ldap.go。
type IdentitySource interface {
	// Verify 校验用户凭据；true = 通过。实现必须对 LDAP/网络错误返回 error
	//（与"凭据错误"区分——网络失败不该锁死登录）。
	Verify(user, cred string) (bool, error)
}

type Manager struct {
	store        SessionStore
	source       IdentitySource
	tokenSecret  []byte         // scoped token 签名密钥（进程启动随机生成——token 跨重启即失效，与会话内存态同生命周期）
	pluginSecrets pluginSecrets // per-plugin 验签密钥（见 token.go：app 域 token 按插件密钥签发）

}

func New(store SessionStore) *Manager { return newMgr(store, nil) }

// NewWithSource 装配身份验证源（server 多人容器形态：LDAP；PC 端保持 nil）。
func NewWithSource(store SessionStore, src IdentitySource) *Manager {
	return newMgr(store, src)
}

func newMgr(store SessionStore, src IdentitySource) *Manager {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		// 无随机源 = 整个认证体系不可用，直接崩（fail-fast）
		panic(fmt.Sprintf("auth: token secret 生成失败: %v", err))
	}
	return &Manager{store: store, source: src, tokenSecret: secret}
}

// Login 为身份签发会话令牌。
func (m *Manager) Login(identity string) (string, error) {
	if identity == "" {
		return "", errEmptyIdentity
	}
	return m.issue(identity)
}

// LoginCred 带凭据登录：装配了 IdentitySource 时必须先过 Verify（D20——
// server 多人容器登录前就要授权），否则等价于 Login（PoC 免密）。
func (m *Manager) LoginCred(user, cred string) (string, error) {
	if user == "" {
		return "", errEmptyIdentity
	}
	if m.source != nil {
		ok, err := m.source.Verify(user, cred)
		if err != nil {
			return "", fmt.Errorf("auth: 身份源不可用: %w", err)
		}
		if !ok {
			return "", ErrBadCredentials
		}
	}
	return m.issue(user)
}

func (m *Manager) issue(identity string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	return token, m.store.Save(token, identity)
}

// Validate 校验令牌，返回身份。
func (m *Manager) Validate(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	id, ok, err := m.store.Load(token)
	if err != nil || !ok {
		return "", false
	}
	return id, true
}

// Revoke 撤销会话（登出）。
func (m *Manager) Revoke(token string) { _ = m.store.Delete(token) }

// FromRequest 从请求 cookie 解出身份；未登录返回 false。
// 同源 iframe 的请求与 WS 升级会自动携带 cookie——锁页面对插件透明生效。
func (m *Manager) FromRequest(r *http.Request) (string, bool) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return "", false
	}
	return m.Validate(c.Value)
}

// TokenFromRequest 取原始会话令牌（未登录返回空）。
// 供 /api/ws-config 向已登录客户端下发 WS 票据（desktop 场景：
// WS 直连 127.0.0.1 回环，cookie 不跨 host，改用 ?ticket= 校验）。
// ⚠ 票据=会话令牌本身，会进 URL——生产应换成一次性短时票据。
func (m *Manager) TokenFromRequest(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// SetCookie 登录成功后下发会话 cookie。
// HttpOnly 防 XSS 窃取；SameSite=Lax 防 CSRF；Secure 待上 TLS 后补。
func (m *Manager) SetCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// RegisterRoutes 把 /api/session 的三个端点挂到 mux。
// 契约（shell 的 auth.js 依赖这三条）：
//
//	GET  /api/session        → 200 {"identity":"..."}；未登录 = 200 {"identity":""}
//	  （不回 401：壳每次启动都探测登录态，401 会在浏览器控制台刷 ERR_ABORTED，
//	   且唯一消费方 auth.js 对空身份与 401 同样处理——fail-closed 语义不受影响，
//	   本端点只读、不泄任何信息）
//	POST /api/session/login  → {"user":"..."} → 200 Set-Cookie | 400
//	POST /api/session/logout → 200 清 cookie
func (m *Manager) RegisterRoutes(mux *http.ServeMux, log *slog.Logger) {
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		id, _ := m.FromRequest(r) // 未登录 = 空身份(见上方契约注释)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"identity": id})
	})
	mux.HandleFunc("POST /api/session/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			User     string `json:"user"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.User == "" {
			http.Error(w, "need {user,password?}", http.StatusBadRequest)
			return
		}
		token, err := m.LoginCred(req.User, req.Password)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		m.SetCookie(w, token)
		log.Info("login", "user", req.User)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"identity": req.User})
	})
	mux.HandleFunc("POST /api/session/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(CookieName); err == nil {
			m.Revoke(c.Value)
		}
		m.ClearCookie(w)
		log.Info("logout")
		w.WriteHeader(http.StatusOK)
	})
}

// MemoryStore 内存会话存储（PoC；生产换 SQLite 并加 TTL）。
var (
	errEmptyIdentity  = errors.New("auth: empty identity")
	ErrBadCredentials = errors.New("auth: bad credentials")
)

type MemoryStore struct {
	mu       sync.Mutex
	sessions map[string]string
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{sessions: map[string]string{}} }

func (s *MemoryStore) Save(token, identity string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = identity
	return nil
}

func (s *MemoryStore) Load(token string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.sessions[token]
	return id, ok, nil
}

func (s *MemoryStore) Delete(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
	return nil
}
