// Package rules：业务规则引擎（占位，动手前必读）。
//
// ⚠ 技术风险提示：
//
//  1. 定位——规则引擎是一个 **Plugin**（rules 插件），不是 core 旁路。
//     规则执行是慢调用，绝不能放进 Room Actor 循环阻塞整个房间；
//     PC 端形态下应跑在 go-plugin 子进程（Provider 抽象的用武之地），
//     结果经 mailbox 投递回 Actor。
//
//  2. goccy/go-python（纯 Go 的 Python 解释器）目前仍处早期：
//     C 扩展生态（numpy/pandas 等）不可用、性能远低于 CPython。
//     若规则依赖这些库，直接出局。选型前先做一周兼容性 spike：
//     列出规则用到的全部 import，逐个验证可用性 + 性能基线。
//
//  3. 备选方案（按迁移成本排序）：
//     a. CEL-go / expr-lang——Go 原生表达式引擎，毫秒级、无依赖问题；
//     b. 独立 Python 服务（子进程/gRPC）——保留完整 CPython 生态；
//     c. CGO 嵌入 CPython——能力完整，但破坏纯 Go 构建，仅限子进程形态。
//
//  4. 若规则必须读/写 Room 内数据，正确路径是：规则插件经信封向
//     Room 提交查询/变更消息（与前端同一协议），而不是直接拿数据引用。
package rules

import "context"

// RuleEngine 是规则插件的能力接口草案。
// 实现方：goccy-go-python / CEL / 独立 Python 服务——接口不变，实现可换。
type RuleEngine interface {
	// Eval 同步求值。实现必须自带超时（规则脚本可能死循环），
	// 超时与 panic 都要转成 error，绝不能向上传导阻塞调用方。
	Eval(ctx context.Context, rule string, input map[string]any) (output map[string]any, err error)
}
