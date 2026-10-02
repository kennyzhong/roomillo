package sheets

// 通道层：宿主与 go-plugin 子进程之间的 Phase D 协议（sdk/proto/plugin.proto）。
// 单条 gRPC 常驻双向流，本插件帧用法：
//   INIT      握手：宿主首帧 → 子进程原样回 ack（req_id 关联）
//   SYNC_REQ  payload = sheetsv1.Op（oneof 分发）
//   SYNC_RESP payload = sheetsv1.Resp，req_id 关联
// 协议升级：ProtocolVersion 1→2（net/rpc unary 退役；旧 exe 与新宿主在握手期响亮失配）。
// 两边共用本文件的类型与编解码，保证契约不漂移。
//
// 并发契约（plugin.proto 头注释）：子进程侧 HandleFrame 在 recv loop 内联执行，
// 是唯一状态访问者——数据状态无 mutex，由构造保证。

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/hashicorp/go-plugin"

	"roomillo/examples/sheets/proto"
	"roomillo/sdk/channel"
	pluginv1 "roomillo/sdk/proto"
)

// Handshake 子进程握手配置（宿主与子进程必须一致）。
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  2,
	MagicCookieKey:   "ROOMILLO_SHEETS_PLUGIN",
	MagicCookieValue: "roomillo-sheets-v1",
}

const pluginName = "sheets"

// 插件业务错误码（types 约定：≥1000 归插件）。
const (
	errCodeBadRequest = 1001
	errCodeInternal   = 1002
)

// ---- 子进程侧：recv loop 即 actor ----

type opHandler struct{ impl Core }

func (h *opHandler) HandleFrame(f *pluginv1.Frame, send func(*pluginv1.Frame)) {
	switch f.Type {
	case channel.FrameInit:
		send(&pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameInit, ReqId: f.ReqId})
	case channel.FrameSyncReq:
		payload, errCode := h.syncReq(f.Payload)
		send(&pluginv1.Frame{Plugin: f.Plugin, Type: channel.FrameSyncResp, ReqId: f.ReqId, ErrCode: errCode, Payload: payload})
	default:
		// 未知帧型：忽略（前向兼容，D1b 的 API_REQ 由后续版本处理）。
	}
}

func (h *opHandler) syncReq(payload []byte) ([]byte, int32) {
	var op sheetsv1.Op
	if err := proto.Unmarshal(payload, &op); err != nil {
		return nil, errCodeBadRequest
	}
	resp := &sheetsv1.Resp{}
	switch body := op.Body.(type) {
	case *sheetsv1.Op_SetCell:
		applied, err := h.impl.SetCell(body.SetCell.Book, body.SetCell.Key,
			Cell{Val: body.SetCell.V, Ts: body.SetCell.Ts, By: body.SetCell.By})
		if err != nil {
			return nil, errCodeInternal
		}
		resp.Body = &sheetsv1.Resp_SetCell{SetCell: &sheetsv1.SetCellResp{Applied: applied}}
	case *sheetsv1.Op_GetRegion:
		cells, err := h.impl.GetRegion(body.GetRegion.Book, int(body.GetRegion.Sheet),
			int(body.GetRegion.R0), int(body.GetRegion.C0), int(body.GetRegion.R1), int(body.GetRegion.C1))
		if err != nil {
			return nil, errCodeInternal
		}
		m := make(map[string]*sheetsv1.Cell, len(cells))
		for k, c := range cells {
			m[k] = &sheetsv1.Cell{V: c.Val, Ts: c.Ts, By: c.By}
		}
		resp.Body = &sheetsv1.Resp_GetRegion{GetRegion: &sheetsv1.GetRegionResp{Cells: m}}
	default:
		return nil, errCodeBadRequest
	}
	b, err := proto.Marshal(resp)
	if err != nil {
		return nil, errCodeInternal
	}
	return b, 0
}

// channelServer 把 recv loop 接到 plugin.v1 服务（子进程半边）。
type channelServer struct {
	pluginv1.UnimplementedPluginChannelServer
	impl Core
}

func (s *channelServer) Channel(stream pluginv1.PluginChannel_ChannelServer) error {
	return channel.Serve(stream, &opHandler{impl: s.impl})
}

// ---- go-plugin gRPC 插件接口 ----

// ChannelPlugin 实现 hashicorp go-plugin 的 gRPC 插件形态。嵌入
// NetRPCUnsupportedPlugin 以满足 go-plugin 的 Plugin 接口（net/rpc 半边禁用）——
// 服务端按"插件类型 + GRPCServer 非空"自动选 gRPC 协议。
type ChannelPlugin struct {
	plugin.NetRPCUnsupportedPlugin
	impl Core
}

func NewChannelPlugin(impl Core) *ChannelPlugin { return &ChannelPlugin{impl: impl} }

func (p *ChannelPlugin) GRPCServer(b *plugin.GRPCBroker, s *grpc.Server) error {
	pluginv1.RegisterPluginChannelServer(s, &channelServer{impl: p.impl})
	return nil
}

func (p *ChannelPlugin) GRPCClient(ctx context.Context, b *plugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return pluginv1.NewPluginChannelClient(c), nil
}

// ---- 宿主侧 stub（Core 代理）----

// StreamClient 宿主侧 Core 代理：流会话 + INIT 握手 + SYNC_REQ 往返。
type StreamClient struct {
	sess *channel.Session
}

func newStreamClient(raw pluginv1.PluginChannelClient) (*StreamClient, error) {
	stream, err := raw.Channel(context.Background())
	if err != nil {
		return nil, fmt.Errorf("sheets: 打开通道流: %w", err)
	}
	return &StreamClient{sess: channel.Start(stream, nil)}, nil
}

func (c *StreamClient) handshake() error {
	_, err := c.sess.Call(context.Background(), &pluginv1.Frame{Plugin: pluginName, Type: channel.FrameInit})
	return err
}

func (c *StreamClient) close() { c.sess.Close() }

func (c *StreamClient) call(op *sheetsv1.Op) (*sheetsv1.Resp, error) {
	payload, err := proto.Marshal(op)
	if err != nil {
		return nil, err
	}
	resp, err := c.sess.Call(context.Background(), &pluginv1.Frame{Plugin: pluginName, Type: channel.FrameSyncReq, Payload: payload})
	if err != nil {
		return nil, err
	}
	if resp.ErrCode != 0 {
		return nil, fmt.Errorf("sheets plugin: errCode=%d", resp.ErrCode)
	}
	var r sheetsv1.Resp
	if err := proto.Unmarshal(resp.Payload, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *StreamClient) SetCell(book, key string, cell Cell) (bool, error) {
	r, err := c.call(&sheetsv1.Op{Body: &sheetsv1.Op_SetCell{SetCell: &sheetsv1.SetCellReq{
		Book: book, Key: key, V: cell.Val, Ts: cell.Ts, By: cell.By,
	}}})
	if err != nil {
		return false, err
	}
	return r.GetSetCell().GetApplied(), nil
}

func (c *StreamClient) GetRegion(book string, sheet, r0, c0, r1, c1 int) (map[string]Cell, error) {
	r, err := c.call(&sheetsv1.Op{Body: &sheetsv1.Op_GetRegion{GetRegion: &sheetsv1.GetRegionReq{
		Book: book, Sheet: int32(sheet), R0: int32(r0), C0: int32(c0), R1: int32(r1), C1: int32(c1),
	}}})
	if err != nil {
		return nil, err
	}
	out := make(map[string]Cell, len(r.GetGetRegion().GetCells()))
	for k, v := range r.GetGetRegion().GetCells() {
		out[k] = Cell{Val: v.GetV(), Ts: v.GetTs(), By: v.GetBy()}
	}
	return out, nil
}

// 编译期保证 Client 满足 Core（宿主代理直接可当 sheets 数据面用）。
var _ Core = (*StreamClient)(nil)
