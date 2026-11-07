<script setup>
// ConsoleView（P4a 基础版，PLUGIN-CONSOLE-DESIGN §4）——单一日志流 + 过滤器。
// 日志流走 WebSocket（2026-10-10 由 SSE 迁移，用户定调：流式通道统一 WS 家族）：
// 首帧 {"op":"subscribe","level","sources","lastEventId"} → 服务端从 ring 补齐再转实时。
// desktop：WebView→assetserver 不支持 upgrade——ws-config 下发 httpBase+ticket，
// WS 直连回环（与 gate 数据面同型）；server 形态同源 cookie。
// 断线手动重连（EventSource 自动的互斥物），带 lastEventId 增量补齐。
import { onMounted, onUnmounted, ref, watch, nextTick } from 'vue'

const entries = ref([])
const sources = ref([])
const source = ref('') // '' = 全部
const level = ref('INFO')
const onlyErr = ref(false)
const follow = ref(true)
const status = ref('connecting')
const listEl = ref(null)
const MAX = 2000

let ws = null
let reconnectTimer = null
let lastSeq = 0 // 最后收到的 entry seq——重连时增量补齐
// desktop 直连参数（ws-config 下发；server 形态为空走同源）
const direct = ref({ base: '', ticket: '' })

async function loadDirect() {
  try {
    const r = await fetch('/api/ws-config?scope=host:console')
    if (!r.ok) return
    const cfg = await r.json()
    if (cfg.httpBase && cfg.ticket) direct.value = { base: cfg.httpBase, ticket: cfg.ticket }
    // ticket 已是 host:console scoped（T4）——query 泄露面收窄到日志流只读
  } catch {
    /* 拉不到就回退同源（server 形态本就走同源） */
  }
}

function openStream(fromSeq = 0) {
  if (ws) { ws.onclose = null; ws.close() }
  clearTimeout(reconnectTimer)
  status.value = 'connecting'
  const auth = direct.value.ticket ? `?ticket=${encodeURIComponent(direct.value.ticket)}` : ''
  // GB-WS：协议感知（https 页面必须 wss；server 形态同源；desktop 用 httpBase 去掉 scheme）
  // 原 server 分支拼出相对路径 "/api/console/ws" —— WebSocket 构造器要求绝对 URL，直接抛 invalid。
  const wsScheme = location.protocol === 'https:' ? 'wss' : 'ws'
  const wsHost = direct.value.base ? direct.value.base.replace(/^wss?:\/\//, '') : location.host
  ws = new WebSocket(`${wsScheme}://${wsHost}/api/console/ws${auth}`)
  ws.onopen = () => {
    ws.send(
      JSON.stringify({
        op: 'subscribe',
        level: level.value,
        sources: source.value ? [source.value] : [],
        lastEventId: fromSeq,
      })
    )
  }
  ws.onclose = () => {
    // 手动重连（EventSource 的自动重连同义务），1s 退避；filter 变更时 openStream 前 ws 置 null
    if (!ws) return
    status.value = 'reconnecting'
    reconnectTimer = setTimeout(() => openStream(lastSeq), 1000)
  }
  ws.onmessage = (ev) => {
    let m
    try {
      m = JSON.parse(ev.data)
    } catch {
      return // 忽略坏帧
    }
    if (m.op === 'entry' && m.e?.seq) {
      if (m.e.seq <= lastSeq && fromSeq > 0) return // 重放去重
      lastSeq = m.e.seq
      if (source.value && m.e.source !== source.value) return
      entries.value.push(m.e)
      if (entries.value.length > MAX) entries.value.splice(0, entries.value.length - MAX)
      status.value = 'live'
    } else if (m.op === 'keep' && ws?.readyState === 1) {
      status.value = 'live'
    }
  }
}

async function loadSources() {
  try {
    const r = await fetch('/api/console/sources')
    if (r.ok) sources.value = (await r.json()).sources ?? []
  } catch {
    /* 来源树失败不阻塞日志流 */
  }
}

function clear() {
  entries.value = []
  lastSeq = 0 // 清屏后重连从头回放
}

// 过滤变更：清空 + 从头回放（与服务端 ring 全量对齐）
watch([source, level], () => {
  entries.value = []
  lastSeq = 0
  openStream(0)
})
watch(onlyErr, () => {})
watch(
  () => entries.value.length,
  async () => {
    if (!follow.value) return
    await nextTick()
    listEl.value?.scrollTo({ top: listEl.value.scrollHeight })
  }
)
function onScroll() {
  const el = listEl.value
  if (!el) return
  follow.value = el.scrollHeight - el.scrollTop - el.clientHeight < 40
}

onMounted(async () => {
  await loadDirect() // 先拿 desktop 直连参数，再建流
  loadSources()
  openStream(0)
})
onUnmounted(() => {
  if (ws) ws.onclose = null // 卸载不触发重连
  ws?.close()
  ws = null
  clearTimeout(reconnectTimer)
})
</script>

<template>
  <div class="console">
    <header>
      <span class="title">Console</span>
      <span class="status" :data-s="status">
        {{ status === 'live' ? '实时' : status === 'connecting' ? '连接中…' : '重连中…' }}
      </span>
      <label class="f">来源
        <select v-model="source">
          <option value="">全部</option>
          <option v-for="s in sources" :key="s" :value="s">{{ s }}</option>
        </select>
      </label>
      <label class="f">级别
        <select v-model="level">
          <option value="DEBUG">DEBUG</option>
          <option value="INFO">INFO</option>
          <option value="WARN">WARN</option>
          <option value="ERROR">ERROR</option>
        </select>
      </label>
      <label class="f chk"><input type="checkbox" v-model="onlyErr" /> 只看错误</label>
      <span class="spacer" />
      <button v-if="!follow" class="ghost" @click="follow = true">↓ 跟随</button>
      <button class="ghost" @click="clear">清屏</button>
    </header>

    <div ref="listEl" class="list" @scroll="onScroll">
      <div v-if="entries.length === 0" class="empty">暂无日志——启动与运行事件将在此出现。</div>
      <div
        v-for="e in entries"
        :key="e.seq"
        v-show="!onlyErr || e.level === 'ERROR'"
        class="line"
        :data-level="e.level"
      >
        <span class="ts">{{ e.ts }}</span>
        <span class="lv">{{ e.level }}</span>
        <span class="src">{{ e.source }}</span>
        <span class="msg">{{ e.msg }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.console {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: var(--bg);
  color: var(--text);
}
header {
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 8px 14px;
  border-bottom: 1px solid var(--border, #2a2c33);
  font-size: 13px;
}
.title {
  font-weight: 700;
}
.status {
  font-size: 12px;
  color: var(--muted, #7a7d88);
}
.status[data-s='live'] {
  color: #58c98b;
}
.f {
  display: flex;
  gap: 4px;
  align-items: center;
  color: var(--muted, #7a7d88);
}
select {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 4px;
  color: inherit;
  padding: 2px 6px;
  font-size: 12px;
}
.chk input {
  accent-color: #5871c9;
}
.spacer {
  flex: 1;
}
.ghost {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 4px;
  color: inherit;
  padding: 3px 10px;
  cursor: pointer;
  font-size: 12px;
}
.list {
  flex: 1;
  overflow-y: auto;
  padding: 8px 14px;
  font: 12px/1.7 ui-monospace, Consolas, monospace;
}
.empty {
  color: var(--muted, #7a7d88);
  padding: 24px 0;
  text-align: center;
}
.line {
  display: flex;
  gap: 10px;
  white-space: pre-wrap;
  word-break: break-all;
}
.ts {
  color: var(--muted, #565964);
  flex: none;
}
.lv {
  flex: none;
  width: 44px;
  color: var(--muted, #7a7d88);
}
.line[data-level='WARN'] .lv {
  color: #e0a83c;
}
.line[data-level='ERROR'] .lv {
  color: #ff8080;
}
.src {
  flex: none;
  color: #7fb0ff;
  min-width: 120px;
}
.msg {
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
