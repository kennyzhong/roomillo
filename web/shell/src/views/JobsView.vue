<script setup>
// JobsView（C3 任务中心 v1）——宿主任务列表：进度/取消/失败原因 + 演示任务。
// 数据源 /api/jobs（轮询 1s）；JobsWorkers=0 时显示未启用说明。
import { onMounted, onUnmounted, ref } from 'vue'

const jobs = ref([])
const status = ref('')
const timer = ref(null)

async function load() {
  try {
    const r = await fetch('/api/jobs')
    if (r.status === 404) {
      status.value = 'disabled'
      return
    }
    if (!r.ok) return
    jobs.value = (await r.json()).data ?? []
  } catch {
    /* 轮询失败静默重试 */
  }
}

async function cancel(id) {
  try {
    await fetch(`/api/jobs/${id}/cancel`, { method: 'POST' })
    await load()
  } catch {
    /* ignore */
  }
}

async function startDemo() {
  try {
    await fetch('/api/jobs/demo', { method: 'POST' })
    await load()
  } catch {
    /* ignore */
  }
}

onMounted(() => {
  load()
  timer.value = setInterval(load, 1000)
})
onUnmounted(() => clearInterval(timer.value))

function fmt(j) {
  const icon = { running: '🟡', done: '🟢', failed: '🔴', canceled: '⚪' }[j.status] ?? '⚪'
  const prog = j.status === 'running' ? ` ${j.progress}%` : ''
  const msg = j.progress_msg ? ` · ${j.progress_msg}` : ''
  const err = j.err ? ` · ${j.err}` : ''
  return `${icon} ${j.kind}${prog}${msg}${err} · ${j.owner}`
}
</script>

<template>
  <div class="jobs">
    <header>
      <h2>任务中心</h2>
      <span class="muted">宿主后台任务（demo 为演示计数任务）</span>
      <span class="spacer" />
      <button @click="startDemo">▶ 发起演示任务</button>
    </header>

    <div class="list">
      <div v-if="jobs.length === 0" class="empty">暂无任务——点右上角发起一个演示任务。</div>
      <div v-for="j in jobs" :key="j.id" class="card">
        <div class="row">
          <span class="kind">{{ j.kind }}</span>
          <span class="id">{{ j.id.slice(0, 8) }}</span>
          <span class="owner">{{ j.owner }}</span>
          <span class="spacer" />
          <span class="st" :data-s="j.status">{{ j.status }}</span>
        </div>
        <div v-if="j.status === 'running'" class="bar">
          <div class="fill" :style="{ width: j.progress + '%' }" />
        </div>
        <div v-if="j.progress_msg" class="pm">{{ j.progress_msg }}</div>
        <div v-if="j.err" class="pm err">{{ j.err }}</div>
        <div class="row acts">
          <span class="muted">{{ new Date(j.created_at).toLocaleTimeString() }}</span>
          <span class="spacer" />
          <button v-if="j.status === 'running'" class="ghost" @click="cancel(j.id)">取消</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.jobs {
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
.muted {
  color: var(--muted, #7a7d88);
  font-size: 12px;
}
.spacer {
  flex: 1;
}
button {
  background: #3355aa;
  border: 0;
  border-radius: 6px;
  color: #fff;
  padding: 6px 14px;
  cursor: pointer;
  font-size: 13px;
}
.ghost {
  background: transparent;
  border: 1px solid var(--border, #33363f);
  color: inherit;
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
.kind {
  font-weight: 600;
}
.id,
.owner {
  color: var(--muted, #7a7d88);
  font-size: 12px;
}
.st {
  font-size: 12px;
  color: var(--muted, #7a7d88);
}
.st[data-s='done'] {
  color: #58c98b;
}
.st[data-s='failed'] {
  color: #ff8080;
}
.bar {
  height: 6px;
  background: #2a2c33;
  border-radius: 3px;
  margin: 8px 0 4px;
  overflow: hidden;
}
.fill {
  height: 100%;
  background: #5871c9;
  transition: width 0.3s;
}
.pm {
  color: var(--muted, #b9bcc7);
  font-size: 12px;
  margin-top: 4px;
}
.pm.err {
  color: #ff9c9c;
}
.acts {
  margin-top: 4px;
}
.empty {
  color: var(--muted, #7a7d88);
  padding: 24px 0;
  text-align: center;
}
</style>
