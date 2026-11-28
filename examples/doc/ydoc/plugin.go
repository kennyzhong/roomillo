// Package ydoc 是盲中继 CRDT 插件——等价于 cloudillo-rs 的 cloudillo-crdt crate，
// 但策略不同：Go 生态没有 Yjs/Yrs 实现，且 CRDT 的本质允许 update 被不理解内容地
// 中继（合并发生在客户端，Yjs apply 幂等，重放安全）。
//
// 职责边界：插件持有 update log 与快照，定义"追加/补发/存快照"三种合法操作；
// 服务端不理解 CRDT 语义。若未来需要服务端合并，按 Provider 设计把本插件
// 拆到 go-plugin 子进程，用 CGO 绑定 y-crdt（yffi）——主程序保持纯 Go。
package ydoc

import (
	"github.com/kennyzhong/roomillo-sdk/types"
)

type docState struct {
	snapshot []byte
	updates  [][]byte // updates[i] 的序号 = i+1，顺序即 Room 内全局顺序
}

type Plugin struct {
	ctx   types.RoomContext
	store CrdtAdapter
	docs  map[string]*docState
}

// New 接收注入的适配器。适配器归调用方（main）所有，插件不负责 Close 它。
func New(store CrdtAdapter) *Plugin {
	return &Plugin{store: store, docs: map[string]*docState{}}
}

func (p *Plugin) Name() string { return "ydoc" }

func (p *Plugin) Init(ctx types.RoomContext) error {
	p.ctx = ctx
	return nil
}

func (p *Plugin) Close() error { return nil }

// ensure 惰性加载：首次访问时从适配器读入。只在 Actor 循环内被调用。
func (p *Plugin) ensure(docID string) (*docState, error) {
	if d, ok := p.docs[docID]; ok {
		return d, nil
	}
	snapshot, updates, err := p.store.LoadDoc(docID)
	if err != nil {
		return nil, err
	}
	d := &docState{snapshot: snapshot, updates: updates}
	p.docs[docID] = d
	return d, nil
}

// Append 追加 update，返回序号（从 1 开始）。
func (p *Plugin) Append(docID string, update []byte) (int, error) {
	d, err := p.ensure(docID)
	if err != nil {
		return 0, err
	}
	seq, err := p.store.AppendUpdate(docID, update)
	if err != nil {
		return 0, err
	}
	d.updates = append(d.updates, update)
	return seq, nil
}

// State 返回快照与 cursor 之后的全部 update（追赶语义）。
// cursor 是客户端已见到的最大序号；越界一律钳制到 [0, len]——
// 多发的已应用 update 被 Yjs 幂等吸收，无需精确。
func (p *Plugin) State(docID string, cursor int) (snapshot []byte, updates [][]byte, nextSeq int, err error) {
	d, err := p.ensure(docID)
	if err != nil {
		return nil, nil, 0, err
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(d.updates) {
		cursor = len(d.updates)
	}
	return d.snapshot, d.updates[cursor:], len(d.updates), nil
}

// SetSnapshot 存储客户端上传的合并快照。PoC 不截断 update log——
// 追赶永远从 log 取，快照只服务"全新客户端想省流量"的场景。
func (p *Plugin) SetSnapshot(docID string, snapshot []byte) error {
	d, err := p.ensure(docID)
	if err != nil {
		return err
	}
	d.snapshot = snapshot
	return p.store.StoreSnapshot(docID, snapshot)
}
