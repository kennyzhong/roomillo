// clog —— 前端生命周期日志进 Console（P4a 扩展，PLUGIN-CONSOLE-DESIGN §4.3）。
// 浏览器侧事件（登录/登出/沙盒打开关闭）经宿主端点写入 Console 总线，分级生效。
// 静默失败：日志通道不可用绝不能影响页面功能。
//
// 401 熔断：未登录（登录页 boot）或会话因服务端重启失效时，请求会得到 401——
// 首次 401 后永久关闭本标签页的日志发送（避免 DevTools 刷 401 噪音）；
// 重新登录成功后自动恢复。

const LEVELS = new Set(['DEBUG', 'INFO', 'WARN', 'ERROR'])
let enabled = true

export function enableClog() {
  enabled = true
}

export function clog(level, msg, source = 'shell') {
  if (!enabled) return
  const lv = LEVELS.has(level) ? level : 'INFO'
  try {
    fetch('/api/console/client-log', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ level: lv, source, msg: String(msg).slice(0, 2000) }),
      keepalive: true,
    })
      .then((r) => {
        if (r.status === 401) enabled = false
      })
      .catch(() => {})
  } catch {
    /* ignore */
  }
}
