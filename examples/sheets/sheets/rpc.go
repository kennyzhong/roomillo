package sheets

// RPC 层：宿主与 go-plugin 子进程之间的 net/rpc 契约（协议选 net/rpc——
// 不需要 protoc 工具链；gRPC + 常驻 bidi stream（proto/plugin.proto）留给
// 高频场景（ydoc），sheets 的 set_cell 频率 unary 足够）。
// Server 半边跑在子进程，Client 半边跑在宿主——两边共用本文件的类型，
// 保证契约不漂移。

import (
	"net/rpc"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
)

// Handshake 子进程握手配置（宿主与子进程必须一致）。
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  1,
	MagicCookieKey:   "ROOMILLO_SHEETS_PLUGIN",
	MagicCookieValue: "roomillo-sheets-v1",
}

// ---- net/rpc 参数/回值 ----

type SetCellArgs struct {
	Book string
	Key  string
	Cell Cell
}

type SetCellReply struct {
	Applied bool
}

type GetRegionArgs struct {
	Book         string
	Sheet        int
	R0, C0, R1C1 int
	C1           int
}

type GetRegionReply struct {
	Cells map[string]Cell
}

// ---- Server（子进程侧）----

// RPCServer 把 Core 暴露成 net/rpc 服务。
// 方法签名遵循 net/rpc 规则：(args, *reply) error。
type RPCServer struct {
	impl   Core
	logger hclog.Logger
}

func NewRPCServer(impl Core, logger hclog.Logger) *RPCServer {
	return &RPCServer{impl: impl, logger: logger}
}

func (s *RPCServer) SetCell(args SetCellArgs, reply *SetCellReply) error {
	applied, err := s.impl.SetCell(args.Book, args.Key, args.Cell)
	if err != nil {
		return err
	}
	reply.Applied = applied
	return nil
}

func (s *RPCServer) GetRegion(args GetRegionArgs, reply *GetRegionReply) error {
	cells, err := s.impl.GetRegion(args.Book, args.Sheet, args.R0, args.C0, args.R1C1, args.C1)
	if err != nil {
		return err
	}
	reply.Cells = cells
	return nil
}

// Plugin 实现 hashicorp go-plugin 的插件接口（net/rpc 形态）。
type RPCPlugin struct {
	impl Core
}

func NewRPCPlugin(impl Core) *RPCPlugin { return &RPCPlugin{impl: impl} }

func (p *RPCPlugin) Server(*plugin.MuxBroker) (any, error) {
	return &RPCServer{impl: p.impl}, nil
}

func (p *RPCPlugin) Client(b *plugin.MuxBroker, c *rpc.Client) (any, error) {
	return &RPCClient{client: c}, nil
}

// ---- Client（宿主侧 stub）----

type RPCClient struct {
	client *rpc.Client
}

func (c *RPCClient) SetCell(book, key string, cell Cell) (bool, error) {
	var reply SetCellReply
	if err := c.client.Call("Plugin.SetCell", SetCellArgs{Book: book, Key: key, Cell: cell}, &reply); err != nil {
		return false, err
	}
	return reply.Applied, nil
}

func (c *RPCClient) GetRegion(book string, sheet, r0, c0, r1, c1 int) (map[string]Cell, error) {
	var reply GetRegionReply
	if err := c.client.Call("Plugin.GetRegion", GetRegionArgs{
		Book: book, Sheet: sheet, R0: r0, C0: c0, R1C1: r1, C1: c1,
	}, &reply); err != nil {
		return nil, err
	}
	return reply.Cells, nil
}

// 编译期保证 Client 满足 Core（宿主代理直接可当 sheets 数据面用）。
var _ Core = (*RPCClient)(nil)
