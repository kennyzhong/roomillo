// Package auth 是会话认证插件——PoC 子集：身份→令牌的签发与校验。
// ⚠ 等价性说明：cloudillo 的 auth 是 WebAuthn/passkeys 密钥体系 + 联邦身份，
// 完整等价实现需要 go-webauthn 与身份模型，见 README 映射表——本插件只对等
// "会话签发/校验"这一层，登录仪式（passkey 注册/认证）是 Phase C 的活。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

var ErrUnknownToken = errors.New("auth: unknown token")

// SessionStore 持久化接口（接口归使用方）。实现必须并发安全。
type SessionStore interface {
	Save(token, identity string) error
	Load(token string) (identity string, ok bool, err error)
}

type Plugin struct {
	store    SessionStore
	sessions map[string]string // token → identity（Actor 循环内访问的工作副本）
}

func New(store SessionStore) *Plugin {
	return &Plugin{store: store, sessions: map[string]string{}}
}

func (p *Plugin) Name() string { return "auth" }

func (p *Plugin) Init(_ types.RoomContext) error { return nil }

func (p *Plugin) Close() error { return nil }

// Login 为身份签发新令牌。同一身份可持有多个令牌（多设备）。
func (p *Plugin) Login(identity string) (string, error) {
	if identity == "" {
		return "", errors.New("auth: empty identity")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	if err := p.store.Save(token, identity); err != nil {
		return "", err
	}
	p.sessions[token] = identity
	return token, nil
}

// Identity 校验令牌，返回身份。
func (p *Plugin) Identity(token string) (string, error) {
	if id, ok := p.sessions[token]; ok {
		return id, nil
	}
	id, ok, err := p.store.Load(token)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrUnknownToken
	}
	p.sessions[token] = id
	return id, nil
}

// MemoryStore 内存实现。
type MemoryStore struct {
	mu  sync.Mutex
	m   map[string]string
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{m: map[string]string{}} }

func (s *MemoryStore) Save(token, identity string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[token] = identity
	return nil
}

func (s *MemoryStore) Load(token string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.m[token]
	return id, ok, nil
}
