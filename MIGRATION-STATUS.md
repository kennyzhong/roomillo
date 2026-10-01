# 迁移执行记录（2026-10-01，全部完成 ✅）

ARCHITECTURE.md 已同步为最终形态；本文档留作执行记录。

## 验证结果
- `go build ./...` × trunk / sdk / runtime / 9×examples / plugins/ui-template：全绿
- `go test`：sdk spi（fail-fast 新语义）✓；runtime container（Room 规格自包含桩）✓；runtime gate（端到端规格内联桩）✓；e2e 双冒烟 ✓（echo + sheets 子进程，登录后 IPv4）
- genregistry：默认=ui-template；`-plugins` 动态挂 sheets → probe 显示 `subprocess: true` → 还原干净
- registry-probe：Recipe JSON 正常，Type 冲突 panic 落构建期
- 双端 exe：bin/roomillo-server.exe（20M）/ bin/roomillo-desktop.exe（24M，无 -desktop 参数）
- npm workspaces 重连（web/shell + plugins/*/frontend → junction 重建），前端构建产物进 webassets 暂存
- **sheets 子进程全链路冒烟通过**：genregistry 挂载 → server 内嵌 registry → goplugin 每 Room 拉起 sheets.exe
  → Recipe 驱动握手 → RPCClient 远程包装 → set_cell 往返 ✓（同时验证了 P0 修复：每 Room 独立子进程）

## 过程中的坑（备忘）
- 大 heredoc 会被 shell 截断（~10KB+）——长文件用 Write 工具
- `rm -rf internal/plugin internal/feature` 抢在 sheets mv 之前执行，源文件从备份 tar 恢复
- sed `s|"roomillo/internal/|roomillo/runtime/|g` 丢了左引号 → "missing import path"，3 个文件修复
- cmd 分家后 blank import 清单必须被 main 显式 import（旧架构 plugins.go 在同包自动生效）——
  忘了导致 /api/apps 返回 []，已加 `_ "roomillo/internal/registry"`
- e2e 冒烟必须先登录（WS 升级有鉴权）且走 127.0.0.1（Windows localhost→[::1] 被拒）
- spi_test 旧断言"重复 Type 静默忽略"已改写为 fail-fast（panic 语义）并锁定

## 遗留（ARCHITECTURE.md §6）
sandbox+scoped token / Room 空闲回收 / Feature 能力边界 / build-app-common+manifest.ts / op log compact
