<script setup>
// ui-template 子应用：演示"shell 握手 + 直连 WS 数据面"两条线。
//  1. connectShell()：与 shell 完成握手、读 props（框架无关协议在 @roomillo/shell-client）
//  2. WebSocket：同源直连后端 gate，join type=template 房间，走 echo 往返
import { ref, onMounted } from 'vue'
import { connectShell } from '@roomillo/shell-client'

const identity = ref("")
const shellProps = ref("{}")
const wsState = ref('连接中…')
const input = ref('hello')
const reply = ref('—')
let ws
let reqId = 0

onMounted(async () => {
  const shell = await connectShell()
  shellProps.value = JSON.stringify(shell.props)
  identity.value = shell.props.identity ?? "（未下发）"

  // WS 地址：server 模式用 location.host（cookie 自动携带）；
  // desktop 模式（wails.localhost 下 assetserver 不透传 upgrade）直连回环 + ticket
  let wsURL = `ws://${location.host}/ws`
  try {
    const cfg = await (await fetch('/api/ws-config')).json()
    if (cfg.wsBase) wsURL = `${cfg.wsBase}/ws?ticket=${cfg.ticket}`
  } catch { /* 用默认 */ }
  ws = new WebSocket(wsURL)
  ws.onopen = () => {
    wsState.value = '已连接'
    // gate 协议：首帧选房
    ws.send(
      JSON.stringify({
        v: 1, flags: 1, feature: 'container', op: 'join',
        payload: { room: 'tmpl-1', type: 'template' }
      })
    )
  }
  ws.onclose = () => (wsState.value = '已断开')
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (m.feature === 'container' && m.op === 'join') {
      wsState.value = '已加入房间'
      return
    }
    if (m.feature === 'uitmpl' && m.reqId === reqId && !m.errCode) {
      reply.value = m.payload.msg
    }
  }
})

function sendEcho() {
  if (!ws || ws.readyState !== 1) return
  reqId++
  ws.send(
    JSON.stringify({
      v: 1, flags: 1, feature: 'uitmpl', op: 'echo', reqId,
      payload: { msg: input.value }
    })
  )
}
</script>

<template>
  <h3>模板应用（ui-template）</h3>
  <div class="box">
    <div>shell 握手 props：<code>{{ shellProps }}</code></div>
    <div>gate 状态：{{ wsState }}</div>
    <div>当前用户：<b>{{ identity }}</b></div>
  </div>
  <div class="box">
    <div style="margin-bottom: 8px">数据面 echo（走 gate 信封 → uitmpl 插件）：</div>
    <input v-model="input" @keyup.enter="sendEcho" />
    <button class="go" @click="sendEcho">发送</button>
    <div style="margin-top: 8px">回复：<b>{{ reply }}</b></div>
  </div>
</template>
