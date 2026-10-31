// Package goplugin：hashicorp go-plugin 形态的 Subprocess Provider。
// 每个 Room 独立子进程实例（Recipe.NewPlugin 语义：实例随 Room 生命周期创建）；
// 崩溃重启（rebind）由注入给插件包装层的 RemoteControl 承载，Room.Close →
// remote.Close → ctl.Close 回收子进程。宿主对具体插件零感知：握手配置、
// gRPC stub、远程包装全部来自 Recipe（注册表驱动）。
// 传输 = Phase D 单条 gRPC 常驻双向流（sdk/proto/plugin.proto，并发契约见其头注释）。
package goplugin

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"log/slog"
	"sync"
	"time"

	"roomillo/runtime/console"
	"roomillo/sdk/spi"
	"roomillo/sdk/types"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
)

// grpcFrameLimit 单帧上限（D4）：XLSX 导入请求（桥限 8MiB）与导出应答都经
// API 帧/同步帧整体过流，gRPC 默认单消息 4MiB 会截断大载荷——两端统一抬到 16MiB
//（客户端 dial + 子进程 serve 各自设置，见各插件 main 的 GRPCServer）。
const grpcFrameLimit = 16 << 20

type GoPlugin struct {
	exeDir string // 子进程 exe 所在目录
	sink   *console.Bus
	mu     sync.Mutex
	all    []*proc // 全部已启动子进程（宿主退出时统一回收）
}

type proc struct {
	client    *plugin.Client
	raw       any // Dispense 结果（插件包定义的 RPC 客户端，满足其数据接口）
	recipe    spi.Recipe
	startedAt time.Time
	restarts  int // rebind 崩溃重启计数（观测用；g.mu 保护）
}

// New 建 Provider。sink 非空时，子进程 stderr 与 go-plugin 宿主侧日志按
// goplugin/<name> 来源汇入 Console 总线（PLUGIN-CONSOLE-DESIGN §4.3）；nil = 落 os.Stderr。
func New(exeDir string, sink *console.Bus) *GoPlugin {
	if exeDir == "" {
		exeDir = "."
	}
	return &GoPlugin{exeDir: exeDir, sink: sink}
}

// Instantiate 为每个调用（= 每个 Room）启动独立子进程。
func (g *GoPlugin) Instantiate(name string) (types.Plugin, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.launch(name)
	if err != nil {
		return nil, err
	}
	return p.recipe.NewRemote(p.raw, &control{g: g, name: name, p: p}), nil
}

// launch 启动一个全新子进程并完成握手。调用方须持 g.mu。
func (g *GoPlugin) launch(name string) (*proc, error) {
	r, ok := recipe(name)
	if !ok {
		return nil, fmt.Errorf("goplugin: unknown plugin %q", name)
	}
	// D5：动态安装插件带 ExePath（installed 目录内）；编译集成走 exeDir 平铺惯例
	exe := r.ExePath
	if exe == "" {
		exe = filepath.Join(g.exeDir, name+".exe")
	}
	if _, err := os.Stat(exe); err != nil {
		return nil, fmt.Errorf("goplugin: 子进程缺失 %s（先构建插件 exe，见 plugins.lock exe= 项）: %w", exe, err)
	}
	cmd := exec.Command(exe)
	hideWindow(cmd) // Windows：阻止子进程弹出控制台窗口（管道握手不受影响）

	// 日志接管：子进程自身 stderr（含其 hclog 输出）与握手期错误都进 Console 总线
	logOut := io.Writer(os.Stderr)
	procStderr := io.Writer(os.Stderr)
	if g.sink != nil {
		logOut = g.sink.Writer("goplugin/" + name)
		procStderr = g.sink.Writer("goplugin/" + name)
	}

	// Phase D：单条 gRPC 常驻双向流（sdk/proto/plugin.proto）。NewRPCStub 返回
	// 实现 plugin.GRPCPlugin 的插件（宿主仍零感知）；服务端协议由子进程握手宣告，
	// 客户端在此只放行 gRPC。流会话由插件包装层经 sdk/channel 建立。
	cfg := plugin.NewClient(&plugin.ClientConfig{
		HandshakeConfig:  r.Handshake.(plugin.HandshakeConfig),
		AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
		Plugins:          map[string]plugin.Plugin{name: r.NewRPCStub().(plugin.Plugin)},
		Cmd:              cmd,
		Stderr:           procStderr,
		Logger:           hclog.New(&hclog.LoggerOptions{Level: hclog.Error, Output: logOut}),
		GRPCDialOptions: []grpc.DialOption{
			grpc.WithDefaultCallOptions(
				grpc.MaxCallRecvMsgSize(grpcFrameLimit),
				grpc.MaxCallSendMsgSize(grpcFrameLimit),
			),
		},
	})
	rpcClient, err := cfg.Client()
	if err != nil {
		cfg.Kill()
		return nil, fmt.Errorf("goplugin %q: 握手失败: %w", name, err)
	}
	// Windows 孤儿防护：子进程加入宿主 Job Object（KILL_ON_JOB_CLOSE）——
	// 宿主强杀/崩溃时内核回收子进程（job_windows.go）。pid 取自 ReattachConfig。
	if rc := cfg.ReattachConfig(); rc != nil && rc.Pid > 0 {
		if err := assignChildToHostJob(rc.Pid); err != nil {
			slog.Warn("goplugin: 子进程未能加入宿主 Job Object（孤儿风险）", "plugin", name, "pid", rc.Pid, "err", err)
		}
	}
	raw, err := rpcClient.Dispense(name)
	if err != nil {
		cfg.Kill()
		return nil, fmt.Errorf("goplugin %q: dispense 失败: %w", name, err)
	}
	p := &proc{client: cfg, raw: raw, recipe: r, startedAt: time.Now()}
	g.all = append(g.all, p)
	return p, nil
}

// ProcStatus 是一个子进程实例的观测快照（管理页进程查看用）。
type ProcStatus struct {
	Pid             int     `json:"pid"`
	UptimeSec       int64   `json:"uptime_sec"`
	Restarts        int     `json:"restarts"`
	Exited          bool    `json:"exited"`
	WorkingSetBytes uint64  `json:"working_set_bytes"`
	PrivateBytes    uint64  `json:"private_bytes"`
	CpuSec          float64 `json:"cpu_sec"`
}

// ProcMetrics 是单进程资源指标（内存/ CPU 时间），平台相关采样见 metrics_*.go。
type ProcMetrics struct {
	WorkingSetBytes uint64
	PrivateBytes    uint64
	CpuSec          float64
}

// ProcInfo 返回某插件的全部子进程实例观测（每 Room 一个实例，含 rebind 后的新实例）。
// 进程内插件无实例——返回空切片。
func (g *GoPlugin) ProcInfo(name string) []ProcStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []ProcStatus{}
	for _, p := range g.all {
		if p.recipe.PluginName != name {
			continue
		}
		pid := 0
		if rc := p.client.ReattachConfig(); rc != nil {
			pid = rc.Pid
		}
		m, merr := procMetricsByPid(pid)
		if merr != nil {
			// 常见于进程刚退出（管理页 10s 轮询会反复采样）——降级零值即可
			slog.Debug("goplugin: 进程指标采样失败", "pid", pid, "err", merr)
			m = ProcMetrics{}
		}
		out = append(out, ProcStatus{
			Pid:             pid,
			UptimeSec:       int64(time.Since(p.startedAt).Seconds()),
			Restarts:        p.restarts,
			Exited:          p.client.Exited(),
			WorkingSetBytes: m.WorkingSetBytes,
			PrivateBytes:    m.PrivateBytes,
			CpuSec:          m.CpuSec,
		})
	}
	return out
}

func recipe(name string) (spi.Recipe, bool) {
	for _, r := range spi.All() {
		if r.PluginName == name {
			return r, true
		}
	}
	return spi.Recipe{}, false
}

// Close 杀掉全部子进程（宿主退出时调用）。
func (g *GoPlugin) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, p := range g.all {
		p.client.Kill()
	}
	g.all = nil
	return nil
}

// KillByName 杀掉某插件的全部子进程实例（动态插件卸载用，DYNAMIC-PLUGINS-PLAN §7）。
// 返回杀掉的实例数。
func (g *GoPlugin) KillByName(name string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	killed := 0
	kept := g.all[:0]
	for _, p := range g.all {
		if p.recipe.PluginName == name {
			p.client.Kill()
			killed++
			continue
		}
		kept = append(kept, p)
	}
	g.all = kept
	return killed
}

// control 是 RemoteControl 的 per-launch 实现：Rebind 为本实例重拉子进程。
type control struct {
	g    *GoPlugin
	name string
	p    *proc
}

func (c *control) Exited() bool { return c.p.client.Exited() }

func (c *control) Rebind() (any, error) {
	c.g.mu.Lock()
	defer c.g.mu.Unlock()
	np, err := c.g.launch(c.name)
	if err != nil {
		return nil, err
	}
	prev := c.p.restarts
	c.p = np // 换绑：后续 Exited/Close 作用于新子进程
	np.restarts = prev + 1
	return np.raw, nil
}

func (c *control) Close() error {
	c.p.client.Kill()
	return nil
}
