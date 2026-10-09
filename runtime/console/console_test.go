package console

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func TestRingAndReplay(t *testing.T) {
	b := New(4)
	for i := 0; i < 6; i++ {
		b.Publish("INFO", "host", "line")
	}
	// ring 容量 4：最旧两条被覆盖，seq 连续
	got := b.Replay(0, nil, "INFO")
	if len(got) != 4 {
		t.Fatalf("ring 应保留 4 条，got %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Seq != got[i-1].Seq+1 {
			t.Fatalf("seq 应连续递增: %v", got)
		}
	}
	if after := got[3].Seq; len(b.Replay(after, nil, "INFO")) != 0 {
		t.Fatal("after=最新 seq 应无回放")
	}
}

func TestSubscribeFilterAndSlowConsumer(t *testing.T) {
	b := New(100)
	sub := b.Subscribe([]string{"goplugin/demo"}, "WARN")
	ch := sub.Chan()

	b.Publish("INFO", "goplugin/demo", "被过滤")
	b.Publish("INFO", "host", "来源不符")
	b.Publish("ERROR", "goplugin/demo", "命中")

	select {
	case e := <-ch:
		if e.Level != "ERROR" || e.Source != "goplugin/demo" {
			t.Fatalf("应只收到 ERROR 命中项: %+v", e)
		}
	default:
		t.Fatal("应收到一条命中推送")
	}
	if n := len(ch); n != 0 {
		t.Fatalf("过滤项不应入通道，残留 %d", n)
	}

	// 慢消费：灌满 512 缓冲后订阅被断开（缓冲残留先耗尽，随后通道关闭）
	for i := 0; i < 600; i++ {
		b.Publish("ERROR", "goplugin/demo", "spam")
	}
	count := 0
	for range ch {
		count++
	}
	if count != 512 {
		t.Fatalf("断开前应已缓冲 512 条，got %d", count)
	}
	if _, open := <-ch; open {
		t.Fatal("溢出后通道应关闭（客户端重连补齐）")
	}
}

func TestSlogHandlerRoomSource(t *testing.T) {
	b := New(10)
	h := b.SlogHandler("host")
	logger := slog.New(h).With("room", "chat-1")
	logger.Info("set", "path", "a/b")

	got := b.Replay(0, nil, "INFO")
	if len(got) != 1 {
		t.Fatalf("应有一条，got %v", got)
	}
	if got[0].Source != "room/chat-1" {
		t.Fatalf("room 属性应提升来源: %+v", got[0])
	}
	if !strings.Contains(got[0].Msg, "set path=a/b") {
		t.Fatalf("消息应含属性平铺: %q", got[0].Msg)
	}

	// WithAttrs 链路 + 多路 handler
	var other bytes.Buffer
	multi := MultiHandler(slog.NewTextHandler(&other, nil), b.SlogHandler("host"))
	slog.New(multi).Warn("双路")
	if !strings.Contains(other.String(), "双路") {
		t.Fatal("多路 handler 应保留原输出")
	}
	if e := b.Replay(0, []string{"host"}, "WARN"); len(e) != 1 || e[0].Level != "WARN" {
		t.Fatalf("多路应同步入总线: %v", e)
	}
}

func TestLineWriterLevelAndSplit(t *testing.T) {
	b := New(10)
	w := b.Writer("goplugin/demo")
	_, _ = w.Write([]byte("2026-10-09 [ERROR] boom\npart1 "))
	_, _ = w.Write([]byte("part2\n\n[WARN] careful\n"))

	got := b.Replay(0, nil, "DEBUG")
	if len(got) != 3 {
		t.Fatalf("应为 3 行（空行剔除、跨 Write 行合并），got %v", got)
	}
	if got[0].Level != "ERROR" || !strings.Contains(got[0].Msg, "boom") {
		t.Fatalf("行 1 应为 ERROR boom: %+v", got[0])
	}
	if got[1].Msg != "part1 part2" {
		t.Fatalf("跨 Write 应合并为一行: %q", got[1].Msg)
	}
	if got[2].Level != "WARN" {
		t.Fatalf("行 3 应为 WARN: %+v", got[2])
	}
}

func TestConcurrentPublish(t *testing.T) {
	b := New(1000)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				b.Publish("INFO", "host", "x")
			}
		}()
	}
	wg.Wait()
	if n := len(b.Replay(0, nil, "INFO")); n != 1000 {
		t.Fatalf("并发后应恰有 1000 条，got %d", n)
	}
}
