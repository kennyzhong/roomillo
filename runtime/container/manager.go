package container

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

// PluginConfig 声明一个插件及其参数（参数 PoC 未用，保留形状）。
type PluginConfig struct {
	Name   string
	Params map[string]string
}

// RoomConfig 是创建 Room 的完整配置（设计文档 4.3）。
type RoomConfig struct {
	ID          string
	Plugins     []PluginConfig
	Features    []string
	MailboxSize int
}

// PluginServer 管插件与 Feature 的注入（设计文档 8.2）。
// 持有 Provider，通过 Provider 创建插件实例——运行位置对这里透明。
type PluginServer struct {
	provider types.Provider
	features map[string]types.FeatureFactory
	log      *slog.Logger
}

func NewPluginServer(provider types.Provider, log *slog.Logger) *PluginServer {
	if log == nil {
		log = slog.Default()
	}
	return &PluginServer{
		provider: provider,
		features: map[string]types.FeatureFactory{},
		log:      log,
	}
}

func (ps *PluginServer) RegisterFeature(name string, ff types.FeatureFactory) {
	ps.features[name] = ff
}

// newRoom 组装流程（设计文档 8.3）：建 Room → 注入插件 → 校验并注入 Feature → 启动 Actor。
// 注入完成后，Feature 只能拿到自己 Requires 里声明的插件（能力边界）。
func (ps *PluginServer) newRoom(cfg RoomConfig) (*room, error) {
	r := newRoom(cfg.ID, cfg.MailboxSize, ps.log)

	created := []types.Plugin{}
	defer func() {
		// 组装失败时释放已创建的插件，避免泄漏
		if r == nil {
			for _, p := range created {
				_ = p.Close()
			}
		}
	}()

	plugins := map[string]types.Plugin{}
	for _, pc := range cfg.Plugins {
		p, err := ps.provider.Instantiate(pc.Name)
		if err != nil {
			r = nil
			return nil, fmt.Errorf("instantiate plugin %q: %w", pc.Name, err)
		}
		created = append(created, p)
		if err := p.Init(r.ctx()); err != nil {
			r = nil
			return nil, fmt.Errorf("init plugin %q: %w", pc.Name, err)
		}
		plugins[p.Name()] = p
		r.plugins[p.Name()] = p
	}

	for _, fname := range cfg.Features {
		ff, ok := ps.features[fname]
		if !ok {
			// spi 兜底：插件包 init 自注册的 Feature 工厂（"import 即注册"路径）
			for _, r := range spi.All() {
				if r.FeatureName == fname {
					ff = r.NewFeature
					ok = true
					break
				}
			}
		}
		if !ok {
			r = nil
			return nil, fmt.Errorf("unknown feature %q", fname)
		}
		f := ff()
		for _, req := range f.Requires() {
			if _, ok := plugins[req]; !ok {
				r = nil
				return nil, fmt.Errorf("feature %q requires missing plugin %q", fname, req)
			}
		}
		if err := f.Init(r.ctx(), plugins); err != nil {
			r = nil
			return nil, fmt.Errorf("init feature %q: %w", fname, err)
		}
		r.features[f.Name()] = f
	}

	go r.run()
	return r, nil
}

// RoomManager 管 Room 的生命周期（设计文档 8.1）。
type RoomManager struct {
	mu    sync.RWMutex
	rooms map[string]types.Room
	ps    *PluginServer
	log   *slog.Logger
}

func NewManager(ps *PluginServer, log *slog.Logger) *RoomManager {
	if log == nil {
		log = slog.Default()
	}
	return &RoomManager{rooms: map[string]types.Room{}, ps: ps, log: log}
}

// GetOrCreate 双重检查避免重复创建。
func (m *RoomManager) GetOrCreate(cfg RoomConfig) (types.Room, error) {
	m.mu.RLock()
	r, ok := m.rooms[cfg.ID]
	m.mu.RUnlock()
	if ok {
		return r, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rooms[cfg.ID]; ok {
		return r, nil
	}
	room, err := m.ps.newRoom(cfg)
	if err != nil {
		return nil, err
	}
	m.rooms[cfg.ID] = room
	m.log.Info("room created", "room", cfg.ID)
	return room, nil
}

func (m *RoomManager) Get(id string) (types.Room, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rooms[id]
	return r, ok
}

// Destroy 关闭并移除。Close 会等 Actor 清理完成。
func (m *RoomManager) Destroy(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[id]
	if !ok {
		return nil
	}
	delete(m.rooms, id)
	return r.Close()
}

// Api 插件 API 面的容器入口（D1b，app/ARCHITECTURE.md §4.5）：
// 按 type 找 Recipe 组 RoomConfig → GetOrCreate（冷加载即建 Room——
// API 访问催生 Room 是登记过的默认语义）→ 取插件实例断言 types.APIHandler
// 并调用。roomID = doc id（room id == doc id 约定）。
// 并发安全：子进程实现经流会话串行；进程内实现的自洽责任在插件（types.APIHandler 注释）。
func (m *RoomManager) Api(roomID, typeName, identity string, ctx context.Context, body []byte) (int32, []byte, error) {
	var recipe *spi.Recipe
	for _, rec := range spi.All() {
		if rec.Type == typeName {
			r := rec
			recipe = &r
			break
		}
	}
	if recipe == nil {
		return 0, nil, fmt.Errorf("container: unknown plugin type %q", typeName)
	}
	roomIface, err := m.GetOrCreate(RoomConfig{
		ID:       roomID,
		Plugins:  []PluginConfig{{Name: recipe.PluginName}},
		Features: []string{recipe.FeatureName},
	})
	if err != nil {
		return 0, nil, err
	}
	room, ok := roomIface.(*room)
	if !ok {
		return 0, nil, fmt.Errorf("container: room %q is not *room", roomID)
	}
	p, ok := room.plugins[recipe.PluginName]
	if !ok {
		return 0, nil, fmt.Errorf("container: room %q missing plugin %q", roomID, recipe.PluginName)
	}
	h, ok := p.(types.APIHandler)
	if !ok {
		return 0, nil, fmt.Errorf("plugin %q does not implement types.APIHandler", recipe.PluginName)
	}
	return h.Api(ctx, roomID, identity, body)
}
