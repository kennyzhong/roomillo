// Package feed 是动态/时间线插件——等价 cloudillo action/feed 的 PoC 子集：
// 发帖 + 按时间倒序列出。评论、附件、联邦分发见 README。
package feed

import (
	"errors"
	"sync"

	"github.com/kennyzhong/roomillo-sdk/types"
)

var ErrEmptyText = errors.New("feed: empty text")

// FeedStore 持久化接口（接口归使用方）。实现必须并发安全。
type FeedStore interface {
	Append(p Post) error
	Load() ([]Post, error)
}

// Post 是一条动态。ID 单调递增，Author 在 PoC 里是连接身份占位
// （真实身份等 auth feature 接入后由编排层传入）。
type Post struct {
	ID     int64  `json:"id"`
	Author string `json:"author"`
	Text   string `json:"text"`
	Ts     int64  `json:"ts"` // unix 毫秒
}

type Plugin struct {
	store FeedStore
	posts []Post
	next  int64
}

func New(store FeedStore) *Plugin { return &Plugin{store: store} }

func (p *Plugin) Name() string { return "feed" }

func (p *Plugin) Init(_ types.RoomContext) error {
	posts, err := p.store.Load()
	if err != nil {
		return err
	}
	p.posts = posts
	if len(posts) > 0 {
		p.next = posts[len(posts)-1].ID
	}
	return nil
}

func (p *Plugin) Close() error { return nil }

// Post 发帖，返回带 ID/时间戳的完整帖子。时间戳由插件分配（数据规则）。
func (p *Plugin) Post(author, text string, tsMilli int64) (Post, error) {
	if text == "" {
		return Post{}, ErrEmptyText
	}
	p.next++
	post := Post{ID: p.next, Author: author, Text: text, Ts: tsMilli}
	if err := p.store.Append(post); err != nil {
		return Post{}, err
	}
	p.posts = append(p.posts, post)
	return post, nil
}

// List 按时间倒序返回最近 limit 条。
func (p *Plugin) List(limit int) []Post {
	if limit <= 0 || limit > len(p.posts) {
		limit = len(p.posts)
	}
	out := make([]Post, limit)
	for i, post := range p.posts[len(p.posts)-limit:] {
		out[len(out)-1-i] = post // 倒序：最新在前
	}
	return out
}

// MemoryStore 内存实现。
type MemoryStore struct {
	mu    sync.Mutex
	posts []Post
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (s *MemoryStore) Append(p Post) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posts = append(s.posts, p)
	return nil
}

func (s *MemoryStore) Load() ([]Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Post, len(s.posts))
	copy(out, s.posts)
	return out, nil
}
