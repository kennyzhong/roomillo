<script setup>
// PluginManageView（P4b/c，PLUGIN-CONSOLE-DESIGN §3 精简实现）：
// 来源分组列表 + 安装（zip/manifest-only）+ 卸载/更新（活跃 Room 409 提示）。
// 详情抽屉/拖拽向导/隔离区块等 polish 迭代补齐。
import { onMounted, ref, computed } from 'vue'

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
const expanded = ref('') // 当前展开详情的 type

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

const builtin = computed(() => plugins.value.filter((p) => p.source === 'builtin'))
const dynamic = computed(() => plugins.value.filter((p) => p.source === 'dynamic'))
const quarantined = ref([])

async function refreshQuarantined() {
  // 隔离区块：从 /api/plugins 之外扫不到（服务端 List 不含 invalid）——v1 从列表缺失推断
  quarantined.value = []
}

function statusOf(p) {
  if (p.backend === 'subprocess' && p.rooms?.length) return '🟢'
  if (p.source === 'dynamic') return p.rooms?.length ? '🟢' : '🟡'
  return '⚪'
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

async function toggleDetail(p) {
  err.value = ok.value = ''
  if (expanded.value === p.type) {
    expanded.value = ''
    return
  }
  expanded.value = p.type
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
        <span class="st">{{ statusOf(p) }}</span>
        <input
          v-if="renaming === p.type"
          v-model="renameValue"
          class="name edit"
          @keyup.enter="rename(p)"
          @keyup.esc="renaming = ''"
        />
        <span v-else class="name">{{ p.name }}</span>
        <span
          v-if="p.backend === 'innerdb'"
          class="badge"
          title="已绑定内置数据库（rtdb）——数据内容不在此展示，仅元指标"
        >
          rtdb
        </span>
        <span class="meta">{{ p.type }} · v{{ p.version || '?' }} · {{ p.backend }}</span>
        <span class="meta">{{ p.rooms?.length ? `${p.rooms.length} 个房间运行中` : '空闲' }}</span>
        <span class="spacer" />
        <button v-if="p.has_frontend" @click="open(p)">打开</button>
        <button @click="toggleDetail(p)">详情</button>
        <button
          v-if="renaming !== p.type"
          title="改 manifest 显示名（全局生效）"
          @click="renaming = p.type; renameValue = p.name"
        >
          改名
        </button>
        <button
          v-if="renaming === p.type"
          @click="rename(p)"
        >
          保存
        </button>
        <button v-if="p.backend === 'subprocess'" @click="pickUpdate(p)">更新</button>
        <button class="danger" @click="uninstall(p)">卸载</button>
        <div v-if="expanded === p.type && details[p.type]" class="detail">
          <div class="drow" v-if="details[p.type].processes?.length">
            <span class="dk">进程</span>
            <span v-for="pr in details[p.type].processes" :key="pr.pid" class="dm">
              pid {{ pr.pid }} · 运行 {{ fmtUptime(pr.uptime_sec) }} · 重启 {{ pr.restarts }}
              <span v-if="pr.exited" class="derr">(已退出)</span>
            </span>
          </div>
          <div class="drow" v-if="details[p.type].rooms?.length">
            <span class="dk">房间</span>
            <span v-for="rm in details[p.type].rooms" :key="rm.id" class="dm">
              {{ rm.id }}（{{ rm.members }} 人）
            </span>
          </div>
          <div class="drow" v-if="details[p.type].proxy">
            <span class="dk">反代</span>
            <span class="dm">
              {{ details[p.type].proxy.requests }} 请求 / {{ details[p.type].proxy.errors }} 错误
            </span>
          </div>
          <div class="drow">
            <span class="dk">任务</span>
            <span class="dm">宿主运行中任务 {{ details[p.type].jobs_running }} 个</span>
          </div>
        </div>
      </div>
    </section>

    <section>
      <h3>编译集成 <span class="muted">随主程序发布，不可卸载</span></h3>
      <div v-for="p in builtin" :key="p.type" class="card">
        <span class="st">⚪</span>
        <span class="name">{{ p.name }}</span>
        <span class="meta">{{ p.type }} · {{ p.backend.startsWith('builtin:') ? '进程内' : p.backend }}</span>
        <span class="spacer" />
        <button v-if="p.has_frontend" @click="open(p)">打开</button>
        <button @click="toggleDetail(p)">详情</button>
        <div v-if="expanded === p.type && details[p.type]" class="detail">
          <div class="drow">
            <span class="dk">房间</span>
            <span v-for="rm in details[p.type].rooms" :key="rm.id" class="dm">
              {{ rm.id }}（{{ rm.members }} 人）
            </span>
            <span v-if="!details[p.type].rooms?.length" class="muted">无活跃房间</span>
          </div>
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
  display: flex;
  gap: 10px;
  align-items: center;
  border: 1px solid var(--border, #2a2c33);
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 8px;
  font-size: 13px;
}
.name {
  font-weight: 600;
}
.meta {
  color: var(--muted, #7a7d88);
  font-size: 12px;
}
.st {
  width: 20px;
  text-align: center;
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
.name.edit {
  background: transparent;
  border: 1px solid #5871c9;
  border-radius: 4px;
  color: inherit;
  padding: 2px 6px;
}
.detail {
  border-top: 1px dashed var(--border, #2a2c33);
  margin-top: 8px;
  padding-top: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.drow {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
}
.dk {
  color: var(--muted, #7a7d88);
  flex: none;
  width: 40px;
}
.dm {
  color: inherit;
}
.derr {
  color: #ff8080;
}
.badge {
  background: #26314a;
  color: #9db8e8;
  border-radius: 4px;
  padding: 1px 6px;
  font-size: 11px;
}
.card button.danger {
  color: #ff8080;
  border-color: #803939;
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
