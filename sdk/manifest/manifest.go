// Package manifest 是动态插件包 plugin.json 的契约与解析（DYNAMIC-PLUGINS-PLAN §5/§13）。
//
// 严格解析（未知字段拒绝 = fail-closed，防拼写静默失效）；backend 语义见
// D11/D12/D14-D18：none=纯前端 / 内置引擎名=按名复用工厂 / subprocess=自带 exe /
// upstream=独立部署反代。www 与 backend 正交。
package manifest

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// SchemaVersion 是 manifest 格式版本（protocol_version 管流协议，本字段管
// plugin.json 自身演进）。
const SchemaVersion = 1

// backend 常量（内置引擎名是开放集合，由宿主注册表判定）。
const (
	BackendNone       = "none"
	BackendSubprocess = "subprocess"
	BackendUpstream   = "upstream" // P8
)

var typeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Permissions 是微信式授权声明（D19）。
type Permissions struct {
	Identity string   `json:"identity"`            // "none" | "id" | "profile"
	Network  []string `json:"network,omitempty"`   // 出口目标白名单（反代执法）
	Storage  string   `json:"storage,omitempty"`   // 展示用（绑内置引擎即隐含）
	Jobs     bool     `json:"jobs,omitempty"`
}

// Manifest 是 plugin.json 的 Go 视图。
type Manifest struct {
	Type           string            `json:"type"`
	DisplayName    string            `json:"display_name"`
	Version        string            `json:"version"`
	ManifestVer    int               `json:"manifest_version"`
	Backend        string            `json:"backend,omitempty"`
	ProtocolVer    int               `json:"protocol_version,omitempty"`
	MinHostVersion string            `json:"min_host_version,omitempty"`
	Entrypoints    map[string]string `json:"entrypoints,omitempty"`
	WWW            string            `json:"www,omitempty"`
	Upstream       string            `json:"upstream,omitempty"`
	ProxyPrefixes  []string          `json:"proxy_prefixes,omitempty"`
	Permissions    *Permissions      `json:"permissions,omitempty"`
	Capabilities   []string          `json:"capabilities,omitempty"`
	Signature      *json.RawMessage  `json:"signature"` // v1 保留字段：必须为 null
}

// Parse 严格解析 plugin.json 字节（未知字段拒绝；signature 非 null 拒绝）。
func Parse(data []byte) (*Manifest, error) {
	m := &Manifest{}
	dec := json.NewDecoder(bytesReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(m); err != nil {
		return nil, fmt.Errorf("manifest: 解析失败: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("manifest: 文件含多个 JSON 值")
	}
	return m, nil
}

// Validate 结构校验；goos 为当前平台（backend=subprocess 时必须有其入口）。
// resolver 可为 nil；非 nil 时用于判定 backend 是否为已注册内置引擎名。
func (m *Manifest) Validate(goos string, isBuiltinEngine func(string) bool) error {
	if !typeRe.MatchString(m.Type) {
		return fmt.Errorf("type %q 不合法（小写字母开头，[a-z0-9_]，≤64）", m.Type)
	}
	if m.DisplayName == "" {
		return fmt.Errorf("display_name 必填")
	}
	if m.Version == "" {
		return fmt.Errorf("version 必填")
	}
	if m.ManifestVer != SchemaVersion {
		return fmt.Errorf("manifest_version %d 不支持（当前 %d）", m.ManifestVer, SchemaVersion)
	}
	if m.Signature != nil {
		return fmt.Errorf("signature 字段 v1 保留、必须为 null")
	}
	switch m.Backend {
	case "", BackendNone:
		m.Backend = BackendNone
	case BackendSubprocess:
		ep, ok := m.Entrypoints[goos]
		if !ok || ep == "" {
			return fmt.Errorf("backend=subprocess 缺少 %s 入口", goos)
		}
	case BackendUpstream:
		if m.Upstream == "" {
			return fmt.Errorf("backend=upstream 需要 upstream URL 字段")
		}
	default:
		if isBuiltinEngine == nil || !isBuiltinEngine(m.Backend) {
			return fmt.Errorf("backend %q 不是已知形态或内置引擎", m.Backend)
		}
	}
	if m.Backend == BackendNone && m.WWW == "" {
		return fmt.Errorf("backend=none 需要前端（www 字段）——无后端也无前端的插件没有意义")
	}
	return nil
}

// RequiresExe 报告该 manifest 是否需要子进程 exe 落位。
func (m *Manifest) RequiresExe() bool { return m.Backend == BackendSubprocess }

// GoosEntry 返回当前平台的入口文件名（无则空）。
func (m *Manifest) GoosEntry(goos string) string { return m.Entrypoints[goos] }

// AutogenID 生成无 manifest 包的默认 id：app_ + 8 位小写字母数字。
func AutogenID(randLower36 func(n int) string) string {
	return "app_" + randLower36(8)
}

// AutogenName 从词池生成随机显示名（无外部依赖的极简词池）。
func AutogenName(pickAdjective, pickNoun func() string) string {
	return pickAdjective() + pickNoun()
}
