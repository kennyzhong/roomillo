// Package types 是最底层：所有接口、共享类型、错误码。
// 等价于 cloudillo-rs 的 cloudillo-types crate。
// 约束：只允许依赖标准库，禁止依赖任何内部包。
package types

import (
	"encoding/json"
	"fmt"
)

// Envelope 是容器唯一认识的消息信封，业务无关。
// JSON 信封用于 PoC（可读、可用 wscat 调试）；生产可换纯二进制帧，字段语义不变。
//
// 路由语义（对齐设计文档 10.1 的 FeatureName）：
//   - Envelope.Feature 决定消息路由到哪个 Feature（客户端唯一需要知道的地址）；
//   - Plugin 级路由/解包发生在 Invoker/dispatcher 层（Phase D 的 gRPC 信封复用同一形状），
//     客户端永远不直接寻址 Plugin。
type Envelope struct {
	Ver     int    `json:"v"`
	Flags   int    `json:"flags"`
	Feature string `json:"feature"`
	Op      string `json:"op"`
	ReqID   uint32 `json:"reqId,omitempty"`
	ErrCode int    `json:"errCode,omitempty"`
	// Payload 语义由 Op 定义：JSON 信封下是**原样 JSON 值**（对象/字符串均可读，
	// 不做 base64——这是"JSON 信封可读"承诺的一部分）；二进制帧形态下才是不透明字节。
	// 容器对内容零知识。
	Payload json.RawMessage `json:"payload,omitempty"`
	// Ctype 声明 Payload 的编码方式（D3+，2026-10-04）：宿主/gate 零解释——
	// 解包语义归收发双方（按 feature/op 的契约）。缺省 0 = JSON 值。
	// 典型用法：插件自定义二进制协议（如 protobuf）经 JSON 线传输时，
	// payload = base64(二进制)（CtypeProtobufB64）或 protojson（CtypeProtoJSON，
	// 无 base64 开销，.proto 仍是单一契约源）。子进程流透传时由插件内层
	// 协议携带（pluginv1.Frame.payload 不透明）。
	Ctype int `json:"ctype,omitempty"`
}

// Ctype 常量：Payload 的编码方式声明。
const (
	CtypeJSON         = 0 // JSON 值（缺省，字段省略）
	CtypeProtoJSON    = 1 // protobuf 的 protojson 编码（.proto 契约源，无 base64）
	CtypeProtobufB64  = 2 // base64(protobuf 二进制)
)

// MarshalJSON 保证整封永远是合法 JSON：Payload 已是合法 JSON 值则原样输出，
// 否则（如纯文本错误消息）按 JSON 字符串编码。
func (e Envelope) MarshalJSON() ([]byte, error) {
	type alias Envelope // 防递归
	payload := json.RawMessage(e.Payload)
	if len(payload) > 0 && !json.Valid(payload) {
		b, err := json.Marshal(string(payload))
		if err != nil {
			return nil, err
		}
		payload = b
	}
	return json.Marshal(alias{
		Ver:     e.Ver,
		Flags:   e.Flags,
		Feature: e.Feature,
		Op:      e.Op,
		ReqID:   e.ReqID,
		ErrCode: e.ErrCode,
		Ctype:   e.Ctype,
		Payload: payload,
	})
}

const Ver1 = 1

// Flags 位定义
const (
	FlagRequest  = 1
	FlagResponse = 2
	FlagPush     = 4
	FlagAck      = 8
)

// 统一错误码——容器协议的一部分，全局一致。
// 插件专用错误码从 1000 起按区间注册，禁止占用 0-999。
const (
	ErrCodeNone           = 0
	ErrCodeBadRequest     = 1
	ErrCodeUnknownFeature = 2
	ErrCodeUnknownOp      = 3
	ErrCodeRoomClosed     = 4
	ErrCodeMailboxFull    = 5
	ErrCodeInternal       = 6
	ErrCodeNotFound       = 7
)

// StatusError 让 Feature 能携带错误码穿透到信封。
type StatusError struct {
	Code int
	Msg  string
}

func (e *StatusError) Error() string { return fmt.Sprintf("err %d: %s", e.Code, e.Msg) }

func NewStatusError(code int, msg string) *StatusError { return &StatusError{Code: code, Msg: msg} }
