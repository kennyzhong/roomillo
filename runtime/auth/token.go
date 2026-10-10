package auth

// file-scoped token（未决项 #1，app/doc/FILE-TOKEN-DESIGN.md）。
// HS256 JWT 六 claims {iss, sub, scope, iat, exp}（cloudillo 03 §10.1）；secret
// 进程启动 crypto/rand 32 字节、内存持有（PoC 会话本就内存态，重启同失效）。
// 三条铁律（03 §8/§10）：
//   - scope 白名单 fail-closed：ParseScope 只认 app:/room:/host:console 三族，
//     白名单外 mint 即拒、消费侧再按 Kind/资源匹配（防御纵深）；
//   - 只收不放：scoped token 不能换会话 token / 更宽 token（MintFromSession 拒 scoped 会话）；
//   - min(请求, 实际)：PoC 无 per-room ACL，实际等级=会话存在即满——留接口给 D5。

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const tokenIssuer = "roomillo"

// ScopeKind 三族判别（解析失败一律拒——fail-closed）。
type ScopeKind string

const (
	ScopeApp     ScopeKind = "app"     // app:<type>:<grade>      —— upstream 反代
	ScopeRoom    ScopeKind = "room"    // room:<roomId>:<grade>   —— gate join
	ScopeConsole ScopeKind = "console" // host:console            —— Console 日志流
)

// Scope 是白名单内 scope 的结构化形态。
type Scope struct {
	Kind   ScopeKind
	Type   string // app: 插件类型
	RoomID string // room: 房间 id
	Grade  string // id | profile（PoC 语义等价，均=会话身份）
}

// ParseScope 白名单解析；不匹配任何族 = false（调用方必须拒）。
func ParseScope(s string) (Scope, bool) {
	grade := func(g string) bool { return g == "id" || g == "profile" }
	switch {
	case s == "host:console":
		return Scope{Kind: ScopeConsole}, true
	case strings.HasPrefix(s, "app:"):
		typ, g, ok := strings.Cut(strings.TrimPrefix(s, "app:"), ":")
		if !ok || typ == "" || !grade(g) {
			return Scope{}, false
		}
		return Scope{Kind: ScopeApp, Type: typ, Grade: g}, true
	case strings.HasPrefix(s, "room:"):
		room, g, ok := strings.Cut(strings.TrimPrefix(s, "room:"), ":")
		if !ok || room == "" || !grade(g) {
			return Scope{}, false
		}
		return Scope{Kind: ScopeRoom, RoomID: room, Grade: g}, true
	}
	return Scope{}, false
}

// ErrBadScope 白名单外 scope。
var ErrBadScope = fmt.Errorf("auth: scope 不在白名单")

// pluginSecrets：per-plugin 验签密钥（FILE-TOKEN-DESIGN §4 建议项）。app 域
// token 用目标插件的密钥签发——上游凭 installed/<type>/shared_secret 自验，
// 宿主全量 secret 永不外发。room/console 域 token 仍用宿主密钥（消费方是
// gate/console，不出进程）。
type pluginSecrets struct {
	mu      sync.Mutex
	secrets map[string][]byte
}

// 以下方法挂在 Manager 上（pluginSecrets 内嵌于 Manager）。
// EnsurePluginSecret 取（或生成）插件验签密钥，返回 base64 供落盘分发给上游。
func (m *Manager) EnsurePluginSecret(pluginType string) (string, error) {
	if pluginType == "" {
		return "", fmt.Errorf("auth: 空 plugin type")
	}
	m.pluginSecrets.mu.Lock()
	defer m.pluginSecrets.mu.Unlock()
	if s, ok := m.pluginSecrets.secrets[pluginType]; ok {
		return base64.StdEncoding.EncodeToString(s), nil
	}
	s := make([]byte, 32)
	if _, err := rand.Read(s); err != nil {
		return "", err
	}
	if m.pluginSecrets.secrets == nil {
		m.pluginSecrets.secrets = map[string][]byte{}
	}
	m.pluginSecrets.secrets[pluginType] = s
	return base64.StdEncoding.EncodeToString(s), nil
}

// MintToken 签发 scoped token（scope 必须过白名单）。app 域用插件密钥
//（EnsurePluginSecret 未生成则拒绝——密钥分发先于签发）。
func (m *Manager) MintToken(identity, scope string, ttl time.Duration) (string, error) {
	if identity == "" {
		return "", fmt.Errorf("auth: anonymous 不签发 scoped token")
	}
	sc, ok := ParseScope(scope)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrBadScope, scope)
	}
	key := m.tokenSecret
	if sc.Kind == ScopeApp {
		m.pluginSecrets.mu.Lock()
		key = m.pluginSecrets.secrets[sc.Type]
		m.pluginSecrets.mu.Unlock()
		if key == nil {
			return "", fmt.Errorf("auth: 插件 %s 密钥未生成（先 EnsurePluginSecret）", sc.Type)
		}
	}
	now := time.Now()
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss":   tokenIssuer,
		"sub":   identity,
		"scope": scope,
		"iat":   now.Unix(),
		"exp":   now.Add(ttl).Unix(),
	})
	return t.SignedString(key)
}

// VerifyToken 验签+时效（算法/issuer 双白名单）；返回身份与 scope。
// 两阶段选密钥：先未验签读 scope（app 域=插件密钥，其余=宿主密钥），再验签——
// 签名校验始终在后，读 scope 只是选钥匙。消费侧按各自 Kind/资源匹配再校
//（如 gate 校 room id 一致、console 校 Kind）。
func (m *Manager) VerifyToken(token string) (identity, scope string, ok bool) {
	var tc jwt.MapClaims
	keyFunc := func(t *jwt.Token) (any, error) {
		sc, _ := tc["scope"].(string)
		if sc == "" { // 无 scope 的不是我们签的
			return nil, fmt.Errorf("auth: token 无 scope")
		}
		if sc2, ok := ParseScope(sc); ok && sc2.Kind == ScopeApp {
			m.pluginSecrets.mu.Lock()
			key := m.pluginSecrets.secrets[sc2.Type]
			m.pluginSecrets.mu.Unlock()
			if key == nil {
				return nil, fmt.Errorf("auth: 插件 %s 密钥未生成", sc2.Type)
			}
			return key, nil
		}
		return m.tokenSecret, nil
	}
	parsed, err := jwt.ParseWithClaims(token, &tc, keyFunc, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(tokenIssuer))
	if err != nil || !parsed.Valid {
		return "", "", false
	}
	sub, _ := tc["sub"].(string)
	sc, _ := tc["scope"].(string)
	if sub == "" || sc == "" {
		return "", "", false
	}
	if _, ok := ParseScope(sc); !ok { // 签发后的 scope 再过一次白名单（防内部误签）
		return "", "", false
	}
	return sub, sc, true
}

// QueryCredential WS/流式路径的 query 凭证（FILE-TOKEN-DESIGN §3）：
// 依次尝试 会话票据（内存 store，scope 返回空）→ scoped JWT（?token= 优先、?ticket= 兼容 ws-config 惯例）。
func (m *Manager) QueryCredential(r *http.Request) (identity, scope string, ok bool) {
	raw := r.URL.Query().Get("token")
	if raw == "" {
		raw = r.URL.Query().Get("ticket")
	}
	if raw == "" {
		return "", "", false
	}
	if id, ok := m.Validate(raw); ok {
		return id, "", true // 全会话票据
	}
	return m.VerifyToken(raw)
}
