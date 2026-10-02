package types

import "context"

// APIHandler 是插件 API 面的宿主侧契约（D1b，app/ARCHITECTURE.md §4.5）。
// HTTP bridge（POST /api/plugin/{type}/{id}）鉴权后经 container 到达实现。
//
// 语义：
//   - id      文档 ID（与 Room 面同 id 寻址；room id == doc id）
//   - identity 主干服务端注入的会话身份（禁止客户端自报）
//   - body    请求体原样字节 = [2字节 type（大端 uint16）][protobuf 消息]，
//     实现内部按 type 分发（ApiRouter）并解包具体消息——主干不解释
//   - code    业务状态（HTTP 语义：0 视为 200）；resp = 应答字节
//     （[2字节 type][protobuf]；错误应答类型码 0x0000 = ApiError）
//   - err     仅传输层错误（会话断开等）；业务错误一律走 code
//
// 并发契约：子进程形态的实现（remote 包装）经流会话进入插件 recv loop，
// 与 Room op 天然串行；进程内形态的实现必须自行保证与 Actor 循环互斥
// （推荐 ctx.After(0, fn) 回流 mailbox），否则数据竞争责任在插件。
type APIHandler interface {
	Api(ctx context.Context, id, identity string, body []byte) (code int32, resp []byte, err error)
}
