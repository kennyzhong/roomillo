package container

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"
)

// PluginConfig 声明一个插件及其参数（参数 PoC 未用，保留形状）。
type PluginConfig struct {
	Name   string
	Params map[string]string
}

// RoomConfig 是创建 Room 的完整配置（设计文档 4.3）。
type RoomConfig struct {
	ID          string
	Type        string // 房间类型（Recipe.Type；卸载检查按此聚类）
	Plugins     []PluginConfig
	Features    []string
	MailboxSize int
}

// PluginServer 管插件与 Feature 的注入（设计文档 8.2）。
// 持有 Provider，通过 Provider 创建插件实例——运行位置对这里透明。
type PluginServer struct {
	provider  types.Provider
	features  map[string]types.FeatureFactory
	log       *slog.Logger
	idleGrace time.Duration              // 0 = 常驻（PoC 兼容）
	onDestroy func(roomID string)        // Manager 注入的销毁回调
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
	r := newRoom(cfg.ID, cfg.Type, cfg.MailboxSize, ps.log)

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
		if err := p.Init(r.ctxForPlugin(p.Name())); err != nil {
			r = nil
			return nil, fmt.Errorf("init plugin %q: %w", pc.Name, err)
		}
		plugins[p.Name()] = p
		r.plugins[p.Name()] = p
	}

	for _, fname := range cfg.Features {
		ff, ok := ps.features[fname]
		if !ok {
			// spi 兜底：插件包 init 自注册的 Feature 工厂（"import 即注册"路径）。
			// 跳过 NewFeature 为 nil 的配方（动态 F1+引擎配方 FeatureName 指向
			// builtin 引擎，工厂必须取自引擎自身配方——D12）。
			for _, r := range spi.All() {
				if r.FeatureName == fname && r.NewFeature != nil {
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

	if ps.idleGrace > 0 && ps.onDestroy != nil {
		r.idleGrace = ps.idleGrace
		r.onIdleTimeout = ps.onDestroy
	}
	go r.run()
	return r, nil
}

// setIdlePolicy 注入空闲回收参数与自毁回调（RoomManager 专属装配钩子）。
func (ps *PluginServer) setIdlePolicy(grace time.Duration, onDestroy func(roomID string)) {
	ps.idleGrace = grace
	ps.onDestroy = onDestroy
}

// RoomManager 管 Room 的生命周期（设计文档 8.1）。
type RoomManager struct {
	mu         sync.RWMutex
	rooms      map[string]types.Room
	typeNames  map[string]string // roomID → Recipe.Type（ActiveByType 聚类用）
	ps         *PluginServer
	log        *slog.Logger
	idleGrace  time.Duration // 空闲回收宽限期（0 = 常驻，PoC 兼容）
}

func NewManager(ps *PluginServer, log *slog.Logger) *RoomManager {
	if log == nil {
		log = slog.Default()
	}
	return &RoomManager{rooms: map[string]types.Room{}, typeNames: map[string]string{}, ps: ps, log: log}
}

// RoomSummaries 返回某类型下存活房间的概要（管理页插件视角用）：
// room id + 当前成员数。存活判据同 ActiveByType。
type RoomSummary struct {
	ID      string   `json:"id"`
	Members int64    `json:"members"`
	Names   []string `json:"names,omitempty"` // 成员真实身份快照（T3：cN↔identity）
}

func (m *RoomManager) RoomSummaries(typeName string) []RoomSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []RoomSummary{}
	for id, t := range m.typeNames {
		if t != typeName {
			continue
		}
		if r, ok := m.rooms[id]; ok {
			sum := RoomSummary{ID: id}
			if rs, ok := r.(interface{ MemberCount() int64 }); ok {
				sum.Members = rs.MemberCount()
			}
			if rs, ok := r.(interface{ MemberIdentities() []string }); ok {
				sum.Names = rs.MemberIdentities()
			}
			out = append(out, sum)
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].ID < out[k].ID })
	return out
}

// ActiveByType 返回某类型下当前存活的 room id 列表（卸载前的活跃检查，D6）。
// 存活判据 = 仍在 Manager 注册表内（自毁/关闭时摘除）。
func (m *RoomManager) ActiveByType(typeName string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []string{}
	for id, t := range m.typeNames {
		if t != typeName {
			continue
		}
		if _, ok := m.rooms[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// SetIdleGrace 启用空闲回收：最后一个成员离开 roomID 后宽限 grace 仍无人加入
// 则自毁（Feature → Plugin.Close → 子进程退出）。cloudillo 对应语义：实例上限
// + 1h 逐出（ARCHITECTURE.md §6.2）。须在首次 GetOrCreate 前调用。
func (m *RoomManager) SetIdleGrace(grace time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.idleGrace = grace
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
	// 空闲回收装配必须在 newRoom 之前——newRoom 启动 Actor 前读取策略
	if m.idleGrace > 0 {
		m.ps.setIdlePolicy(m.idleGrace, func(roomID string) {
			// 在目标 Room 的 Actor 循环（idle 计时回调）内被调。
			// ⚠ 不能在这里同步 Close()——Close 等 done，而 done 由当前
			// Actor 循环退出才关闭 = 自等待死锁。摘除 + 投递 quit 后，
			// 由独立 goroutine 等待收尾并打日志。
			m.mu.Lock()
			target, ok := m.rooms[roomID]
			if ok {
				delete(m.rooms, roomID)
				delete(m.typeNames, roomID)
			}
			m.mu.Unlock()
			if qr, ok := target.(interface {
				Quit() error
				WaitDone()
			}); ok {
				_ = qr.Quit()
				go func() {
					qr.WaitDone()
					m.log.Info("idle room destroyed", "room", roomID)
				}()
			} else {
				_ = target.Close() // 兜底：无 Quit 能力的 Room（未来实现）
			}
		})
	}
	room, err := m.ps.newRoom(cfg)
	if err != nil {
		return nil, err
	}
	m.rooms[cfg.ID] = room
	if cfg.Type != "" {
		m.typeNames[cfg.ID] = cfg.Type
	}
	if cfg.Type != "" {
		m.typeNames[cfg.ID] = cfg.Type
	}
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
	delete(m.typeNames, id)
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
		Type:     recipe.Type,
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
