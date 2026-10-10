<script setup>
// SystemView（系统视图）：PC 端运行时信息 + 端口 + 反代规则可视化。
// 两种显示形态（用户定调）：简单 = 防火墙式规则表（前缀 → 上游 + 身份等级 + 计数）；
// 硬核 = 从活注册表生成 nginx conf 预览（混合档：API/WS 过宿主、upstream 直连、
// strip-prefix 与宿主语义一致）。数据 = /api/system（结构性信息，观测边界同管理页）。
import { onMounted, onUnmounted, ref, computed } from 'vue'

const host = ref({}) // 运行时元数据
const rules = ref([]) // 反代规则
const desktop = ref(null) // ws-config 的 httpBase（desktop 数据面直连地址；null = server 形态）
const err = ref('')
const mode = ref('simple') // simple | nginx
const copied = ref(false)

async function load() {
  err.value = ''
  try {
    const r = await fetch('/api/system')
    const ct = r.headers.get('content-type') ?? ''
    if (!ct.includes('application/json')) throw new Error('系统端点不可用')
    if (!r.ok) throw new Error(`HTTP ${r.status}`)
    const j = await r.json()
    host.value = j.data?.host ?? {}
    rules.value = j.data?.proxy ?? []
  } catch (e) {
    err.value = String(e)
  }
  try {
    const r = await fetch('/api/ws-config')
    if (r.ok) {
      const cfg = await r.json()
      desktop.value = cfg.httpBase || null
    }
  } catch { /* server 形态无妨 */ }
}

let pollTimer = null
onMounted(() => {
  load()
  pollTimer = setInterval(() => {
    if (document.visibilityState === 'visible') load()
  }, 10000)
})
onUnmounted(() => clearInterval(pollTimer))

// 访问地址：server = 当前页面 origin；desktop = assetserver（Wails 窗口）
const pageAddr = computed(() => (desktop.value ? 'wails.localhost（Wails 窗口）' : location.host))
const dataAddr = computed(() => desktop.value ?? location.host)

function fmtUptime(sec) {
  if (sec >= 86400) return `${Math.floor(sec / 86400)}d ${Math.floor((sec % 86400) / 3600)}h`
  if (sec >= 3600) return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`
  if (sec >= 60) return `${Math.floor(sec / 60)}m ${sec % 60}s`
  return `${sec}s`
}

// 从活注册表生成 nginx conf（混合档，app/doc/DYNAMIC-PLUGINS-PLAN §11 三档之二）。
// 身份头：nginx 直连上游时没有宿主会话——X-Roomillo-Identity 的防伪注入
// 等 file-scoped token（未决项 #1）落地，先留注释占位。
const nginxConf = computed(() => {
  const hostPort = desktop.value ? desktop.value.split(':')[2] ?? '8090' : location.host.split(':')[1] ?? '8090'
  const lines = []
  lines.push(`# roomillo 反向代理配置（由宿主注册表生成 ${new Date().toLocaleString()}）`)
  lines.push(`# 形态：混合档——插件静态/上游直连，API/WS 过宿主；插件增删后重新生成。`)
  lines.push(``)
  lines.push(`upstream roomillo_host {`)
  lines.push(`    server 127.0.0.1:${hostPort};  # 宿主（API / WS / 管理面 / gate 鉴权）`)
  lines.push(`}`)
  lines.push(``)
  lines.push(`server {`)
  lines.push(`    listen 80;`)
  lines.push(``)
  lines.push(`    # ---- 宿主自持面：API / WS / 管理面（必须过宿主鉴权链）----`)
  lines.push(`    location /api/ {`)
  lines.push(`        proxy_pass http://roomillo_host;`)
  lines.push(`        proxy_http_version 1.1;`)
  lines.push(`        proxy_set_header Upgrade $http_upgrade;`)
  lines.push(`        proxy_set_header Connection "upgrade";`)
  lines.push(`        proxy_set_header Host $host;`)
  lines.push(`        proxy_read_timeout 3600s;   # WS/SSE 长连接`)
  lines.push(`    }`)
  lines.push(``)
  if (!rules.value.length) {
    lines.push(`    # （当前无 upstream 插件——manifest-only / F4 插件安装后此处出现直连规则）`)
  }
  for (const r of rules.value) {
    const prefixes = (r.prefixes ?? []).map((p) => `/${p.replace(/^\/+|\/+$/g, '')}`).join(' ')
    lines.push(`    # ---- ${r.name}（${r.type}）→ ${r.upstream} ----`)
    lines.push(`    location /apps/${r.type}/ {`)
    lines.push(`        proxy_pass ${r.upstream}/;   # strip-prefix：去 /apps/${r.type} 前缀（与宿主语义一致）`)
    lines.push(`        proxy_set_header Host $host;`)
    lines.push(`        proxy_set_header X-Forwarded-Prefix /apps/${r.type};`)
    lines.push(`        proxy_set_header X-Roomillo-Identity $http_x_roomillo_identity;  # ⚠ 占位：防伪注入等未决项 #1（file-scoped token）`)
    lines.push(`        # 声明前缀：${prefixes || '（无）'} · 身份等级：${r.identity} · 当前计数 ${r.requests}/${r.errors}`)
    lines.push(`    }`)
  }
  lines.push(`}`)
  return lines.join('\n')
})

async function copyConf() {
  try {
    await navigator.clipboard.writeText(nginxConf.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch { /* 剪贴板权限拒绝静默 */ }
}
</script>

<template>
  <div class="sys">
    <header>
      <h2>系统</h2>
      <span class="muted" v-if="host.version">v{{ host.version }}</span>
      <span class="spacer" />
      <span class="muted mono">{{ mode === 'simple' ? '防火墙视图' : 'nginx 配置' }}</span>
      <button class="tab" :class="{ on: mode === 'simple' }" @click="mode = 'simple'">简单</button>
      <button class="tab" :class="{ on: mode === 'nginx' }" @click="mode = 'nginx'">nginx 配置</button>
    </header>

    <p v-if="err" class="msg err">✕ {{ err }}</p>

    <template v-if="mode === 'simple'">
      <section>
        <h3>运行时</h3>
        <div class="grid">
          <div class="kv"><span class="k">版本</span><span class="v mono">{{ host.version }}</span></div>
          <div class="kv"><span class="k">平台</span><span class="v mono">{{ host.goos }}/{{ host.goarch }}</span></div>
          <div class="kv"><span class="k">CPU</span><span class="v">{{ host.numCPU }} 核</span></div>
          <div class="kv"><span class="k">协程</span><span class="v">{{ host.goroutines }}</span></div>
          <div class="kv"><span class="k">堆内存</span><span class="v">{{ host.heapMB }} MB</span></div>
          <div class="kv"><span class="k">运行时长</span><span class="v">{{ fmtUptime(host.uptimeSec ?? 0) }}</span></div>
        </div>
      </section>

      <section>
        <h3>端口与地址</h3>
        <div class="kv"><span class="k">页面访问</span><span class="v mono">{{ pageAddr }}</span></div>
        <div class="kv"><span class="k">数据面</span><span class="v mono">{{ dataAddr }}<template v-if="desktop">（desktop 直连回环——assetserver 不支持 WS/流式）</template></span></div>
        <div v-for="r in rules" :key="r.type" class="kv">
          <span class="k">:{{ (r.upstream.split(':') ?? [])[2] ?? '?' }}</span>
          <span class="v">{{ r.name }}（{{ r.type }}）上游</span>
        </div>
      </section>

      <section>
        <h3>反代规则 <span class="muted">/apps/&lt;type&gt;/ 前缀分流（upstream 形态插件）</span></h3>
        <div v-for="r in rules" :key="r.type" class="rule">
          <div class="row">
            <span class="st" :class="r.errors ? 'warn' : 'ok'">{{ r.errors ? '●' : '●' }}</span>
            <span class="name">{{ r.name }}</span>
            <span class="mono path">/apps/{{ r.type }}/{{ (r.prefixes ?? []).length ? ' … ' + r.prefixes.join(' /') : '' }}</span>
            <span class="spacer" />
            <span class="mono to">→ {{ r.upstream }}</span>
          </div>
          <div class="sub">
            身份 {{ r.identity }} · 请求 {{ r.requests }} · 错误 {{ r.errors }}
            <span v-if="r.errors" class="warn">（有失败）</span>
          </div>
        </div>
        <div v-if="!rules.length" class="empty">当前无反代规则——manifest-only / F4（混合）形态插件安装后出现</div>
      </section>
    </template>

    <template v-else>
      <section>
        <h3>nginx 配置预览 <span class="muted">从活注册表生成；身份头为占位（未决项 #1）</span></h3>
        <div class="row">
          <span class="spacer" />
          <button @click="copyConf">{{ copied ? '✓ 已复制' : '复制配置' }}</button>
        </div>
        <pre class="conf mono">{{ nginxConf }}</pre>
      </section>
    </template>
  </div>
</template>

<style scoped>
.sys {
  max-width: 860px;
  margin: 0 auto;
  padding: 20px 16px;
  color: var(--text);
}
header {
  display: flex;
  gap: 12px;
  align-items: baseline;
}
h2 { margin: 0; }
h3 { margin: 18px 0 8px; font-size: 14px; }
.muted { color: var(--muted, #7a7d88); font-size: 12px; font-weight: 400; }
.spacer { flex: 1; }
.mono { font-family: ui-monospace, monospace; font-size: 12px; }
.tab {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 4px;
  color: inherit;
  padding: 3px 10px;
  cursor: pointer;
  font-size: 12px;
}
.tab.on { color: #5871c9; border-color: #3a4a6b; }
section { margin-bottom: 6px; }
.grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 2px 24px;
}
.kv {
  display: flex;
  gap: 10px;
  font-size: 13px;
  padding: 2px 0;
}
.kv .k { color: var(--muted, #7a7d88); flex: none; width: 110px; }
.kv .v { word-break: break-all; }
.rule {
  border: 1px solid var(--border, #2a2c33);
  border-radius: 8px;
  padding: 8px 12px;
  margin-bottom: 6px;
  font-size: 13px;
}
.rule .row { display: flex; gap: 10px; align-items: baseline; }
.rule .st { color: #67b07f; font-size: 10px; }
.rule .st.warn { color: #e0a060; }
.rule .name { font-weight: 600; }
.rule .to { color: var(--muted, #7a7d88); }
.rule .sub { color: var(--muted, #7a7d88); font-size: 12px; margin-top: 3px; }
.warn { color: #e0a060; }
.empty { color: var(--muted, #7a7d88); font-size: 13px; font-style: italic; }
.conf {
  background: rgba(127, 127, 127, 0.08);
  border: 1px solid var(--border, #2a2c33);
  border-radius: 8px;
  padding: 12px;
  font-size: 12px;
  line-height: 1.5;
  overflow-x: auto;
  white-space: pre;
}
button {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 4px;
  color: inherit;
  padding: 3px 10px;
  cursor: pointer;
  font-size: 12px;
}
.msg { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.msg.err { background: #3a2222; color: #ff9c9c; }
</style>
