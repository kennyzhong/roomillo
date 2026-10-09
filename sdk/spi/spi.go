// Package spi 是插件接入契约（其他团队唯一需要认识的包）。
//
// 分工模式：主干团队维护 container/gate/provider 实现；插件团队只需——
//  1. 实现一个 types.Plugin（数据规则）+ 一个 types.Feature（编排）；
//  2. 在插件包的 init() 里调用 Register(Recipe{...})；
//  3. 主干构建脚本（cmd/genregistry）生成 import 清单，import 即注册。
//
// 插件可以是独立 module（自带 go.mod，require 本包的 tag 版本），
// 也可以在主干 module 内——两种方式接入代码完全一致。
package spi

import (
	"fmt"
	"sort"
	"sync"

	"roomillo/sdk/manifest"
	"roomillo/sdk/types"
)

// Recipe 是一种业务实体的完整接入配方：房间类型 → 插件 + Feature。
// 客户端 join 时传 Type，gate 据此取配方创建 Room。
type Recipe struct {
	Type        string // 房间类型（join 载荷里的 type 字段）
	DisplayName string // shell 菜单/卡片显示名
	PluginName  string // 插件名（Provider 按此实例化）
	FeatureName string // Feature 名（信封路由地址）
	// NewPlugin 每次调用都必须返回全新插件实例（实例随 Room 生命周期创建），
	// 插件所需的存储适配器在闭包里装配。
	NewPlugin  func() (types.Plugin, error)
	NewFeature func() types.Feature

	// Upstream 非空 = "代理插件"形态（Provider 第三形态 Remote）：自带完整
	// HTTP/WS 服务，数据面由 internal/proxy 反代，本进程不创建 Room。
	Upstream string

	// ---- Subprocess 形态附加契约（Subprocess=true 时必填）----
	// sdk 不依赖具体 RPC 框架：Handshake/NewRPCStub 以 any 承载，
	// 由宿主 provider（如 hashicorp go-plugin 封装）做类型断言适配。
	Subprocess bool
	Handshake  any        // 如 plugin.HandshakeConfig
	NewRPCStub func() any // 宿主侧 stub，如 *RPCPlugin（满足 plugin.Plugin）
	// NewRemote 把 dispense 得到的 RPC 客户端包装成 types.Plugin——只有插件
	// 包自己知道自己的数据接口（如 sheets.Core），远程包装与崩溃重试都归它。
	NewRemote func(raw any, ctl RemoteControl) types.Plugin

	// ExePath 是子进程 exe 的绝对路径（动态安装插件用，DYNAMIC-PLUGINS-PLAN D5）。
	// 空 = 既有语义：provider exeDir 下的 <PluginName>.exe。
	ExePath string

	// ProxyPrefixes 非空 = 仅这些子前缀反代（F4 混合）；空 = 整树反代（纯壳代理）。
	// Permissions 是微信式授权声明（D19）；反代按 Identity 分级注入身份头。
	ProxyPrefixes []string
	Permissions   *manifest.Permissions
}

// RemoteControl 是宿主交给远程插件包装层的子进程控制柄。
type RemoteControl interface {
	Exited() bool         // 子进程是否已退出
	Rebind() (any, error) // 重启子进程，返回新的 dispensed 客户端
	Close() error         // 终止子进程
}

var (
	mu  sync.Mutex
	all []Recipe
)

// Register 由插件包的 init() 调用——"import 即注册"。
// 重复的 Type 直接 panic：Type 冲突必须在构建期（registry-probe）暴露，
// 而不是运行时静默吃掉后注册的插件。
func Register(r Recipe) {
	if err := RegisterDynamic(r); err != nil {
		panic(err.Error())
	}
}

// RegisterDynamic 运行时注册（动态插件安装，DYNAMIC-PLUGINS-PLAN D6）：
// 与 Register 的差异是冲突返回 error 而非 panic——安装期冲突是用户可见的
// 可恢复错误（换 type 或先卸载）。允许 PluginName 为空的"静态配方"
//（backend=none 纯前端：只有入口与前端，无 Room）。
func RegisterDynamic(r Recipe) error {
	mu.Lock()
	defer mu.Unlock()
	for _, existing := range all {
		if existing.Type == r.Type {
			return fmt.Errorf("spi: 房间类型 %q 已被插件 %q 注册，冲突注册者 %q", r.Type, existing.PluginName, r.PluginName)
		}
	}
	all = append(all, r)
	return nil
}

// Unregister 按 Type 注销（动态插件卸载）。返回是否发生注销。
// 调用方须保证该 Type 无活跃 Room（容器 ActiveByType 检查）。
func Unregister(typeName string) bool {
	mu.Lock()
	defer mu.Unlock()
	for i, r := range all {
		if r.Type == typeName {
			all = append(all[:i], all[i+1:]...)
			return true
		}
	}
	return false
}

// All 返回全部已注册配方，按 Type 排序保证稳定。
func All() []Recipe {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Recipe, len(all))
	copy(out, all)
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

// NewProvider 返回以注册配方为工厂的 Local Provider（Local 部署形态用）。
func NewProvider() types.Provider { return recipeProvider{} }

type recipeProvider struct{}

func (recipeProvider) Instantiate(name string) (types.Plugin, error) {
	mu.Lock()
	defer mu.Unlock()
	for _, r := range all {
		// 跳过 NewPlugin 为 nil 的引用型配方（backend=内置引擎绑定的动态配方，
		// PluginName 指向引擎——实例化必须取引擎自身配方，D12/D18）
		if r.PluginName == name && r.NewPlugin != nil {
			return r.NewPlugin()
		}
	}
	return nil, fmt.Errorf("spi: unknown plugin %q", name)
}

func (recipeProvider) Close() error { return nil }
