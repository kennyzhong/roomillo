// sheets 子应用（React + fortune-sheet）——第一个 React 插件，验证框架无关接入。
// 数据面：gate 信封（set_cell 广播 / get_region 初始加载 / cell push 合并）。
// 本地编辑 → diff 快照 → set_cell（LWW：ts=本地毫秒, by=身份）。
import React, { useEffect, useRef, useState } from 'react'
import { Workbook } from '@fortune-sheet/react'
import '@fortune-sheet/react/dist/index.css'
import { connectShell } from '@roomillo/shell-client'

const BOOK = 'b1'

function key(sheet, r, c) {
  return `${sheet}:${r}:${c}`
}

export default function App() {
  const [status, setStatus] = useState('连接中…')
  // 数据格式对齐官方 storybook（stories/data/empty.ts）：
  // { name, status: 1, celldata: [...] }——celldata 是 luckysheet 血统的
  // [{r,c,v}] 数组格式。行列长度由 fortune-sheet 默认值处理。
  const [data, setData] = useState([{
    name: 'Sheet1',
    status: 1,
    celldata: [{ r: 0, c: 0, v: null }],
  }])
  const dataRef = useRef(data)
  const wsRef = useRef(null)
  const reqId = useRef(0)
  const identityRef = useRef('')
  const pending = useRef(false) // 收到远端推送合并时不回写（防回环）

  useEffect(() => {
    let ws
    let closed = false

    async function boot() {
      const shell = await connectShell()
      identityRef.current = shell.props.identity || 'anon'

      // WS 地址自适配（server=cookie / desktop=回环+ticket），与模板同款
      let wsURL = `ws://${location.host}/ws`
      try {
        const cfg = await (await fetch('/api/ws-config')).json()
        if (cfg.wsBase) wsURL = `${cfg.wsBase}/ws?ticket=${cfg.ticket}`
      } catch { /* 默认 */ }

      ws = new WebSocket(wsURL)
      wsRef.current = ws
      ws.onopen = () => {
        setStatus('已连接')
        ws.send(JSON.stringify({
          v: 1, flags: 1, feature: 'container', op: 'join',
          payload: { room: 'sheets-1', type: 'sheets' }
        }))
      }
      ws.onclose = () => setStatus('已断开')
      ws.onerror = () => setStatus('连接失败')

      ws.onmessage = (e) => {
        const m = JSON.parse(e.data)
        if (m.feature === 'container' && m.op === 'join') {
          setStatus('已加入房间')
          // 初始加载：拉全区域
          reqId.current++
          ws.send(JSON.stringify({
            v: 1, flags: 1, feature: 'sheets', op: 'get_region', reqId: reqId.current,
            payload: { book: BOOK, sheet: 0, r0: 0, c0: 0, r1: 200, c1: 50 }
          }))
          return
        }
        if (m.feature !== 'sheets' || m.errCode) return

        if (m.op === 'cell') {
          applyRemote(m.payload)
        } else if (m.op === 'get_region' && m.reqId === reqId.current) {
          applyRemote(m.payload.cells, /*fromLoad=*/true)
        }
      }
    }

    function applyRemote(cells, fromLoad = false) {
      if (pending.current && !fromLoad) return // 本地未决变更期间忽略远端（PoC 简化）
      setData((prev) => {
        const sheet = { ...prev[0], cells: { ...prev[0].cells } }
        for (const [k, c] of Object.entries(cells || {})) {
          const [, r, col] = k.split(':')
          sheet.cells[`${r}:${col}`] = { v: c.v }
        }
        const next = [sheet]
        dataRef.current = next
        return next
      })
    }

    boot()
    return () => { closed = true; ws?.close() }
  }, [])

  // 本地编辑 → 与上一快照 diff → 逐格 set_cell
  function onChange(newData) {
    const prevCells = dataRef.current[0]?.cells || {}
    const nextCells = newData[0]?.cells || {}
    const changed = []
    for (const [k, cell] of Object.entries(nextCells)) {
      const prevV = prevCells[k]?.v ?? ''
      const nextV = cell?.v ?? ''
      if (prevV !== nextV) changed.push([k, nextV])
    }
    const sheet = { ...newData[0], cells: { ...nextCells } }
    const next = [sheet]
    dataRef.current = next
    setData(next)

    if (!changed.length) return
    const ts = Date.now()
    for (const [k, v] of changed) {
      const [r, c] = k.split(':')
      wsRef.current?.send(JSON.stringify({
        v: 1, flags: 1, feature: 'sheets', op: 'set_cell',
        payload: { book: BOOK, key: key(0, Number(r), Number(c)), v, ts, by: identityRef.current }
      }))
    }
  }

  return (
    <div style={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
      <div style={{ padding: '6px 12px', color: '#78716c', fontSize: 13 }}>
        表格（React + fortune-sheet）· gate：{status} · 身份：{identityRef.current || '…'}
      </div>
      <div style={{ flex: 1, minHeight: 0 }}>
        <Workbook data={data} onChange={onChange} />
      </div>
    </div>
  )
}
