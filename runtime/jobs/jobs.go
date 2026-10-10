// Package jobs 是通用后台任务执行器（COLLAB-DESIGN §3，C3 引擎原语）：
// 注册表 + 固定 worker 池 + 取消。
//
// 回流契约（关键）：Run 在 worker goroutine 执行（可以阻塞、可以慢）；
// Spec.Post 由调用方注入——宿主侧传 `func(fn func()) { ctx.After(0, fn) }`
// 的包装，把完成事件**转投回源 Room 的 Actor 循环**（单写者纪律不破）；
// 子进程侧传写泵包装。runner 自身不感知 Room。
//
// 状态机：running → done | failed | canceled。终态不可逆。
// 诚实边界：注册表纯内存（重启清空）；不做持久执行、不做调度。
package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Job 状态常量。
const (
	StatusRunning  = "running"
	StatusDone     = "done"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

// Job 是注册表里的一条任务（JSON 形状即任务中心 UI 的数据契约）。
type Job struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Status      string    `json:"status"`
	Progress    int       `json:"progress"` // 0-100
	ProgressMsg string    `json:"progress_msg,omitempty"`
	Err         string    `json:"err,omitempty"`
	Owner       string    `json:"owner,omitempty"` // ownerRoom/ownerMember
	Result      string    `json:"result,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	FinishedAt  time.Time `json:"finished_at,omitempty"`
}

// Spec 是一次任务提交。
type Spec struct {
	Kind  string
	Owner string // 如 "room/member"
	// Run 在 worker goroutine 执行。ctx 被 Cancel 时返回 ctx.Err()；
	// report 汇报进度（线程安全，进度写入注册表，无节流——调用频率由任务自控）。
	Run func(ctx context.Context, report func(percent int, msg string)) (any, error)
	// OnDone 在 Post 注入的 goroutine 里被调用（对宿主：源 Room 的 Actor 循环）。
	// result 是 Run 的返回值。OnDone 不得阻塞。
	OnDone func(job Job, result any)
	// Post 把 fn 转投回调用方的串行循环（宿主：ctx.After(0, fn) 包装）。
	Post func(fn func())
}

// ErrUnknown 任务不存在。
var ErrUnknown = errors.New("jobs: unknown job")

// ErrNotCancelable 任务已到终态，无法取消。
var ErrNotCancelable = errors.New("jobs: job not cancelable")

// ErrQueueFull 任务队列已满（worker 数 × 队列深度都被占满）。
var ErrQueueFull = errors.New("jobs: queue full")

type task struct {
	id   string
	spec Spec
	ctx  context.Context
}

type Runner struct {
	mu      sync.Mutex
	jobs    map[string]*Job
	cancels map[string]context.CancelFunc
	queue   chan *task
}

// New 建执行器：workers = 并发 worker 数（其余在队列排队，深度 256）。
func New(workers int) *Runner {
	if workers <= 0 {
		workers = 2
	}
	r := &Runner{
		jobs:    map[string]*Job{},
		cancels: map[string]context.CancelFunc{},
		queue:   make(chan *task, 256),
	}
	for i := 0; i < workers; i++ {
		go r.worker()
	}
	return r
}

func (r *Runner) worker() {
	for t := range r.queue {
		res, err := t.spec.Run(t.ctx, func(percent int, msg string) {
			r.update(t.id, func(j *Job) {
				if j.Status != StatusRunning {
					return
				}
				j.Progress = clamp(percent)
				j.ProgressMsg = msg
			})
		})
		r.finalize(t.id, err, res)
		if t.spec.Post != nil && t.spec.OnDone != nil {
			snapshot, ok := r.snapshot(t.id)
			if ok {
				t.spec.Post(func() { t.spec.OnDone(snapshot, res) })
			}
		}
	}
}

// Submit 提交任务并立即返回 ID（异步执行；队列满返回错误）。
func (r *Runner) Submit(s Spec) (string, error) {
	if s.Run == nil {
		return "", fmt.Errorf("jobs: Run 必填")
	}
	id := newID()
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{id: id, spec: s, ctx: ctx}
	r.mu.Lock()
	r.jobs[id] = &Job{
		ID: id, Kind: s.Kind, Status: StatusRunning, Owner: s.Owner,
		CreatedAt: time.Now(),
	}
	r.cancels[id] = cancel
	r.mu.Unlock()
	select {
	case r.queue <- t:
	default:
		r.mu.Lock()
		delete(r.jobs, id)
		delete(r.cancels, id)
		r.mu.Unlock()
		cancel()
		return "", ErrQueueFull
	}
	return id, nil
}

// Cancel 取消一个运行中的任务；已到终态返回 false。
func (r *Runner) Cancel(id string) bool {
	r.mu.Lock()
	cancel, ok := r.cancels[id]
	if ok {
		delete(r.cancels, id)
	}
	if j, ok := r.jobs[id]; ok && j.Status == StatusRunning {
		j.Status = StatusCanceled
		j.Progress = 100
		j.FinishedAt = time.Now()
	}
	r.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// Get 取单条任务快照。
func (r *Runner) Get(id string) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

// List 返回全部任务快照（按提交时间倒序——新的在前）。
func (r *Runner) List() []Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Job, 0, len(r.jobs))
	for _, j := range r.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].CreatedAt.After(out[k].CreatedAt) })
	return out
}

// finalize 收敛终态（取消优先——Cancel 先标 canceled 时 Run 的错误不再覆盖）。
func (r *Runner) finalize(id string, runErr error, res any) {
	r.mu.Lock()
	j, ok := r.jobs[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	if j.Status != StatusRunning {
		r.mu.Unlock()
		return
	}
	j.Progress = 100
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			j.Status = StatusCanceled
		} else {
			j.Status = StatusFailed
			j.Err = runErr.Error()
		}
	} else {
		j.Status = StatusDone
		j.Result = fmtValue(res)
	}
	j.FinishedAt = time.Now()
	r.mu.Unlock()
}

func (r *Runner) update(id string, fn func(*Job)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j, ok := r.jobs[id]; ok {
		fn(j)
	}
}

func (r *Runner) snapshot(id string) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func clamp(p int) int {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func fmtValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

const idAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func newID() string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	for i := range buf {
		buf[i] = idAlphabet[int(buf[i])%len(idAlphabet)]
	}
	return string(buf)
}
