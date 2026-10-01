<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'

// AppFrame：iframe 承载三件套——保活由外层 AppHost 的 v-show 负责，
// 这里管：就绪握手（load → init → ready）、15s 超时错误态、重试（换 key 强制重挂）。
// 状态机：connecting → ready | error(超时) | missing(前端未提供)
// 关键顺序：先探测（404 = 前端未交付，直接 missing，不创建 iframe），
// 探测通过才赋 src——避免把 404 错误页装进 iframe 触发无意义的 load/定时器。
// 协议 v1（与 @roomillo/shell-client 对应）：
//   shell → app: {v, sys:'shell', type:'init', props}
//   app → shell: {v, sys:'app', type:'ready'}
const props = defineProps({
  app: { type: Object, required: true },
  theme: { type: String, default: 'light' },
  identity: { type: String, default: '' }
})

const state = ref('connecting')
const retryKey = ref(0)
const frameEl = ref(null)
const src = ref('') // 探测通过后才赋值
let timer = null
let initTimer = null

const url = computed(() => `/apps/${props.app.type}/?k=${retryKey.value}`)

const initMsg = () => ({
  v: 1, sys: 'shell', type: 'init',
  props: { theme: props.theme, identity: props.identity }
})

async function probeAndLoad() {
  state.value = 'connecting'
  src.value = ''
  clearTimeout(timer)
  clearInterval(initTimer)
  try {
    const res = await fetch(url.value)
    if (res.status === 404) {
      state.value = 'missing' // 插件前端尚未交付
      return
    }
  } catch {
    /* 网络错误交给超时兜底 */
  }
  src.value = url.value // 通过探测，装 iframe

  // init 重发循环**立即启动**——绝不依赖 iframe 的 @load 事件
  // （实测：src 同步赋值 + 本地缓存秒加载的时序下 @load 会丢失，init 永远发不出）。
  // 子应用 connectShell 就位后收到 init 即回 ready，此处停止；250ms 自愈 + 15s 超时兜底。
  initTimer = setInterval(() => {
    if (state.value === 'ready') {
      clearInterval(initTimer)
      return
    }
    const f = document.querySelector('iframe')
    f?.contentWindow?.postMessage(initMsg(), '*')
  }, 250)
}
function onMessage(e) {
  const m = e.data
  if (!m || m.sys !== 'app') return
  ;(window).__msgLog = (window).__msgLog || []
  ;(window).__msgLog.push(JSON.stringify({ type: m.type, from: e.source === window ? 'self-frame' : 'other' }))
  if (m.type === 'ready') {
    state.value = 'ready'
    clearTimeout(timer)
    clearInterval(initTimer)
  }
}
function retry() {
  probeAndLoad()
}

onMounted(() => {
  window.addEventListener('message', onMessage)
  probeAndLoad()
})
onUnmounted(() => {
  window.removeEventListener('message', onMessage)
  clearTimeout(timer)
  clearInterval(initTimer)
})
</script>

<template>
  <div class="frame">
    <div v-if="state !== 'ready'" class="overlay">
      <template v-if="state === 'connecting'">
        <span class="muted">正在加载 {{ app.name }}…</span>
      </template>
      <template v-else-if="state === 'missing'">
        <span class="muted">「{{ app.name }}」的前端尚未提供——插件团队交付后自动出现</span>
      </template>
      <template v-else>
        <span>{{ app.name }} 加载超时（15s 未完成握手）</span>
        <button @click="retry">重试</button>
      </template>
    </div>
    <iframe v-if="src" ref="frameEl" :src="src" class="frame-iframe" />
  </div>
</template>
