// Package plugininstall 是动态插件的安装/卸载/更新/启动扫描（DYNAMIC-PLUGINS-PLAN
// §5/§6/§7，P3）。状态即目录：installed/<type>/ 扫描即注册表，无 DB。
//
// fail-closed 清单见 §10：zip-slip / 上限 / 未知字段 / type 冲突 / 协议失配 /
// min_host / 隔离不启动 / 卸载须无活跃 Room。步骤日志走 slog（宿主已接 Console 总线）。
//
// 注：落位 runtime 模块（bootstrap 需直接装配），而非计划草案中的 internal/——
// trunk internal 对 runtime 模块不可见，属实现性挪位非语义偏离。
package plugininstall

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
	"time"

	"github.com/nwaples/rardecode/v2"

	"github.com/kennyzhong/roomillo-sdk/dynamic"
	"github.com/kennyzhong/roomillo-sdk/manifest"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

var typeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// FormMeta 是无 manifest 包 / manifest-only 注册的用户可编辑参数（D13/D17）。
type FormMeta struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Backend string `json:"backend"` // "none"（默认）或内置引擎名
}

// Info 是管理页列表条目。
type Info struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Backend     string   `json:"backend"`
	Source      string   `json:"source"` // builtin | dynamic
	Path        string   `json:"path,omitempty"`
	InstalledAt string   `json:"installed_at,omitempty"`
	HasFrontend bool     `json:"has_frontend"`
	Rooms       []string `json:"rooms"`
	Upstream    string   `json:"upstream,omitempty"` // F3/F4 反代目标（端口展示与观测用）
}

// Manager 管 installed/ 目录与 spi 注册表。
type Manager struct {
	dir      string // installed/
	staging  string
	log      *slog.Logger
	goos     string
	hostVer  string
	maxBytes int64
	goosExec func(string) bool // 平台 exe 文件名判定（.exe 后缀 on windows）
	isEngine func(string) bool // 内置引擎名判定（spi 注册表）
	onKill   func(string)      // 杀子进程（providerRouter.KillPlugin）
	active   func(string) []string
	randStr  func(n int) string
	now      func() time.Time
}

func New(dir, staging string, log *slog.Logger, hostVer string, maxBytes int64) *Manager {
	if log == nil {
		log = slog.Default()
	}
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	return &Manager{
		dir: dir, staging: staging, log: log, goos: runtime.GOOS, hostVer: hostVer, maxBytes: maxBytes,
		goosExec: func(goos string) bool { return goos == runtime.GOOS },
		randStr:  randBase62,
		now:      time.Now,
	}
}

// SetRuntimeHooks 注入宿主能力（bootstrap 在 provider 构建后调用）。
func (m *Manager) SetRuntimeHooks(isEngine func(string) bool, onKill func(string), active func(string) []string) {
	m.isEngine = isEngine
	m.onKill = onKill
	m.active = active
}

// ---- 启动扫描（D4：状态即目录；坏包隔离不启动） ----

// Scan 扫描 installed/，合格包注册进 spi，不合格隔离（<dir>.invalid）+ 响亮 WARN。
func (m *Manager) Scan() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		if !os.IsNotExist(err) {
			m.log.Error("plugininstall: 读 installed 目录失败", "err", err)
		}
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasSuffix(e.Name(), ".invalid") {
			continue
		}
		dir := filepath.Join(m.dir, e.Name())
		mf, err := m.loadManifest(dir)
		if err != nil {
			m.quarantine(dir, fmt.Sprintf("manifest 不合格: %v", err))
			continue
		}
		if err := m.validate(mf, dir); err != nil {
			m.quarantine(dir, err.Error())
			continue
		}
		if err := m.register(mf, dir); err != nil {
			if errors.Is(err, ErrExists) {
				// 目录与已注册插件同 Type（典型：同一插件既编译集成又动态装过）
				// ——配置重叠，跳过即可；隔离是坏包语义，不是重叠语义（D23 实测踩坑）
				m.log.Info("plugininstall: 动态目录与已注册插件同 Type——跳过不隔离", "dir", dir)
				continue
			}
			m.quarantine(dir, fmt.Sprintf("注册失败: %v", err))
			continue
		}
		m.log.Info("plugininstall: 已装配动态插件", "type", mf.Type, "version", mf.Version)
	}
}

func (m *Manager) quarantine(dir, reason string) {
	m.log.Warn("plugininstall: 插件已隔离（不阻塞宿主启动）", "dir", dir, "reason", reason)
	_ = os.Rename(dir, dir+".invalid")
}

// ---- 安装（zip 或 manifest-only 表单） ----

// InstallZip 处理上传 zip：staging 解压 → 探测/生成 manifest → 校验 → 原子落位 →
// RegisterDynamic。meta 非 nil 时按无 manifest 包处理（D13）。
// ErrExists 目标 type 已安装（drop 目录监视据此跳过，不视为失败）。
var ErrExists = errors.New("already installed")

// InstallZip 管理页上传入口（历史签名，仅 zip）——通用管线见 InstallArchive。
func (m *Manager) InstallZip(r io.Reader, meta *FormMeta) (*manifest.Manifest, error) {
	return m.InstallArchive(r, "upload.zip", meta)
}

// InstallArchive 通用压缩包安装（D23：zip/tar/tar.gz/tgz/rar——上传与 drop
// 目录监视共用同一管线：解包 → manifest → 校验 → 注册）。
func (m *Manager) InstallArchive(r io.Reader, name string, meta *FormMeta) (*manifest.Manifest, error) {
	if err := os.MkdirAll(m.staging, 0o755); err != nil {
		return nil, err
	}
	stage := filepath.Join(m.staging, "u"+m.randStr(8))
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	if err := m.unpack(r, stage, name); err != nil {
		return nil, err
	}

	mf, err := m.loadManifest(stage)
	if err != nil {
		// 无 manifest：按纯前端假设生成（D13）
		if meta == nil {
			meta = &FormMeta{}
		}
		mf, err = m.autogen(stage, meta)
		if err != nil {
			return nil, err
		}
		// exe 警告（D13：未声明的 exe 不执行）
		if hasExe(stage) {
			m.log.Warn("plugininstall: 包内检测到可执行文件但无 manifest——已按纯前端安装，后端不会运行", "type", mf.Type)
		}
		if err := writeManifest(stage, mf); err != nil {
			return nil, err
		}
	} else if meta != nil && (meta.Name != "" || meta.Backend != "") {
		// 有 manifest 也有 meta：以 manifest 为准（meta 仅用于无 manifest 场景）
		m.log.Warn("plugininstall: 包自带 manifest，忽略表单参数")
	}

	if err := m.validate(mf, stage); err != nil {
		return nil, err
	}
	if err := m.checkTypeConflict(mf.Type); err != nil {
		return nil, err
	}

	// 原子落位：staging → installed/<type>
	target := filepath.Join(m.dir, mf.Type)
	if _, err := os.Stat(target); err == nil {
		return nil, fmt.Errorf("%w: 插件 %q 已安装（更新请走更新接口）", ErrExists, mf.Type)
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, target); err != nil {
		return nil, err
	}
	if err := m.register(mf, target); err != nil {
		_ = os.Rename(target, stage) // 回滚
		return nil, err
	}
	m.log.Info("plugininstall: 安装完成", "type", mf.Type, "version", mf.Version)
	return mf, nil
}

// RegisterForm manifest-only 注册（D17，F3 纯壳代理最轻形态）。
// identity：none|id|profile（默认 id——反代身份注入分级，D19/D20）。
func (m *Manager) RegisterForm(f FormMeta, upstream, identity string) (*manifest.Manifest, error) {
	if f.Type == "" {
		return nil, fmt.Errorf("type 必填")
	}
	// 名称类字段 fail-closed（与 Rename 同规，2026-10-10 补）：GBK 控制台的 curl
	// 会发坏字节，Go json/表单解析静默替换 U+FFFD——入库前显式拒绝。
	if !utf8.ValidString(f.Name) || !utf8.ValidString(f.Type) {
		return nil, fmt.Errorf("type/name 含非法 UTF-8 字节")
	}
	if identity == "" {
		identity = "id"
	}
	mf := &manifest.Manifest{
		Type: f.Type, DisplayName: f.Name, Version: "0.1.0",
		ManifestVer: manifest.SchemaVersion, Backend: manifest.BackendUpstream,
		Upstream:    upstream,
		Permissions: &manifest.Permissions{Identity: identity},
	}
	if err := mf.Validate(m.goos, m.isEngine); err != nil {
		return nil, err
	}
	if err := m.checkTypeConflict(mf.Type); err != nil {
		return nil, err
	}
	dir := filepath.Join(m.dir, mf.Type)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := writeManifest(dir, mf); err != nil {
		return nil, err
	}
	if err := m.register(mf, dir); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	m.log.Info("plugininstall: 外部应用已注册", "type", mf.Type, "upstream", upstream)
	return mf, nil
}

// Uninstall：无活跃 Room → Unregister → 杀子进程 → 删目录。
func (m *Manager) Uninstall(typeName string) error {
	mf, dir, err := m.loadInstalled(typeName)
	if err != nil {
		return err
	}
	if m.active != nil {
		if rooms := m.active(typeName); len(rooms) > 0 {
			return fmt.Errorf("插件 %q 有 %d 个活跃房间：%v（等待空闲或强制关闭）", typeName, len(rooms), rooms)
		}
	}
	if !spi.Unregister(typeName) {
		return fmt.Errorf("插件 %q 未注册或非动态插件", typeName)
	}
	if m.onKill != nil {
		m.onKill(mf.Type)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	m.log.Info("plugininstall: 已卸载", "type", typeName)
	return nil
}

// Rename 修改动态插件的显示名（编辑 manifest 的 display_name 并重注册）。
// 仅改身份展示字段——不触形态/入口/权限，因此 F1/F3 等无 Room 形态秒生效；
// 有活跃 Room 的子进程形态同样安全（Recipe 其余字段不变）。
func (m *Manager) Rename(typeName, newName string) error {
	mf, dir, err := m.loadInstalled(typeName)
	if err != nil {
		return err
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return fmt.Errorf("名称不能为空")
	}
	if !utf8.ValidString(newName) {
		return fmt.Errorf("名称含非法字符")
	}
	mf.DisplayName = newName
	b, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o644); err != nil {
		return err
	}
	// 重注册（Type 不变，其余 Recipe 字段重建——幂等）
	_ = spi.Unregister(typeName)
	return m.register(mf, dir)
}

// Update 版本检查 + 原子替换（活跃 Room 由调用方先行 409）。
func (m *Manager) Update(typeName string, r io.Reader) (*manifest.Manifest, error) {
	old, oldDir, err := m.loadInstalled(typeName)
	if err != nil {
		return nil, err
	}
	if m.active != nil && len(m.active(typeName)) > 0 {
		return nil, fmt.Errorf("插件 %q 有活跃房间，等待空闲后再更新", typeName)
	}
	// 预解包到 staging 校验新版本
	stage := filepath.Join(m.staging, "u"+m.randStr(8))
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	if err := m.unzip(r, stage); err != nil {
		return nil, err
	}
	mf, err := m.loadManifest(stage)
	if err != nil {
		return nil, err
	}
	if err := m.validate(mf, stage); err != nil {
		return nil, err
	}
	if verCmp(mf.Version, old.Version) <= 0 {
		return nil, fmt.Errorf("新版本 %q 必须大于当前 %q", mf.Version, old.Version)
	}
	// 替换：旧 → 备份，新 → 落位，成功删备份
	backup := filepath.Join(m.staging, "b"+m.randStr(8))
	if err := os.Rename(oldDir, backup); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, oldDir); err != nil {
		_ = os.Rename(backup, oldDir)
		return nil, err
	}
	_ = os.RemoveAll(backup)
	if !spi.Unregister(typeName) {
		return nil, fmt.Errorf("插件 %q 未注册", typeName)
	}
	if err := m.register(mf, oldDir); err != nil {
		return nil, err
	}
	m.log.Info("plugininstall: 已更新", "type", typeName, "version", mf.Version)
	return mf, nil
}

// List 汇总 spi 注册表（builtin+dynamic）与隔离区。
func (m *Manager) List() []Info {
	out := []Info{}
	dyn := m.installedTypes()
	for _, r := range spi.All() {
		info := Info{Type: r.Type, Name: r.DisplayName, Source: "builtin",
			Backend: backendOf(r), Upstream: r.Upstream, HasFrontend: m.hasFrontend(r.Type)}
		if dir, ok := dyn[r.Type]; ok {
			info.Source = "dynamic"
			info.Path = dir
			if mf, err := m.loadManifest(dir); err == nil {
				info.Version = mf.Version
				info.Backend = mf.Backend
			}
			info.InstalledAt = installTime(dir)
			delete(dyn, r.Type)
		}
		if m.active != nil {
			info.Rooms = m.active(r.Type)
		}
		out = append(out, info)
	}
	// 已安装但注册表缺失（异常态）也列出，便于诊断
	types2 := make([]string, 0, len(dyn))
	for t := range dyn {
		types2 = append(types2, t)
	}
	sort.Strings(types2)
	for _, t := range types2 {
		out = append(out, Info{Type: t, Source: "dynamic", Path: dyn[t], Name: t + "（未注册）"})
	}
	return out
}

func (m *Manager) hasFrontend(typeName string) bool {
	_, err := os.Stat(filepath.Join(m.dir, typeName, "www", "index.html"))
	return err == nil
}

func backendOf(r spi.Recipe) string {
	switch {
	case r.Upstream != "":
		return manifest.BackendUpstream
	case r.Subprocess:
		return manifest.BackendSubprocess
	case r.PluginName == "":
		return manifest.BackendNone
	default:
		return "builtin:" + r.PluginName
	}
}

func installTime(dir string) string {
	if st, err := os.Stat(dir); err == nil {
		return st.ModTime().Format("2006-01-02 15:04")
	}
	return ""
}

func (m *Manager) installedTypes() map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasSuffix(e.Name(), ".invalid") {
			if _, err := os.Stat(filepath.Join(m.dir, e.Name(), "plugin.json")); err == nil {
				out[e.Name()] = filepath.Join(m.dir, e.Name())
			}
		}
	}
	return out
}

// ---- 内部装配 ----

// register 由 manifest + 目录构建 Recipe 并注册（D2 通用外挂件三形态 + D18）。
func (m *Manager) register(mf *manifest.Manifest, dir string) error {
	err := spi.RegisterDynamic(m.recipe(mf, dir))
	if err != nil && strings.Contains(err.Error(), "冲突注册者") {
		// spi 层的 Type 冲突归一为 ErrExists（Scan 据此跳过不隔离——配置重叠
		// 不是坏包；典型：同一插件既编译集成又动态装过，D23 实测踩坑）
		return fmt.Errorf("%w: %v", ErrExists, err)
	}
	return err
}

func (m *Manager) recipe(mf *manifest.Manifest, dir string) spi.Recipe {
	r := spi.Recipe{
		Type: mf.Type, DisplayName: mf.DisplayName,
		Permissions: mf.Permissions,
	}
	if mf.Upstream != "" { // D18：upstream 是可叠加能力（F4 混合 = subprocess + 反代前缀）
		r.Upstream = mf.Upstream
		r.ProxyPrefixes = mf.ProxyPrefixes
	}
	switch {
	case mf.Backend == manifest.BackendSubprocess:
		r.Subprocess = true
		r.PluginName = mf.Type
		r.FeatureName = mf.Type
		r.Handshake = dynamic.Handshake
		r.NewRPCStub = func() any { return &dynamic.Stub{} }
		r.NewRemote = func(raw any, ctl spi.RemoteControl) types.Plugin {
			return dynamic.NewRemote(raw, ctl, mf.Type)
		}
		r.NewFeature = func() types.Feature { return dynamic.NewFeature(mf.Type) }
		r.ExePath = filepath.Join(dir, mf.GoosEntry(m.goos))
	case mf.Backend == manifest.BackendUpstream:
		// 纯壳代理：无 Room（gate 跳过空 PluginName），HTTP 面归 proxy 层
	case mf.Backend != manifest.BackendNone:
		// 内置引擎绑定（D12）：PluginName/FeatureName 指向 builtin 注册名，
		// 容器/provider 按名复用工厂——零引擎改动。
		r.PluginName = mf.Backend
		r.FeatureName = mf.Backend
	}
	return r
}

func (m *Manager) loadManifest(dir string) (*manifest.Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return nil, fmt.Errorf("plugin.json 缺失: %w", err)
	}
	return manifest.Parse(data)
}

func (m *Manager) loadInstalled(typeName string) (*manifest.Manifest, string, error) {
	if !typeRe.MatchString(typeName) {
		return nil, "", fmt.Errorf("type %q 不合法", typeName)
	}
	dir := filepath.Join(m.dir, typeName)
	if _, err := os.Stat(dir); err != nil {
		return nil, "", fmt.Errorf("插件 %q 未安装", typeName)
	}
	mf, err := m.loadManifest(dir)
	if err != nil {
		return nil, "", err
	}
	return mf, dir, nil
}

// validate = manifest.Validate + 安装目录事实校验（入口文件在包内 / www 含 index.html）。
func (m *Manager) validate(mf *manifest.Manifest, dir string) error {
	if err := mf.Validate(m.goos, m.isEngine); err != nil {
		return err
	}
	// 名称类字段 fail-closed（与 Rename 同规）：zip 内 plugin.json 若含坏字节，
	// json 解析会静默替换 U+FFFD——入库前显式拒绝。
	if !utf8.ValidString(mf.Type) || !utf8.ValidString(mf.DisplayName) {
		return fmt.Errorf("manifest type/display_name 含非法 UTF-8 字节")
	}
	switch mf.Backend {
	case manifest.BackendSubprocess:
		info, err := os.Stat(filepath.Join(dir, mf.GoosEntry(m.goos)))
		if err != nil || info.IsDir() {
			return fmt.Errorf("入口文件 %s 不在包内", mf.GoosEntry(m.goos))
		}
	case manifest.BackendNone:
		if _, err := os.Stat(filepath.Join(dir, wwwRoot(mf), "index.html")); err != nil {
			return fmt.Errorf("www 缺少 index.html")
		}
	}
	return nil
}

func (m *Manager) checkTypeConflict(typeName string) error {
	for _, r := range spi.All() {
		if r.Type == typeName {
			return fmt.Errorf("%w: 类型 %q 已被 %q 占用", ErrExists, typeName, r.DisplayName)
		}
	}
	if _, err := os.Stat(filepath.Join(m.dir, typeName)); err == nil {
		return fmt.Errorf("%w: 目录 %q 已存在（疑似残留），先清理再装", ErrExists, typeName)
	}
	return nil
}

func (m *Manager) autogen(stage string, meta *FormMeta) (*manifest.Manifest, error) {
	www, err := detectWWW(stage)
	if err != nil {
		return nil, fmt.Errorf("未找到前端入口（index.html）: %w", err)
	}
	id := meta.Type
	if id == "" {
		id = manifest.AutogenID(randLower36)
	}
	if !typeRe.MatchString(id) {
		return nil, fmt.Errorf("生成的 id %q 不合法", id)
	}
	name := meta.Name
	if name == "" {
		name = manifest.AutogenName(pickAdj, pickNoun)
	}
	backend := meta.Backend
	if backend == "" {
		backend = manifest.BackendNone
	}
	return &manifest.Manifest{
		Type: id, DisplayName: name, Version: "0.1.0",
		ManifestVer: manifest.SchemaVersion, Backend: backend, WWW: www,
	}, nil
}

// detectWWW：根 index.html 或一层子目录（dist/build 等常见构建目录）的 index.html。
func detectWWW(stage string) (string, error) {
	if _, err := os.Stat(filepath.Join(stage, "index.html")); err == nil {
		return ".", nil
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(stage, e.Name(), "index.html")); err == nil {
				return e.Name(), nil
			}
		}
	}
	return "", fmt.Errorf("staging 内无 index.html")
}

func wwwRoot(mf *manifest.Manifest) string {
	if mf.WWW == "" || mf.WWW == "." {
		return "."
	}
	return mf.WWW
}

func hasExe(dir string) bool {
	found := false
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(d.Name(), ".exe") || strings.HasSuffix(d.Name(), ".dll")) {
			found = true
		}
		return nil
	})
	return found
}

func writeManifest(dir string, mf *manifest.Manifest) error {
	b, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o644)
}

// unzip 安全解压：zip-slip 拒绝 + 总量上限。
// unpack 按压缩包名分派解包（zip/tar/tar.gz/tgz/rar）；未知格式报错。
func (m *Manager) unpack(r io.Reader, dest, name string) error {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return m.unzip(r, dest)
	case strings.HasSuffix(lower, ".tar"), strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return m.untar(r, dest, lower)
	case strings.HasSuffix(lower, ".rar"):
		return m.unrar(r, dest)
	default:
		return fmt.Errorf("不支持的压缩包格式: %s（支持 zip/tar/tar.gz/tgz/rar）", name)
	}
}

func (m *Manager) untar(r io.Reader, dest, lower string) error {
	tmp, err := os.CreateTemp("", "up-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	var src io.Reader = r
	if strings.HasSuffix(lower, ".gz") || strings.HasSuffix(lower, ".tgz") {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return fmt.Errorf("不是合法 gzip: %w", err)
		}
		defer zr.Close()
		src = zr
	}
	n, err := io.Copy(tmp, src)
	if err != nil {
		return err
	}
	if m.maxBytes > 0 && n > m.maxBytes {
		return fmt.Errorf("上传超过上限 %d 字节", n)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tr := tar.NewReader(tmp)
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("不是合法 tar: %w", err)
		}
		name := filepath.FromSlash(hdr.Name)
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("tar 条目路径不安全: %s", hdr.Name)
		}
		total += hdr.Size
		if m.maxBytes > 0 && total > m.maxBytes {
			return fmt.Errorf("解压总量超过上限")
		}
		target := filepath.Join(dest, name)
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		out.Close()
		if err != nil {
			return err
		}
	}
}

func (m *Manager) unrar(r io.Reader, dest string) error {
	rr, err := rardecode.NewReader(r)
	if err != nil {
		return fmt.Errorf("不是合法 rar: %w", err)
	}
	var total int64
	for {
		hdr, err := rr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("rar 读取失败: %w", err)
		}
		if hdr.IsDir {
			continue
		}
		name := filepath.FromSlash(hdr.Name)
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("rar 条目路径不安全: %s", hdr.Name)
		}
		total += hdr.UnPackedSize
		if m.maxBytes > 0 && total > m.maxBytes {
			return fmt.Errorf("解压总量超过上限")
		}
		target := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, rr)
		out.Close()
		if err != nil {
			return err
		}
	}
}

func (m *Manager) unzip(r io.Reader, dest string) error {
	tmp, err := os.CreateTemp("", "up-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close() // zip 读取是惰性的——文件须存活到解压完成

	n, err := io.Copy(tmp, r)
	if err != nil {
		return err
	}
	if m.maxBytes > 0 && n > m.maxBytes {
		return fmt.Errorf("上传超过上限 %d 字节", m.maxBytes)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	zr, err := zip.NewReader(tmp, n)
	if err != nil {
		return fmt.Errorf("不是合法 zip: %w", err)
	}

	var total int64
	for _, f := range zr.File {
		name := filepath.FromSlash(f.Name)
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("zip 条目路径不安全: %s", f.Name)
		}
		total += int64(f.UncompressedSize64)
		if total > m.maxBytes {
			return fmt.Errorf("解压总量超过上限")
		}
		target := filepath.Join(dest, name)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			src.Close()
			return err
		}
		_, err = io.Copy(out, src)
		src.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ---- 版本比较（三段 semver 简版） ----

func verCmp(a, b string) int {
	pa, pb := verParts(a), verParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func verParts(v string) [3]int {
	var out [3]int
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, p := range strings.SplitN(v, ".", 3) {
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
		}
		out[i] = n
	}
	return out
}

// ---- 随机（无外部依赖） ----

const base62 = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
const base36 = "abcdefghijklmnopqrstuvwxyz0123456789"

func randBase62(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = base62[int(b[i])%len(base62)]
	}
	return string(b)
}

// randLower36 生成小写字母数字串（autogen id 用——type 规则仅允许小写）。
func randLower36(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = base36[int(b[i])%len(base36)]
	}
	return string(b)
}

var adjectives = []string{"琥珀", "苍蓝", "赤金", "翠微", "霜白", "玄墨"}
var nouns = []string{"看板", "工坊", "哨站", "图鉴", "沙盘", "罗盘"}

func pickAdj() string { return adjectives[randInt(len(adjectives))] }
func pickNoun() string { return nouns[randInt(len(nouns))] }

func randInt(n int) int {
	b := make([]byte, 1)
	_, _ = rand.Read(b)
	return int(b[0]) % n
}

// HTTP 状态辅助（bootstrap 路由复用）。
func HTTPError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": http.StatusText(code), "message": msg},
		"time":  time.Now().Unix(),
	})
}

// HTTPData 成功封套（§3.12 ApiResponse 形状）。
func HTTPData(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "time": time.Now().Unix()})
}
