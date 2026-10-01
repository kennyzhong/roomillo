package gsstat_test

import (
	"testing"

	"roomillo/examples/gsmonitor/gsstat"
)

func TestReportLatestHistory(t *testing.T) {
	p := gsstat.New(gsstat.NewMemoryStore())

	// 乱序/重复时间戳静默丢弃
	if err := p.Report("gs1", "online", gsstat.Point{Ts: 100, Val: 10}); err != nil {
		t.Fatal(err)
	}
	if err := p.Report("gs1", "online", gsstat.Point{Ts: 90, Val: 5}); err != nil {
		t.Fatal(err) // 乱序：静默忽略，不报错
	}
	if err := p.Report("gs1", "online", gsstat.Point{Ts: 200, Val: 20}); err != nil {
		t.Fatal(err)
	}

	latest, ok := p.Latest("gs1", "online")
	if !ok || latest.Val != 20 || latest.Ts != 200 {
		t.Fatalf("bad latest: %+v", latest)
	}

	h := p.History("gs1", "online", 10)
	if len(h) != 2 || h[0].Val != 10 || h[1].Val != 20 {
		t.Fatalf("bad history: %+v", h)
	}

	// 不同序列互不干扰
	if _, ok := p.Latest("gs2", "online"); ok {
		t.Fatal("gs2 should be empty")
	}
}
