package types

import (
	"log/slog"
	"time"
)

// Plugin 是业务数据规则的定义者和实践者：持有数据实例、定义合法操作。
// Plugin 方法只在 Room Actor 循环内被 Feature 调用——Plugin 定义"什么是合法的写"，
// Room 保证"什么时候允许写"。
type Plugin interface {
	Name() string
	// Init 注入 Room 能力句柄，在 Actor 启动前调用。
	Init(ctx RoomContext) error
	Close() error
}

// RoomContext 是 Actor 循环内递给 Plugin/Feature 的能力句柄。
//
// 核心不变量：Context 暴露的每一个能力，要么本身就在 Actor 循环内执行，
// 要么内部转投 mailbox。永远不递出裸的可变引用——"Room 是唯一写作者"
// 由结构保证，而不是靠纪律。
type RoomContext interface {
	RoomID() string
	Logger() *slog.Logger
	// Broadcast 异步扇出：只入各成员出站队列，绝不同步写连接。
	// exceptID 为空字符串表示广播给所有人。
	Broadcast(env Envelope, exceptID string)
	// Notify 定向单播（COLLAB-DESIGN C1）：只入指定成员的出站队列——
	// 同一"绝不同步写连接"纪律。不存在/已离开的成员静默跳过。
	// 典型用途：URI 主题的订阅者定向投递、审批提醒（人在本 Room 内）。
	Notify(memberIDs []string, env Envelope)
	// After 定时回调转投 mailbox——awareness 清理、快照 flush 等
	// 后台任务的唯一合法姿势，禁止插件自己起 goroutine。
	After(d time.Duration, fn func())
	// IdentityOf 成员的真实身份（D5）：连接建立时由 gate 注入（会话 cookie /
	// scoped token / ticket 验证结果），插件拿到的永远是服务端验证过的身份，
	// 不是 payload 里客户端声明的 `by`。空串 = 未知/匿名（fail-closed 侧视同
	// 无权限）。memberID 即 Submit/Handle 的 from（conn ID）。
	IdentityOf(memberID string) string
	// Owner Room 属主（D5）：首个以非空身份进入的成员，此后粘滞。
	// Room 模型没有文件 ACL，属主 = 创建者的务实代理（diwan fileacl owner 的
	// 等位物）；admin 旁路待 §14 admin 组门槛落地后接入。
	Owner() string
}

// Feature 是可复用业务组件：把一种消息编排成对 Plugin 的调用。
// 无状态约定之外的内部状态，只能在 Handle（Actor 循环内）里触碰。
type Feature interface {
	Name() string
	// Requires 声明依赖的插件名。注入期校验缺失即失败——这是启动期的
	// 依赖检查；能力边界由 Init 收到的 plugins map 划定（拿不到没声明的）。
	Requires() []string
	Init(ctx RoomContext, plugins map[string]Plugin) error
	// Handle 在 Actor 循环内执行。返回 reply 时容器负责回给发送者；
	// 返回 nil, nil 表示无直接回复（纯 push 型消息，如 awareness）。
	Handle(from string, env Envelope) (*Envelope, error)
	Close() error
}

// Provider 决定插件的运行位置（同进程 or 跨进程子进程）。
// 等价于 cloudillo-rs 的 adapter trait 思路，但抽象的是"插件在哪跑"。
type PluginFactory func() (Plugin, error)
type FeatureFactory func() Feature

type Provider interface {
	Instantiate(name string) (Plugin, error)
	Close() error
}
