package types

import "errors"

// Subscriber 是 Room 内的一个协作者连接。
//
// 实现约定（强约束）：
//   - Send 必须异步：只入队，绝不同步写网络——慢消费者绝不能阻塞 Room Actor；
//     队满时按实现策略丢弃并计数（慢消费者策略是实现的职责，不是 Room 的）。
//   - Send 收到的 Envelope 可能被广播给多个成员，实现不得修改它。
type Subscriber interface {
	ID() string
	Send(env Envelope) error
	Close() error
}

// Room 是业务数据的串行执行域（Actor），外加成员、广播、调度三个容器能力。
// Room 的词典里没有业务——它不知道 ydoc/gsmap 存在。
//
// 无锁模型的结构保证：Join/Leave/定时回调/业务消息全部进同一个 mailbox，
// 由唯一 goroutine 串行处理；数据只在 Plugin 方法内被修改，而 Plugin 方法
// 只会在 Actor 循环内被 Feature 调用。
type Room interface {
	ID() string
	// Join/Leave 是非阻塞的：内部转为 mailbox 消息，由 Actor 串行处理，
	// 因此不会与广播并发读写成员表。
	Join(sub Subscriber) error
	Leave(connID string) error
	// Submit 投递业务消息，非阻塞。mailbox 满返回 ErrMailboxFull（背压交给 gate）。
	Submit(from string, env Envelope) error
	// Close 触发清理：Feature.Close → Plugin.Close → Subscriber.Close，
	// 完成后 Done 关闭。
	Close() error
	Done() <-chan struct{}
}

var ErrRoomClosed = errors.New("room closed")
