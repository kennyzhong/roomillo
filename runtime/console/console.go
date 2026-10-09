// Package console 是 Console 总线（PLUGIN-CONSOLE-DESIGN §4）：宿主/插件/Room 的
// 日志汇流到单一时间线——内存 ring 常驻 + 活跃订阅直推（SSE 侧）。
//
// 并发模型：Publish 持锁（追加 ring + 非阻塞扇出，缓冲满即断开该订阅者——客户端
// EventSource 自动重连并带 Last-Event-ID 从 ring 补齐，断开即恢复一致）；
// Subscribe/Cancel 持锁。Publish 只做 chan send 与 slice 追加，持锁成本可接受。
package console

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry 是 Console 时间线上的一行。
type Entry struct {
	Seq    uint64 `json:"seq"`
	Ts     string `json:"ts"`
	Level  string `json:"level"` // DEBUG/INFO/WARN/ERROR
	Source string `json:"source"`
	Msg    string `json:"msg"`
}

// Sink 是组件向总线投递日志的最小接口（goplugin/容器用）。
type Sink interface {
	Publish(level, source, msg string)
}

type subscriber struct {
	ch       chan Entry
	sources  map[string]struct{} // 空 = 全部
	minLevel int
}

// Bus 是 Console 总线。
type Bus struct {
	mu      sync.Mutex
	ring    []Entry
	head    int // ring 写入位（循环）
	full    bool
	seq     uint64
	subs    map[*subscriber]struct{}
	sources map[string]struct{} // 出现过的全部来源（Sources 端点用）
}

// New 建总线；capacity 是 ring 常驻条数（诊断缓冲，不落盘）。
func New(capacity int) *Bus {
	if capacity <= 0 {
		capacity = 20000
	}
	return &Bus{
		ring:    make([]Entry, capacity),
		subs:    map[*subscriber]struct{}{},
		sources: map[string]struct{}{},
	}
}

// Publish 投递一条日志（级别/来源/消息），seq 单调递增。
func (b *Bus) Publish(level, source, msg string) {
	if source == "" {
		source = "host"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e := Entry{Seq: b.seq, Ts: time.Now().Format("15:04:05.000"), Level: level, Source: source, Msg: msg}
	b.ring[b.head] = e
	b.head = (b.head + 1) % len(b.ring)
	if b.head == 0 {
		b.full = true
	}
	b.sources[source] = struct{}{}
	for s := range b.subs {
		if !s.match(e) {
			continue
		}
		select {
		case s.ch <- e:
		default:
			// 慢消费者：断开（客户端 EventSource 重连带 Last-Event-ID，从 ring 补齐）
			close(s.ch)
			delete(b.subs, s)
		}
	}
}

// Replay 返回 seq > after 且匹配过滤的 ring 条目（按 seq 升序）。
// after 早于 ring 最旧条目时，从最旧开始（可能有缺口——ring 本就是有限缓冲）。
func (b *Bus) Replay(after uint64, sources []string, minLevel string) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.ring)
	start := 0
	if b.full {
		start = b.head
	}
	out := []Entry{}
	for i := 0; i < n; i++ {
		e := b.ring[(start+i)%n]
		if e.Seq == 0 || e.Seq <= after {
			continue
		}
		if match(e, sourceSet(sources), levelNum(minLevel)) {
			out = append(out, e)
		}
	}
	return out
}

// Subscribe 建活跃订阅（sources 空 = 全部；minLevel 为最低级别名）。
func (b *Bus) Subscribe(sources []string, minLevel string) *subscriber {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &subscriber{ch: make(chan Entry, 512), sources: sourceSet(sources), minLevel: levelNum(minLevel)}
	b.subs[s] = struct{}{}
	return s
}

// Chan 返回订阅通道（通道被关闭 = 慢消费被断开，客户端应重连补齐）。
func (s *subscriber) Chan() <-chan Entry { return s.ch }

// Cancel 退订。
func (b *Bus) Cancel(s *subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[s]; ok {
		delete(b.subs, s)
		close(s.ch)
	}
}

// Sources 返回出现过的全部来源（排序）。
func (b *Bus) Sources() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.sources))
	for s := range b.sources {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func sourceSet(ss []string) map[string]struct{} {
	m := map[string]struct{}{}
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			m[s] = struct{}{}
		}
	}
	return m
}

func (s *subscriber) match(e Entry) bool { return match(e, s.sources, s.minLevel) }

func match(e Entry, sources map[string]struct{}, minLevel int) bool {
	if len(sources) > 0 {
		if _, ok := sources[e.Source]; !ok {
			return false
		}
	}
	return levelNum(e.Level) >= minLevel
}

func levelNum(l string) int {
	switch strings.ToUpper(l) {
	case "DEBUG":
		return 0
	case "", "INFO":
		return 1
	case "WARN", "WARNING":
		return 2
	case "ERROR":
		return 3
	}
	return 1
}

func levelName(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return "DEBUG"
	case l < slog.LevelWarn:
		return "INFO"
	case l < slog.LevelError:
		return "WARN"
	default:
		return "ERROR"
	}
}

// ---- slog 接线 ----

// SlogHandler 返回把 slog 记录发布进总线的 handler（source 为该路日志的来源名）。
// 记录属性平铺进消息文本；With("room", id) 会把来源细化为 room/<id>（容器 Logger 用）。
func (b *Bus) SlogHandler(source string) slog.Handler {
	return &slogSink{bus: b, source: source}
}

// MultiHandler 是最小多路 handler：一条记录发给多个 handler。
func MultiHandler(handlers ...slog.Handler) slog.Handler { return multiHandler(handlers) }

type multiHandler []slog.Handler

func (m multiHandler) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range m {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (m multiHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, h := range m {
		if h.Enabled(ctx, r.Level) {
			_ = h.Handle(ctx, r.Clone())
		}
	}
	return nil
}

func (m multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := make(multiHandler, len(m))
	for i, h := range m {
		out[i] = h.WithAttrs(attrs)
	}
	return out
}

func (m multiHandler) WithGroup(name string) slog.Handler {
	out := make(multiHandler, len(m))
	for i, h := range m {
		out[i] = h.WithGroup(name)
	}
	return out
}

type slogSink struct {
	bus    *Bus
	source string
	attrs  string // WithAttrs 平铺的前缀文本
}

func (s *slogSink) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (s *slogSink) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(s.attrs)
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" ")
		b.WriteString(a.Key)
		b.WriteString("=")
		b.WriteString(a.Value.String())
		return true
	})
	source := s.source
	s.publishRoom(&b, &source)
	s.bus.Publish(levelName(r.Level), source, strings.TrimSpace(b.String()))
	return nil
}

// publishRoom：属性里带 room= 时把来源细化为 room/<id>（并把该属性从文本剔除避免重复）。
func (s *slogSink) publishRoom(b *strings.Builder, source *string) {
	if !strings.Contains(b.String(), "room=") {
		return
	}
	msg := b.String()
	if i := strings.Index(msg, "room="); i >= 0 {
		rest := msg[i+5:]
		if j := strings.IndexAny(rest, " \t"); j >= 0 {
			*source = "room/" + rest[:j]
			b.Reset()
			b.WriteString(msg[:i] + msg[i+5+j:])
		} else {
			*source = "room/" + rest
			b.Reset()
			b.WriteString(msg[:i])
		}
	}
}

func (s *slogSink) WithAttrs(attrs []slog.Attr) slog.Handler {
	ns := &slogSink{bus: s.bus, source: s.source, attrs: s.attrs}
	for _, a := range attrs {
		if a.Key == "room" {
			ns.source = "room/" + a.Value.String()
			continue
		}
		ns.attrs += a.Key + "=" + a.Value.String() + " "
	}
	return ns
}

func (s *slogSink) WithGroup(name string) slog.Handler {
	ns := &slogSink{bus: s.bus, source: s.source, attrs: s.attrs + name + "."}
	return ns
}

// Writer 返回逐行切分的 io.Writer（子进程 stderr / hclog 输出接管用）：
// 每个完整行发布为一条 Entry，行内含 [ERROR]/[WARN] 时提升级别。
func (b *Bus) Writer(source string) *LineWriter {
	return &LineWriter{bus: b, src: source}
}

type LineWriter struct {
	bus *Bus
	src string
	buf []byte
	mu  sync.Mutex
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := indexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if strings.TrimSpace(line) == "" {
			continue
		}
		level := "INFO"
		switch {
		case strings.Contains(line, "[ERROR]"):
			level = "ERROR"
		case strings.Contains(line, "[WARN]"):
			level = "WARN"
		case strings.Contains(line, "[DEBUG]"):
			level = "DEBUG"
		}
		w.bus.Publish(level, w.src, line)
	}
	return len(p), nil
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
