package auth

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestMgr(t *testing.T) *Manager {
	t.Helper()
	return New(NewMemoryStore())
}

func TestMintAndVerify(t *testing.T) {
	m := newTestMgr(t)
	if _, err := m.EnsurePluginSecret("demo_upstream"); err != nil {
		t.Fatalf("ensure secret: %v", err)
	}
	tok, err := m.MintToken("dzq", "app:demo_upstream:id", 300*time.Second)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	id, scope, ok := m.VerifyToken(tok)
	if !ok || id != "dzq" || scope != "app:demo_upstream:id" {
		t.Fatalf("verify: ok=%v id=%q scope=%q", ok, id, scope)
	}
}

func TestScopeWhitelistFailClosed(t *testing.T) {
	m := newTestMgr(t)
	// 白名单外：mint 直接拒
	for _, bad := range []string{"file:abc:R", "admin", "app:x:admin", "room::id", "app::id", "host:everything"} {
		if _, err := m.MintToken("dzq", bad, time.Second); err == nil {
			t.Fatalf("白名单外 scope %q 竟然签发成功", bad)
		}
	}
	// app 域签发前置：插件密钥未生成时必须拒绝（密钥分发先于签发）
	if _, err := m.MintToken("dzq", "app:foo:profile", time.Second); err == nil {
		t.Fatal("插件密钥未生成竟然能签 app 域 token")
	}
	if _, err := m.EnsurePluginSecret("foo"); err != nil {
		t.Fatalf("ensure secret: %v", err)
	}
	// 合法三族
	for _, good := range []string{"app:foo:profile", "room:slg-hex-1:id", "host:console"} {
		if _, err := m.MintToken("dzq", good, time.Second); err != nil {
			t.Fatalf("合法 scope %q 被拒: %v", good, err)
		}
	}
}

func TestVerifyRejectsTamperedAndForeign(t *testing.T) {
	m := newTestMgr(t)
	other := newTestMgr(t) // 另一把密钥（另一宿主进程）
	tok, _ := m.MintToken("dzq", "host:console", time.Minute)

	if _, _, ok := other.VerifyToken(tok); ok {
		t.Fatal("他宿主密钥的 token 竟然验过")
	}
	// 篡改 payload（换 sub）
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt 形状异常: %q", tok)
	}
	tampered := parts[0] + ".eyJpc3MiOiJyb29taWxsbyIsInN1YiI6ImV2aWwifQ." + parts[2]
	if _, _, ok := m.VerifyToken(tampered); ok {
		t.Fatal("篡改后的 token 竟然验过")
	}
}

func TestVerifyRejectsExpired(t *testing.T) {
	m := newTestMgr(t)
	tok, err := m.MintToken("dzq", "room:r1:id", -time.Second) // 已过期
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, _, ok := m.VerifyToken(tok); ok {
		t.Fatal("过期 token 竟然验过")
	}
}

func TestMintRejectsAnonymous(t *testing.T) {
	m := newTestMgr(t)
	if _, err := m.MintToken("", "host:console", time.Second); err == nil {
		t.Fatal("匿名竟然签发成功")
	}
}

func TestQueryCredential(t *testing.T) {
	m := newTestMgr(t)
	tok, _ := m.Login("dzq")          // 会话票据（scope 空）
	scoped, _ := m.MintToken("dzq", "room:r1:id", time.Minute)

	req := httptest.NewRequest("GET", "/ws?ticket="+tok, nil)
	id, scope, ok := m.QueryCredential(req)
	if !ok || id != "dzq" || scope != "" {
		t.Fatalf("会话票据: ok=%v id=%q scope=%q", ok, id, scope)
	}

	req2 := httptest.NewRequest("GET", "/ws?token="+scoped, nil)
	id2, scope2, ok2 := m.QueryCredential(req2)
	if !ok2 || id2 != "dzq" || scope2 != "room:r1:id" {
		t.Fatalf("scoped token: ok=%v id=%q scope=%q", ok2, id2, scope2)
	}

	req3 := httptest.NewRequest("GET", "/ws", nil)
	if _, _, ok := m.QueryCredential(req3); ok {
		t.Fatal("无凭证竟然通过")
	}
}
