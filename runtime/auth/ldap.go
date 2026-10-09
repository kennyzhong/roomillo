package auth

// LdapSource 是 LDAP 客户端身份源（D20，2026-10-09 收窄）：登录时对目录做一次
// bind 验证即为授权——**不同步目录、不建用户库、不做组映射**（显示名/组后置按需）。
//
// 配置（server 多人容器形态；PC 端默认 LocalStatic 免密）：
//
//	URL     ldap://host:389 或 ldaps://host:636
//	BindDN  用户 DN 模板，%s 替换为用户名（如 "cn=%s,ou=people,dc=corp,dc=example,dc=org"）
//
// 简化记录：仅 bind 模板式（不做 service-account + search）；组过滤后置按需。
// 真实验证需要用户环境里的目录服务。

import (
	"crypto/tls"
	"errors"
	"fmt"
	"strings"

	goldap "github.com/go-ldap/ldap/v3"
)

type LdapSource struct {
	URL                string // ldap:// 或 ldaps://
	BindDN             string // 用户 DN 模板，%s = 用户名
	UseStartTLS        bool
	InsecureSkipVerify bool // 自签证书的内部目录
}

func NewLdapSource(url, bindDN string, useStartTLS, insecureSkipVerify bool) (*LdapSource, error) {
	if url == "" || bindDN == "" {
		return nil, fmt.Errorf("ldap: URL 与 BindDN 必填")
	}
	if !strings.HasPrefix(url, "ldap://") && !strings.HasPrefix(url, "ldaps://") {
		return nil, fmt.Errorf("ldap: URL 必须 ldap:// 或 ldaps://")
	}
	return &LdapSource{URL: url, BindDN: bindDN, UseStartTLS: useStartTLS, InsecureSkipVerify: insecureSkipVerify}, nil
}

// Verify 对目录 bind 验证凭据。连接失败返回 error（身份源不可用——不该锁死登录，
// 但也不该放行）；目录明确拒绝返回 (false, nil)（凭据错误）。
func (s *LdapSource) Verify(user, cred string) (bool, error) {
	if user == "" || cred == "" {
		return false, nil
	}
	conn, err := goldap.DialURL(s.URL, goldap.DialWithTLSConfig(&tls.Config{
		InsecureSkipVerify: s.InsecureSkipVerify, // 内部自签目录
	}))
	if err != nil {
		return false, fmt.Errorf("ldap: 连接失败: %w", err)
	}
	defer conn.Close()
	if s.UseStartTLS {
		if err := conn.StartTLS(&tls.Config{InsecureSkipVerify: s.InsecureSkipVerify}); err != nil {
			return false, fmt.Errorf("ldap: StartTLS 失败: %w", err)
		}
	}
	if err := conn.Bind(fmt.Sprintf(s.BindDN, ldapEscape(user)), cred); err != nil {
		var le *goldap.Error
		if errors.As(err, &le) {
			return false, nil // 目录明确拒绝 = 凭据错误
		}
		return false, err
	}
	return true, nil
}

// ldapEscape 转义 DN 中的特殊字符（防 DN 注入）。
func ldapEscape(u string) string {
	return strings.NewReplacer(
		`\`, `\5c`, `*`, `\2a`, `(`, `\28`, `)`, `\29`, `%`, `\25`,
	).Replace(u)
}
