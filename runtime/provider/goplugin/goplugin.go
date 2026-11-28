// Package goplugin：hashicorp go-plugin 形态的 Subprocess Provider。
// **每插件类型一个共享子进程，多 Room 承载**（2026-11-07 批次，反转原"每 Room
// 一进程"——隔离来自 Room 模型：每流一个 Handler 实例，不是进程边界）。
// 生命周期：首 Room 拉起（refcount++）→ 末 Room 关停（SHUTDOWN 优雅停机，
// 超时 Kill 兜底）；崩溃按类型集体 rebind（代际号防重复 launch）；Room 关停
// 只 detach（断流 + refcount--），插件 remote 层零改动。
// 宿主对具体插件零感知：握手配置、gRPC stub、远程包装全部来自 Recipe。
// 传输 = 单条 gRPC 常驻双向流（sdk/proto/plugin.proto）+ 一条控制流（INIT
// id="" 只承载 SHUTDOWN——refcount 归零/卸载/宿主退出时的优雅停机通道）。
package goplugin

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"roomillo/runtime/console"
	"github.com/kennyzhong/roomillo-sdk/channel"
	"github.com/kennyzhong/roomillo-sdk/spi"
	"github.com/kennyzhong/roomillo-sdk/types"

	pluginv1 "github.com/kennyzhong/roomillo-sdk/proto"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
)

// grpcFrameLimit 单帧上限（D4）：XLSX 导入请求（桥限 8MiB）与导出应答都经
// API 帧/同步帧整体过流，gRPC 默认单消息 4MiB 会截断大载荷——两端统一抬到 16MiB
//（客户端 dial + 子进程 serve 各自设置，见各插件 main 的 GRPCServer）。
const grpcFrameLimit = 16 << 20

// shutdownGrace 优雅停机等待：控制流 SHUTDOWN 发出后轮询进程退出，超时强杀。
const shutdownGrace = 3 * time.Second

type GoPlugin struct {
	exeDir string // 子进程 exe 所在目录
	sink   *console.Bus
	mu     sync.Mutex
	procs  map[string]*proc // pluginName -> 当前共享进程（最新代际）
	rooms  map[string]int   // pluginName -> 挂接房间数（refcount，跨 rebind 存续）
}

type proc struct {
	client    *plugin.Client
	raw       any              // Dispense 结果（插件包定义的 RPC 客户端，多 Room 共享）
	ctrl      *channel.Session // 控制流会话（SHUTDOWN 通道）
	recipe    spi.Recipe
	startedAt time.Time
	gen       uint64 // 代际号：每次 launch 递增——rebind 竞态的仲裁键
	restarts  int    // rebind 崩溃重启计数（观测用；g.mu 保护）
}

// New 建 Provider。sink 非空时，子进程 stderr 与 go-plugin 宿主侧日志按
// goplugin/<name> 来源汇入 Console 总线（PLUGIN-CONSOLE-DESIGN §4.3）；nil = 落 os.Stderr。
func New(exeDir string, sink *console.Bus) *GoPlugin {
	if exeDir == "" {
		exeDir = "."
	}
	return &GoPlugin{
		exeDir: exeDir,
		sink:   sink,
		procs:  map[string]*proc{},
		rooms:  map[string]int{},
	}
}

// Instantiate 为 Room 装配插件：附着该类型的共享子进程（不存在则拉起），
// refcount++ 并返回 per-Room 的远程包装（包装层自开流 + INIT 带 room id）。
func (g *GoPlugin) Instantiate(name string) (types.Plugin, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := recipe(name)
	if !ok {
		return nil, fmt.Errorf("goplugin: unknown plugin %q", name)
	}
	p, ok := g.procs[name]
	if !ok {
		var err error
		if p, err = g.launchLocked(name); err != nil {
			return nil, err
		}
	}
	g.rooms[name]++
	return r.NewRemote(p.raw, &control{g: g, name: name, gen: p.gen}), nil
}

// launchLocked 启动共享子进程并完成握手 + 控制流建立。调用方须持 g.mu。
func (g *GoPlugin) launchLocked(name string) (*proc, error) {
	r, ok := recipe(name)
	if !ok {
		return nil, fmt.Errorf("goplugin: unknown plugin %q", name)
	}
	gen := uint64(1)
	if prev := g.procs[name]; prev != nil {
		gen = prev.gen + 1
	}
	// D5：动态安装插件带 ExePath（installed 目录内）；编译集成走 exeDir 平铺惯例。
	// 跨平台（GB-1）：exe 名按 GOOS 出（windows=.exe，其余无后缀）；双名回退
	// 兼容混合目录（Windows 上手放的裸名 / Linux 上按 Windows 惯例编的 .exe——
	// Linux 可执行文件名不影响 exec）。
	exe := r.ExePath
	if exe == "" {
		exe = g.resolveExe(name)
		if exe == "" {
			want := filepath.Join(g.exeDir, name+exeSuffix())
			return nil, fmt.Errorf("goplugin: 子进程缺失 %s（先构建插件二进制，见 plugins.lock exe= 项）: %w", want, os.ErrNotExist)
		}
	}
	cmd := exec.Command(exe)
	applySysProcAttr(cmd) // Linux: Pdeathsig（父死子灭，孤儿防护内核级兜底）
	hideWindow(cmd) // Windows：阻止子进程弹出控制台窗口（管道握手不受影响）

	// 日志接管：子进程自身 stderr（含其 hclog 输出）与握手期错误都进 Console 总线
	logOut := io.Writer(os.Stderr)
	procStderr := io.Writer(os.Stderr)
	if g.sink != nil {
		logOut = g.sink.Writer("goplugin/" + name)
		procStderr = g.sink.Writer("goplugin/" + name)
	}

	// 单条 gRPC 常驻双向流（sdk/proto/plugin.proto）。NewRPCStub 返回实现
	// plugin.GRPCPlugin 的插件（宿主仍零感知）；服务端协议由子进程握手宣告，
	// 客户端在此只放行 gRPC。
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
	// 控制流（INIT id=""）：SHUTDOWN 的唯一通道（v3 协议）。
	ctrl, err := openControlStream(name, raw)
	if err != nil {
		cfg.Kill()
		return nil, fmt.Errorf("goplugin %q: 控制流建立失败: %w", name, err)
	}
	p := &proc{client: cfg, raw: raw, ctrl: ctrl, recipe: r, startedAt: time.Now(), gen: gen}
	g.procs[name] = p
	return p, nil
}

func openControlStream(name string, raw any) (*channel.Session, error) {
	cli, ok := raw.(pluginv1.PluginChannelClient)
	if !ok {
		return nil, fmt.Errorf("dispense 结果不是通道客户端（%T）", raw)
	}
	stream, err := cli.Channel(context.Background())
	if err != nil {
		return nil, err
	}
	s := channel.Start(stream, nil)
	if _, err := s.Call(context.Background(), &pluginv1.Frame{Plugin: name, Type: channel.FrameInit, Id: ""}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// exeSuffix 当前平台的子进程二进制后缀（windows=.exe，其余空）。
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// resolveExe 双名回退解析子进程二进制：平台惯例名优先，另一名兜底。
// 返回空串 = 两名都不存在（调用方报错带期望路径）。
func (g *GoPlugin) resolveExe(name string) string {
	candidates := []string{name + exeSuffix(), name}
	if exeSuffix() == "" {
		candidates = []string{name, name + ".exe"}
	}
	for _, c := range candidates {
		p := filepath.Join(g.exeDir, c)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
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

// ProcInfo 返回某插件的共享子进程观测（v3 语义：每类型至多一个进程；含
// rebind 后的最新代际）。进程内插件无实例——返回空切片。
func (g *GoPlugin) ProcInfo(name string) []ProcStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []ProcStatus{}
	p, ok := g.procs[name]
	if !ok {
		return out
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

// shutdownProcLocked 优雅停机（须持 g.mu）：控制流 SHUTDOWN → 等退出（超时
// 强杀）→ 摘除。refcount 清零（卸载路径防御）。
func (g *GoPlugin) shutdownProcLocked(name string) {
	p, ok := g.procs[name]
	if !ok {
		return
	}
	delete(g.procs, name)
	g.rooms[name] = 0
	if p.ctrl != nil {
		p.ctrl.Send(&pluginv1.Frame{Plugin: name, Type: channel.FrameShutdown})
	}
	deadline := time.Now().Add(shutdownGrace)
	for time.Now().Before(deadline) {
		if p.client.Exited() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	slog.Warn("goplugin: 优雅停机超时，强杀", "plugin", name)
	p.client.Kill()
}

// Close 杀掉全部共享子进程（宿主退出时调用）：先全部广播 SHUTDOWN，统一
// 等待窗口，最后强杀兜底——总耗时有界，不随插件数线性放大。
func (g *GoPlugin) Close() error {
	g.mu.Lock()
	procs := g.procs
	g.procs = map[string]*proc{}
	g.rooms = map[string]int{}
	g.mu.Unlock()
	for _, p := range procs {
		if p.ctrl != nil {
			p.ctrl.Send(&pluginv1.Frame{Plugin: p.recipe.PluginName, Type: channel.FrameShutdown})
		}
	}
	deadline := time.Now().Add(shutdownGrace)
	for _, p := range procs {
		for time.Now().Before(deadline) && !p.client.Exited() {
			time.Sleep(50 * time.Millisecond)
		}
	}
	for _, p := range procs {
		p.client.Kill()
	}
	return nil
}

// KillByName 杀掉某插件的共享子进程（动态插件卸载用，DYNAMIC-PLUGINS-PLAN §7）。
// 走 SHUTDOWN 优雅路径；返回杀掉的进程数（0/1）。
func (g *GoPlugin) KillByName(name string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.procs[name]; !ok {
		return 0
	}
	g.shutdownProcLocked(name)
	return 1
}

// control 是 RemoteControl 的 per-Room 实现：Close=detach（refcount--，归零
// 触发优雅停机）；Exited/Rebind 以代际号仲裁——别的房间先重绑则附着新代际，
// 自己先发现崩溃才重拉（绝不多 launch）。
type control struct {
	g    *GoPlugin
	name string
	gen  uint64 // 附着时的进程代际
}

func (c *control) Exited() bool {
	c.g.mu.Lock()
	defer c.g.mu.Unlock()
	p := c.g.procs[c.name]
	if p == nil || p.gen != c.gen {
		return true // 我附着的进程已被替换/回收——raw 已过期，按已退出对待
	}
	return p.client.Exited()
}

func (c *control) Rebind() (any, error) {
	c.g.mu.Lock()
	defer c.g.mu.Unlock()
	p := c.g.procs[c.name]
	if p != nil && p.gen != c.gen {
		// 别的房间已重绑：附着新代际（不 launch——代际仲裁防重复进程）。
		c.gen = p.gen
		return p.raw, nil
	}
	if p == nil || p.client.Exited() {
		// 我先发现崩溃（或 shutdown 竞态后仍有房间挂着）：重拉共享进程。
		np, err := c.g.launchLocked(c.name)
		if err != nil {
			return nil, err
		}
		if p != nil {
			np.restarts = p.restarts + 1
			p.client.Kill() // 旧实例资源回收（进程已死，Kill 清理客户端）
		}
		c.gen = np.gen
		return np.raw, nil
	}
	// 假警报（进程活着）：原样返回，上层重试即可。
	return p.raw, nil
}

// Close detach：断流由插件 remote 层负责（它先关自己的流会话再调这里）；
// 这里只做 refcount--，归零触发优雅停机。
func (c *control) Close() error {
	c.g.mu.Lock()
	defer c.g.mu.Unlock()
	if c.g.rooms[c.name] > 0 {
		c.g.rooms[c.name]--
	}
	if c.g.rooms[c.name] == 0 {
		g := c.g // 闭包外无锁重入（shutdownProcLocked 要求持锁，这里已持有）
		g.shutdownProcLocked(c.name)
	}
	return nil
}
