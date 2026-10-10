<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { clog } from './clog'

// AppFrame：iframe 承载三件套——保活由外层 AppHost 的 v-show 负责，
// 这里管：就绪握手（load → init → ready）、15s 超时错误态、重试（换 key 强制重挂）。
// 状态机：connecting → ready | error(超时) | missing(前端未提供)
// 关键顺序：先探测（404 = 前端未交付，直接 missing，不创建 iframe），
// 探测通过才赋 src——避免把 404 错误页装进 iframe 触发无意义的 load/定时器。
// 协议 v1（与 @roomillo/shell-client 对应）：
//   shell → app: {v, sys:'shell', type:'init', props}
//   app → shell: {v, sys:'app', type:'ready'}（另有 hello 通知帧）
// ⚠ 握手三处曾经静默/串台（2026-10-10 修，非必现"插件加载不出来"根因）：
//   ① init 重发曾用 document.querySelector('iframe')——AppHost 保活多 app 时
//      拿到 DOM 第一个 iframe，第二个 app 永远收不到 init（现用自身 frameEl）；
//   ② ready 曾不校验 e.source——任何 app 的 ready 都会把所有等待中的
//      AppFrame 误标就绪（现校验 contentWindow，错配打 ERROR 进 Console）；
//   ③ 15s 超时定时器只 clearTimeout 从未 setTimeout——超时兜底失效，
//      失败时永远停在"正在加载…"（现已恢复）。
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
let initCount = 0
let startedAt = 0

const url = computed(() => `/apps/${props.app.type}/?k=${retryKey.value}`)
const log = (level, msg) => clog(level, msg, `frame/${props.app.type}`)

const initMsg = () => ({
  v: 1, sys: 'shell', type: 'init',
  props: { theme: props.theme, identity: props.identity }
})

async function probeAndLoad() {
  state.value = 'connecting'
  src.value = ''
  clearTimeout(timer)
  clearInterval(initTimer)
  initCount = 0
  startedAt = performance.now()
  try {
    const res = await fetch(url.value)
    if (res.status === 404) {
      state.value = 'missing' // 插件前端尚未交付
      log('WARN', `probe 404：前端未交付 ${url.value}`)
      return
    }
  } catch (e) {
    // 不再静默：探测失败（网络/会话）原样进 Console，超时兜底仍生效
    log('WARN', `probe 失败（交给超时兜底）: ${e}`)
  }
  src.value = url.value // 通过探测，装 iframe
  log('INFO', `开始加载 ${url.value}`)

  // init 重发循环**立即启动**——绝不依赖 iframe 的 @load 事件
  // （实测：src 同步赋值 + 本地缓存秒加载的时序下 @load 会丢失，init 永远发不出）。
  // 子应用 connectShell 就位后收到 init 即回 ready，此处停止；250ms 自愈 + 15s 超时兜底。
  initTimer = setInterval(() => {
    if (state.value === 'ready') {
      clearInterval(initTimer)
      return
    }
    // 只发给自己的 iframe——保活模式下页面上有多个 app 的 iframe
    const w = frameEl.value?.contentWindow
    if (!w) return // iframe 尚未挂载，下个周期再试
    initCount++
    if (initCount === 1) log('INFO', '发送 init（首次）')
    else log('DEBUG', `重发 init ×${initCount}`)
    w.postMessage(initMsg(), '*')
  }, 250)

  // 15s 超时兜底（曾经丢失——失败时永远"正在加载"）
  timer = setTimeout(() => {
    if (state.value !== 'ready') {
      state.value = 'error'
      log('ERROR', `握手超时：${Math.round(performance.now() - startedAt)}ms 内未收到本 app 的 ready（init 已发 ${initCount} 次）`)
    }
  }, 15000)
}
function onMessage(e) {
  const m = e.data
  if (!m || m.sys !== 'app') return
  // 来源校验：只认自己 iframe 的帧。AppHost 保活多 app 时，别的 app 的
  // ready 若不挡住会把本帧误标就绪（非必现加载不出来的根因之一）。
  if (e.source !== frameEl.value?.contentWindow) {
    log('ERROR', `收到非本 app iframe 的帧 type=${m.type}——已忽略（握手串台防护）`)
    return
  }
  if (m.type === 'hello') {
    log('INFO', '收到 hello（app 脚本已就位）')
    return
  }
  if (m.type === 'ready') {
    if (state.value !== 'ready') {
      log('INFO', `收到 ready（耗时 ${Math.round(performance.now() - startedAt)}ms，init 发送 ${initCount} 次）`)
    }
    state.value = 'ready'
    clearTimeout(timer)
    clearInterval(initTimer)
  }
}
function retry() {
  log('INFO', '用户点击重试')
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
