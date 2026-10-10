package jobs

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSubmitRunCancel(t *testing.T) {
	r := New(2)
	var mu sync.Mutex
	var res any
	var canceled, failed bool
	var gotErr error
	id, err := r.Submit(Spec{
		Kind: "demo",
		Run: func(ctx context.Context, report func(int, string)) (any, error) {
			report(50, "一半")
			time.Sleep(50 * time.Millisecond)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return "结果", nil
		},
		OnDone: func(j Job, result any) {
			mu.Lock()
			defer mu.Unlock()
			if j.Status == StatusCanceled {
				canceled = true
			}
			if j.Status == StatusFailed {
				failed = true
				gotErr = errors.New(j.Err)
			}
			res = result
		},
		Post: func(fn func()) { fn() },
	})
	if err != nil {
		t.Fatal(err)
	}
	j, ok := r.Get(id)
	if !ok || j.Status != StatusRunning {
		t.Fatalf("提交后应 running: %+v", j)
	}
	if !r.Cancel(id) {
		t.Fatal("取消应成功")
	}
	if r.Cancel(id) {
		t.Fatal("终态再取消应 false")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		c, f := canceled, failed
		mu.Unlock()
		if c || f {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if !canceled {
		t.Fatalf("应收到 canceled 回调: %+v", res)
	}
	if failed || gotErr != nil {
		t.Fatalf("取消不应变成失败: %v", gotErr)
	}
}

func TestRunToDoneAndCallback(t *testing.T) {
	r := New(2)
	var mu sync.Mutex
	var doneJob Job
	var res any
	var postCalls int
	id, err := r.Submit(Spec{
		Kind: "demo",
		Run: func(ctx context.Context, report func(int, string)) (any, error) {
			report(40, "进行中")
			return "OK", nil
		},
		OnDone: func(j Job, result any) {
			mu.Lock()
			defer mu.Unlock()
			doneJob = j
			res = result
		},
		Post: func(fn func()) { postCalls++; fn() },
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		if doneJob.Status == StatusDone {
			mu.Unlock()
			goto checked
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("2s 内未收到完成回调")
checked:
	mu.Lock()
	if doneJob.Progress != 100 || res != "OK" {
		t.Fatalf("回调应携带完成态与结果: %+v %v", doneJob, res)
	}
	if postCalls != 1 {
		t.Fatalf("Post 应只调用一次，got %d", postCalls)
	}
	if _, ok := r.Get(id); !ok {
		t.Fatal("终态应留在注册表（Room 自毁前可查）")
	}
	mu.Unlock()
}

func TestFailureAndList(t *testing.T) {
	r := New(1)
	sentinel := errors.New("boom")
	_, _ = r.Submit(Spec{
		Kind: "a",
		Run: func(ctx context.Context, report func(int, string)) (any, error) {
			return nil, sentinel
		},
	})
	_, _ = r.Submit(Spec{
		Kind: "b",
		Run: func(ctx context.Context, report func(int, string)) (any, error) {
			return "x", nil
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		js := r.List()
		allFinal := len(js) == 2
		for _, j := range js {
			if j.Status == StatusRunning {
				allFinal = false
			}
		}
		if allFinal && len(js) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	byKind := map[string]string{}
	for _, j := range r.List() {
		byKind[j.Kind] = j.Status
	}
	if byKind["a"] != StatusFailed || byKind["b"] != StatusDone {
		t.Fatalf("状态不符: %v", byKind)
	}
	for _, j := range r.List() {
		if j.Kind == "a" && !strings.Contains(j.Err, "boom") {
			t.Fatalf("失败任务应带错误: %+v", j)
		}
	}
}

// TestConcurrentSubmit 并发提交不丢任务、不 panic。
func TestConcurrentSubmit(t *testing.T) {
	r := New(2)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_, _ = r.Submit(Spec{
					Kind: "load",
					Run: func(ctx context.Context, report func(int, string)) (any, error) {
						return "x", nil
					},
				})
			}
		}()
	}
	wg.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.List()) >= 160 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := len(r.List()); n < 160 {
		t.Fatalf("并发提交应不丢任务，got %d", n)
	}
}
