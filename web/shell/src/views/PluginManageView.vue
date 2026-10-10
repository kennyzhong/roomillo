<script setup>
// PluginManageView（P4b/c，PLUGIN-CONSOLE-DESIGN §3）：
// 行内只留 名字+状态+操作 + 进程指标行（pid/内存/CPU/运行时长/端口，列表端点直读）；
// 元数据**外置到手风琴详情**（同时只开一个——用户定调）。
// 来源分组 + 安装（zip/manifest-only）+ 卸载/更新（活跃 Room 409 提示）+ 降级态。
import { onMounted, onUnmounted, ref, computed } from 'vue'

const plugins = ref([])
const hostJobsRunning = ref(0)
const err = ref('')
const ok = ref('')
const installing = ref(false)
const fileInput = ref(null)
const updateTarget = ref('') // 正在更新的 type
const updateFile = ref(null)
const renaming = ref('') // 正在改名的 type
const renameValue = ref('')
const details = ref({}) // type → 详情（按需拉取）
const expanded = ref('') // 当前展开详情的 type（手风琴：同时只开一个）

const disabled = ref(false) // 管理面未注册（端点返回 HTML = 当前部署未启用）

async function load() {
  err.value = ''
  try {
    // 宿主任务计数（元指标：只报数量，不含任务内容）
    try {
      const jr = await fetch('/api/jobs')
      if (jr.ok) {
        const js = (await jr.json()).data ?? []
        hostJobsRunning.value = js.filter((j) => j.status === 'running').length
      }
    } catch { /* 任务面未启用不影响列表 */ }
    const r = await fetch('/api/plugins')
    const ct = r.headers.get('content-type') ?? ''
    if (!ct.includes('application/json')) {
      // 端点不存在（HTML 兜底）= 当前部署没有管理面
      disabled.value = true
      return
    }
    if (!r.ok) throw new Error(`HTTP ${r.status}`)
    plugins.value = (await r.json()).data ?? []
    disabled.value = false
  } catch (e) {
    err.value = String(e)
  }
}
onMounted(load)

// 指标轮询（10s）：内存/CPU 是时变值，页面可见时轻量刷新（列表 + 任务计数）。
let pollTimer = null
onMounted(() => {
  pollTimer = setInterval(() => {
    if (document.visibilityState === 'visible' && !disabled.value) load()
  }, 10000)
})
onUnmounted(() => clearInterval(pollTimer))

const builtin = computed(() => plugins.value.filter((p) => p.source === 'builtin'))
const dynamic = computed(() => plugins.value.filter((p) => p.source === 'dynamic'))

function statusOf(p) {
  const alive = (p.procs ?? []).some((pr) => !pr.exited)
  if (p.backend === 'subprocess') return alive ? '🟢' : p.rooms?.length ? '🟡' : '⚪'
  if (p.source === 'dynamic') return p.rooms?.length || alive ? '🟢' : '🟡'
  return '⚪'
}

// CPU 显示：<10s 保留两位小数（刚拉起的进程 0.0s 会显得像死的），其余一位
function fmtCpu(s) {
  return (s < 10 ? s.toFixed(2) : s.toFixed(1)) + 's'
}

// 进程内存显示口径：私有提交字节（接近任务管理器默认内存列）；非 Windows 无私有值时退回工作集。
function memOf(pr) {
  return fmtBytes(pr.private_bytes || pr.working_set_bytes)
}

async function install(ev) {
  err.value = ok.value = ''
  installing.value = true
  try {
    const fd = new FormData()
    fd.append('file', ev.target.files[0])
    const r = await fetch('/api/plugins/install', { method: 'POST', body: fd })
    const j = await r.json()
    if (!r.ok) throw new Error(j.error?.message ?? `HTTP ${r.status}`)
    ok.value = `已安装 ${j.data.display_name}（${j.data.type}），入口已出现`
    await load()
  } catch (e) {
    err.value = String(e.message ?? e)
  } finally {
    installing.value = false
    ev.target.value = ''
  }
}

async function rename(p) {
  err.value = ok.value = ''
  try {
    const r = await fetch(`/api/plugins/${p.type}/rename`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ name: renameValue.value.trim() }),
    })
    const j = await r.json()
    if (!r.ok) throw new Error(j.error?.message ?? `HTTP ${r.status}`)
    ok.value = `已改名 ${p.type} → ${j.data.name}`
    renaming.value = ''
    await load()
  } catch (e) {
    err.value = String(e.message ?? e)
  }
}

// 手风琴：同一时间只展开一个插件的详情（打开已展开的 = 关闭）
async function toggleDetail(p) {
  err.value = ok.value = ''
  if (expanded.value === p.type) {
    expanded.value = ''
    return
  }
  expanded.value = p.type
  if (!details.value[p.type]) {
    try {
      const r = await fetch(`/api/plugins/${p.type}`)
      const ct = r.headers.get('content-type') ?? ''
      if (!ct.includes('application/json')) throw new Error('详情端点不可用')
      if (!r.ok) throw new Error(`HTTP ${r.status}`)
      details.value[p.type] = (await r.json()).data ?? {}
    } catch (e) {
      err.value = String(e)
    }
  }
}

function fmtBytes(b) {
  if (!b) return '—'
  if (b >= 1048576) return (b / 1048576).toFixed(1) + ' MB'
  if (b >= 1024) return (b / 1024).toFixed(1) + ' KB'
  return b + ' B'
}

function fmtUptime(sec) {
  if (sec >= 3600) return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`
  if (sec >= 60) return `${Math.floor(sec / 60)}m ${sec % 60}s`
  return `${sec}s`
}

async function uninstall(p) {
  err.value = ok.value = ''
  if (!confirm(`卸载 ${p.display_name || p.name}（${p.type}）？`)) return
  try {
    const r = await fetch(`/api/plugins/${p.type}/uninstall`, { method: 'POST' })
    const j = await r.json()
    if (!r.ok) throw new Error(j.error?.message ?? `HTTP ${r.status}`)
    ok.value = `已卸载 ${p.type}`
    await load()
  } catch (e) {
    err.value = String(e.message ?? e)
  }
}

function pickUpdate(p) {
  updateTarget.value = p.type
  updateFile.value?.click()
}

async function doUpdate(ev) {
  err.value = ok.value = ''
  try {
    const fd = new FormData()
    fd.append('file', ev.target.files[0])
    const r = await fetch(`/api/plugins/${updateTarget.value}/update`, { method: 'POST', body: fd })
    const j = await r.json()
    if (!r.ok) throw new Error(j.error?.message ?? `HTTP ${r.status}`)
    ok.value = `已更新 ${updateTarget.value} → v${j.data.version}`
    await load()
  } catch (e) {
    err.value = String(e.message ?? e)
  } finally {
    updateTarget.value = ''
    ev.target.value = ''
  }
}

function open(p) {
  if (p.has_frontend) window.open(`/apps/${p.type}/`, '_blank')
}
</script>

<template>
  <div class="mgmt">
    <header>
      <h2>插件管理</h2>
      <span class="muted">{{ builtin.length }} 内置 · {{ dynamic.length }} 动态</span>
      <span v-if="hostJobsRunning" class="badge" title="宿主运行中任务数">⏳ {{ hostJobsRunning }} 任务运行中</span>
      <span class="spacer" />
      <label class="btn" :class="{ busy: installing }">
        {{ installing ? '安装中…' : '⊕ 安装插件（zip）' }}
        <input type="file" accept=".zip" hidden @change="install" />
      </label>
      <input ref="fileInput" type="file" accept=".zip" hidden @change="doUpdate" />
    </header>

    <p v-if="err" class="msg err">✕ {{ err }}</p>
    <p v-if="ok" class="msg ok">✓ {{ ok }}</p>
    <div v-if="disabled" class="msg note">
      当前部署未注册插件管理面（/api/plugins 不存在）——检查宿主是否配置了
      DynamicDir / EnableDynamicInstall。
    </div>

    <section v-if="dynamic.length">
      <h3>动态安装</h3>
      <div v-for="p in dynamic" :key="p.type" class="card">
        <div class="row">
          <span class="st">{{ statusOf(p) }}</span>
          <input
            v-if="renaming === p.type"
            v-model="renameValue"
            class="name edit"
            @keyup.enter="rename(p)"
            @keyup.esc="renaming = ''"
          />
          <span v-else class="name">{{ p.name }}</span>
          <span class="meta">v{{ p.version || '?' }}</span>
          <span v-if="p.backend === 'innerdb'" class="badge" title="已绑定内置数据库（rtdb）——数据内容不在此展示，仅元指标">rtdb</span>
          <span class="spacer" />
          <button v-if="p.has_frontend" @click="open(p)">打开</button>
          <button class="acc" @click="toggleDetail(p)">{{ expanded === p.type ? '收起 ▴' : '详情 ▾' }}</button>
          <button
            v-if="renaming !== p.type"
            title="改 manifest 显示名（全局生效）"
            @click="renaming = p.type; renameValue = p.name"
          >
            改名
          </button>
          <button v-if="p.backend === 'subprocess'" @click="pickUpdate(p)">更新</button>
          <button class="danger" @click="uninstall(p)">卸载</button>
        </div>

        <!-- 行内进程指标（列表端点直读，免展开）：每存活实例一行 -->
        <div v-for="pr in p.procs ?? []" :key="pr.pid" class="proc" :class="{ dead: pr.exited }">
          <span class="mono">pid {{ pr.pid }}</span>
          <span :title="`工作集 ${fmtBytes(pr.working_set_bytes)} · 私有提交 ${fmtBytes(pr.private_bytes)}`">
            内存 {{ memOf(pr) }}
          </span>
          <span title="CPU 累计时间（kernel+user）">CPU {{ fmtCpu(pr.cpu_sec) }}</span>
          <span>运行 {{ fmtUptime(pr.uptime_sec) }}</span>
          <span v-if="p.port">端口 {{ p.port }}</span>
          <span v-if="pr.restarts" class="warn">重启 {{ pr.restarts }} 次</span>
          <span v-if="pr.exited" class="warn">已退出</span>
        </div>
        <div v-if="!(p.procs ?? []).length && p.backend === 'subprocess'" class="proc idle">
          无存活进程（打开应用后按 Room 拉起）
        </div>

        <!-- 手风琴详情（元数据外置：一行塞不下的都在这里） -->
        <div v-if="expanded === p.type && details[p.type]" class="detail">
          <div class="sect">身份与部署</div>
          <div class="kv"><span class="k">type</span><span class="v">{{ p.type }}</span></div>
          <div class="kv"><span class="k">显示名</span><span class="v">{{ p.name }}</span></div>
          <div class="kv"><span class="k">版本</span><span class="v">{{ p.version }}</span></div>
          <div class="kv"><span class="k">形态</span><span class="v">{{ p.backend }}</span></div>
          <div class="kv"><span class="k">来源</span><span class="v">{{ p.source }}</span></div>
          <div class="kv" v-if="p.installed_at"><span class="k">安装于</span><span class="v">{{ p.installed_at }}</span></div>
          <div class="kv" v-if="p.upstream"><span class="k">反代目标</span><span class="v">{{ p.upstream }}</span></div>

          <div class="sect">进程（每 Room 一实例）</div>
          <div v-for="pr in details[p.type]?.processes ?? []" :key="pr.pid" class="kv">
            <span class="k">pid {{ pr.pid }}</span>
            <span class="v" :title="`工作集 ${fmtBytes(pr.working_set_bytes)} · 私有提交 ${fmtBytes(pr.private_bytes)}`">运行 {{ fmtUptime(pr.uptime_sec) }} · 重启 {{ pr.restarts }} · 内存 {{ memOf(pr) }} · CPU {{ fmtCpu(pr.cpu_sec) }}<template v-if="pr.exited"> · 已退出</template></span>
          </div>
          <div v-if="!(details[p.type]?.processes ?? []).length" class="kv muted">无存活实例（打开应用后按 Room 拉起）</div>

          <div class="sect">房间</div>
          <div v-for="rm in details[p.type]?.rooms ?? []" :key="rm.id" class="kv">
            <span class="k">{{ rm.id }}</span><span class="v">{{ rm.members }} 人在线<template v-if="(rm.names ?? []).length"> · {{ rm.names.join('、') }}</template></span>
          </div>
          <div v-if="!(details[p.type]?.rooms ?? []).length" class="kv muted">无活跃房间</div>

          <div class="sect">任务</div>
          <div class="kv"><span class="k">宿主运行中</span><span class="v">{{ details[p.type].jobs_running }} 个</span></div>
        </div>
      </div>
    </section>

    <section v-if="builtin.length">
      <h3>编译集成 <span class="muted">随主程序发布，不可卸载</span></h3>
      <div v-for="p in builtin" :key="p.type" class="card">
        <div class="row">
          <span class="st">{{ statusOf(p) }}</span>
          <span class="name">{{ p.name }}</span>
          <span class="meta">{{ p.type }} · {{ p.backend.startsWith('builtin:') ? '进程内' : p.backend }}</span>
          <span class="spacer" />
          <button v-if="p.has_frontend" @click="open(p)">打开</button>
          <button class="acc" @click="toggleDetail(p)">{{ expanded === p.type ? '收起 ▴' : '详情 ▾' }}</button>
        </div>
        <div v-for="pr in p.procs ?? []" :key="pr.pid" class="proc" :class="{ dead: pr.exited }">
          <span class="mono">pid {{ pr.pid }}</span>
          <span>内存 {{ memOf(pr) }}</span>
          <span>CPU {{ fmtCpu(pr.cpu_sec) }}</span>
          <span>运行 {{ fmtUptime(pr.uptime_sec) }}</span>
          <span v-if="p.port">端口 {{ p.port }}</span>
          <span v-if="pr.exited" class="warn">已退出</span>
        </div>
        <div v-if="expanded === p.type && details[p.type]" class="detail">
          <div class="sect">身份与部署</div>
          <div class="kv"><span class="k">type</span><span class="v">{{ p.type }}</span></div>
          <div class="kv"><span class="k">显示名</span><span class="v">{{ p.name }}</span></div>
          <div class="kv"><span class="k">形态</span><span class="v">{{ p.backend }}</span></div>
          <div class="kv"><span class="k">来源</span><span class="v">编译集成（随主程序）</span></div>

          <div class="sect">房间</div>
          <div v-for="rm in details[p.type]?.rooms ?? []" :key="rm.id" class="kv">
            <span class="k">{{ rm.id }}</span><span class="v">{{ rm.members }} 人在线<template v-if="(rm.names ?? []).length"> · {{ rm.names.join('、') }}</template></span>
          </div>
          <div v-if="!(details[p.type]?.rooms ?? []).length" class="kv muted">无活跃房间</div>

          <div class="sect">任务</div>
          <div class="kv"><span class="k">宿主运行中</span><span class="v">{{ details[p.type].jobs_running }} 个</span></div>
        </div>
      </div>
    </section>
    <input ref="updateFile" type="file" accept=".zip" hidden @change="doUpdate" />
  </div>
</template>

<style scoped>
.mgmt {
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
h2 {
  margin: 0;
}
h3 {
  margin: 18px 0 8px;
  font-size: 14px;
}
.muted {
  color: var(--muted, #7a7d88);
  font-size: 12px;
  font-weight: 400;
}
.spacer {
  flex: 1;
}
.btn {
  background: #3355aa;
  color: #fff;
  border-radius: 6px;
  padding: 6px 14px;
  cursor: pointer;
  font-size: 13px;
}
.btn.busy {
  opacity: 0.5;
}
.card {
  border: 1px solid var(--border, #2a2c33);
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 8px;
  font-size: 13px;
}
.row {
  display: flex;
  gap: 10px;
  align-items: center;
}
.name {
  font-weight: 600;
}
.name.edit {
  background: transparent;
  border: 1px solid #5871c9;
  border-radius: 4px;
  color: inherit;
  padding: 2px 6px;
}
.meta {
  color: var(--muted, #7a7d88);
  font-size: 12px;
}
.st {
  width: 20px;
  text-align: center;
}
.proc {
  display: flex;
  gap: 14px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--muted, #9aa0ae);
  margin: 6px 0 0 30px;
  padding: 3px 10px;
  background: rgba(255, 255, 255, 0.03);
  border-radius: 4px;
  width: fit-content;
}
.proc .mono {
  font-family: ui-monospace, monospace;
}
.proc .warn {
  color: #e0a060;
}
.proc.dead {
  color: #d08080;
}
.proc.idle {
  font-style: italic;
}
.badge {
  background: #26314a;
  color: #9db8e8;
  border-radius: 4px;
  padding: 1px 6px;
  font-size: 11px;
}
.card button {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 4px;
  color: inherit;
  padding: 3px 10px;
  cursor: pointer;
  font-size: 12px;
}
.card button.danger {
  color: #ff8080;
  border-color: #803939;
}
.card button.acc {
  color: #5871c9;
  border-color: #3a4a6b;
}
.detail {
  border-top: 1px dashed var(--border, #2a2c33);
  margin-top: 10px;
  padding-top: 8px;
}
.sect {
  color: var(--muted, #7a7d88);
  font-size: 11px;
  letter-spacing: 1px;
  margin: 8px 0 2px;
}
.kv {
  display: flex;
  gap: 10px;
  font-size: 12px;
  padding: 1px 0;
}
.kv .k {
  color: var(--muted, #7a7d88);
  flex: none;
  width: 110px;
}
.kv .v {
  word-break: break-all;
}
.msg {
  padding: 8px 12px;
  border-radius: 6px;
  font-size: 13px;
}
.msg.err {
  background: #3a2222;
  color: #ff9c9c;
}
.msg.ok {
  background: #1f3326;
  color: #7fd6a0;
}
.msg.note {
  background: #2a2c33;
  color: #b9bcc7;
}
</style>
