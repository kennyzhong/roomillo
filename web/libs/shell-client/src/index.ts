// @roomillo/shell-client —— 子应用侧的 shell 协议客户端（框架无关 TS）。
// 协议 v1：shell 在 iframe load 后投递 {sys:'shell', type:'init', props}，
// 子应用回 {sys:'app', type:'ready'}；此后 shell 可推 theme 等事件。
// 数据面（WebSocket/HTTP）不经此协议——子应用同源直连后端。
//
// 诊断（2026-10-10）：握手收发全量打点进宿主 Console（同源 POST
// /api/console/client-log，source=app/<type>）；导出 shellDiag 供插件的
// WS/数据链路复用同一通道。静默失败：诊断通道不可用绝不影响功能。

export interface ShellProps {
  [key: string]: unknown
}

export interface ShellMessage {
  v: number
  sys: 'shell' | 'app'
  type: string
  [key: string]: unknown
}

export interface ShellConnection {
  /** 握手时 shell 下发的属性 */
  props: ShellProps
  /** 订阅 shell 推送事件（theme 等） */
  on(type: string, cb: (msg: ShellMessage) => void): void
}

// app 来源推断：/apps/<type>/ → app/<type>（独立 vite dev 降级 app/dev）
function appSource(): string {
  const m = location.pathname.match(/^\/apps\/([^/]+)/)
  return m ? `app/${m[1]}` : 'app'
}

const LEVELS: Record<string, string> = { DEBUG: 'debug', INFO: 'info', WARN: 'warn', ERROR: 'error' }

/**
 * shellDiag 把子应用侧诊断事件写进宿主 Console 总线（POST client-log）。
 * level：DEBUG|INFO|WARN|ERROR。通道失败静默（不打日志的日志不能拖垮功能）。
 */
export function shellDiag(level: string, msg: string): void {
  const line = String(msg).slice(0, 2000)
  try {
    // 控制台同步镜像：即使宿主 Console 不可用（独立 dev），DevTools 也能看到
    const mirror = (console as unknown as Record<string, (s: string) => void>)[LEVELS[level] ?? 'info']
    mirror?.call(console, `[shell] ${line}`)
    fetch('/api/console/client-log', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ level, source: appSource(), msg: line }),
      keepalive: true,
    }).catch(() => {})
  } catch {
    /* ignore */
  }
}

/**
 * connectShell 等待 shell 的 init 握手，resolve 后即可读 props、订阅事件。
 * 独立浏览器里直接打开（无 shell 父窗口）时，2 秒超时降级为空 props——
 * 子应用开发期可以单独 vite dev 调试。
 * 在 iframe 里时降级延长到 15s：大 JS 子应用的 init 可能迟到，
 * 且迟到后仍会补发 ready（壳侧每秒重发 init 自愈）。
 */
export function connectShell(timeoutMs?: number): Promise<ShellConnection> {
  const inIframe = window.parent !== window
  const timeout = timeoutMs ?? (inIframe ? 15000 : 2000)
  return new Promise((resolve) => {
    let settled = false
    let initCount = 0
    const t0 = performance.now()
    const handlers = new Map<string, ((m: ShellMessage) => void)[]>()

    const on = (type: string, cb: (m: ShellMessage) => void) => {
      if (!handlers.has(type)) handlers.set(type, [])
      handlers.get(type)!.push(cb)
    }

    const finish = (props: ShellProps) => {
      if (settled) return
      settled = true
      resolve({ props, on })
    }

    window.addEventListener('message', (e: MessageEvent) => {
      const m = e.data as ShellMessage
      if (!m || m.sys !== 'shell') return
      if (m.type === 'init') {
        initCount++
        // 收到握手必须回 ready（AppFrame 在等这一帧判定就绪）；
        // 即便 2s 降级已提前 resolve，迟到的 init 也照样补发 ready 让 shell 恢复
        try {
          window.parent.postMessage({ v: 1, sys: 'app', type: 'ready', stage: 'ready' }, '*')
        } catch (err) {
          shellDiag('ERROR', `ready 回发失败: ${err}`)
        }
        shellDiag('INFO', `收到 init ×${initCount} → 已回 ready（${Math.round(performance.now() - t0)}ms）`)
        finish((m.props as ShellProps) ?? {})
      } else if (handlers.has(m.type)) {
        for (const cb of handlers.get(m.type)!) {
          try {
            cb(m)
          } catch (err) {
            shellDiag('ERROR', `事件处理器 ${m.type} 抛异常: ${err}`)
          }
        }
      }
    })

    if (window.parent !== window) {
      try {
        window.parent.postMessage({ v: 1, sys: 'app', type: 'hello' }, '*')
        shellDiag('INFO', 'connectShell：hello 已发，等待 init')
      } catch (err) {
        shellDiag('ERROR', `hello 发送失败: ${err}`)
      }
    }
    // ⚠ 必须用计算后的 timeout（回环/同源 15s、独立 2s）。
    // 曾因误用未传参的 timeoutMs（undefined → 0ms 立即降级）导致
    // init 到达前就以空 props 兑现——props 永远显示空。
    setTimeout(() => {
      if (!settled) {
        shellDiag('WARN', `connectShell 超时（${timeout}ms 未收到 init）——以空 props 降级${inIframe ? '；迟到的 init 仍会补发 ready' : '（独立开发模式）'}`)
      }
      finish({})
    }, timeout)
  })
}
