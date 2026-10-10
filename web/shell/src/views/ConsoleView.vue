<script setup>
// ConsoleView（P4a 基础版，PLUGIN-CONSOLE-DESIGN §4）——单一日志流 + 过滤器。
// SSE：/api/console/stream（EventSource 自带重连 + Last-Event-ID 补齐）；
// 慢消费被总线断开 = 通道关闭 = 浏览器自动重连，从 ring 补齐，前端无感。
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

let es = null
// desktop：WebView→assetserver 不支持流式响应（与 WS 同因）——ws-config 下发
// httpBase+ticket 时 EventSource 直连回环（跨源，凭据走 ?ticket=，端点已放 CORS）。
const direct = ref({ base: '', ticket: '' })

async function loadDirect() {
  try {
    const r = await fetch('/api/ws-config')
    if (!r.ok) return
    const cfg = await r.json()
    if (cfg.httpBase && cfg.ticket) direct.value = { base: cfg.httpBase, ticket: cfg.ticket }
  } catch {
    /* 拉不到就回退同源（server 形态本就走同源） */
  }
}

function openStream() {
  if (es) es.close()
  status.value = 'connecting'
  const srcParam = source.value ? `&sources=${encodeURIComponent(source.value)}` : ''
  const auth = direct.value.ticket ? `&ticket=${encodeURIComponent(direct.value.ticket)}` : ''
  es = new EventSource(`${direct.value.base}/api/console/stream?level=${encodeURIComponent(level.value)}${srcParam}${auth}`)
  es.onopen = () => (status.value = 'live')
  es.onerror = () => (status.value = 'reconnecting')
  es.onmessage = (ev) => {
    try {
      const entry = JSON.parse(ev.data)
      if (source.value && entry.source !== source.value) return
      entries.value.push(entry)
      if (entries.value.length > MAX) entries.value.splice(0, entries.value.length - MAX)
      status.value = 'live'
    } catch {
      /* 忽略坏行 */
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
}

watch([source, level], () => {
  entries.value = []
  openStream()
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
  openStream()
})
onUnmounted(() => es?.close())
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
