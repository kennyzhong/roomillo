// legacyapp —— 存量 Go 应用适配样例（DYNAMIC-PLUGINS-PLAN §13/D22，P1 验收载体）。
//
// 仓库形态 = 两 main + 零 sdk 依赖核心：
//
//	cmd/server/main.go          存量启动模式（独立 HTTP 服务，传统运维）
//	cmd/legacyapp-plugin/main.go roomillo 壳（dynamic.Serve，装配为动态插件）
//	adapter/                    唯一 import roomillo 的适配层（Envelope op ↔ core 调用）
//	internal/core/              业务核心 —— 零 roomillo 依赖（自己的并发与事件总线）
//
// 核心不知道 roomillo 存在；壳把核心"翻译"进插件协议。这就是"插件是个壳"。
module roomillo/examples/legacyapp

go 1.25.0

require roomillo/sdk v0.0.0

require (
	github.com/fatih/color v1.13.0 // indirect
	github.com/golang/protobuf v1.5.4 // indirect
	github.com/hashicorp/go-hclog v1.6.3 // indirect
	github.com/hashicorp/go-plugin v1.8.0 // indirect
	github.com/hashicorp/yamux v0.1.2 // indirect
	github.com/mattn/go-colorable v0.1.12 // indirect
	github.com/mattn/go-isatty v0.0.17 // indirect
	github.com/oklog/run v1.1.0 // indirect
	golang.org/x/net v0.57.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.40.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260706201446-f0a921348800 // indirect
	google.golang.org/grpc v1.84.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace roomillo/sdk => ../../sdk
