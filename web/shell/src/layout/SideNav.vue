<script setup>
// SideNav —— 侧边栏：置顶区 + 全部应用区（P7 菜单管理）+ 插件分组（宿主功能）。
// 整理模式：拖拽排序 / 钉·取消钉 / 行内改名；偏好 localStorage（shell/navprefs.js）。
import { computed, ref } from 'vue'
import { loadPrefs, savePrefs, applyPrefs } from '../shell/navprefs.js'

const props = defineProps({
  apps: { type: Array, required: true },
  current: { type: String, required: true },
  theme: { type: String, required: true },
  identity: { type: String, default: '' }
})
const emit = defineEmits(['open', 'home', 'theme', 'logout'])

// ---- 菜单偏好（P7） ----
const prefs = ref(loadPrefs())
const editing = ref(false)
const dragType = ref('')
const dragOver = ref('') // 'pinned' | 'all' | 'before:<type>'
const renaming = ref('') // 正在改名的 type（'' = 无）
const renameValue = ref('')

function persist() {
  savePrefs(prefs.value)
}

const display = computed(() => applyPrefs(props.apps, prefs.value))
const allCollapsed = computed(() => !!prefs.value.collapsed.all)

function label(a) {
  const l = prefs.value.labels[a.type]
  return l && l.trim() !== '' ? l.trim() : a.name
}
function isActive(type) {
  return props.current === type
}

function togglePin(type) {
  const p = prefs.value
  p.pinned = p.pinned.includes(type)
    ? p.pinned.filter((t) => t !== type)
    : [...p.pinned, type]
  // order 与显示顺序保持同步（钉住项在 order 里的位置即其在置顶区的相对顺序）
  persist()
}

function startRename(type, current) {
  renaming.value = type
  renameValue.value = prefs.value.labels[type] ?? current
}
function saveRename(type) {
  const v = renameValue.value.trim()
  if (v === '') delete prefs.value.labels[type]
  else prefs.value.labels[type] = v
  renaming.value = ''
  persist()
}

function toggleCollapseAll() {
  prefs.value.collapsed.all = !prefs.value.collapsed.all
  persist()
}

// ---- 拖拽（仅整理模式） ----
// order = 全局顺序（置顶区在前）。拖到某项之前 = 插到它的位置；拖到区头/区尾 = 移入该区末尾。
function fullOrder() {
  return [...display.value.pinned.map((a) => a.type), ...display.value.all.map((a) => a.type)]
}
function moveType(type, section, beforeType) {
  if (type === beforeType) return
  const seq = fullOrder().filter((t) => t !== type)
  if (section === 'pinned') {
    if (beforeType) {
      const i = seq.indexOf(beforeType)
      seq.splice(i >= 0 ? i : 0, 0, type)
    } else {
      const last = display.value.pinned[display.value.pinned.length - 1]
      if (last && last.type !== type) seq.splice(seq.indexOf(last.type) + 1, 0, type)
      else seq.unshift(type)
    }
  } else if (beforeType) {
    const i = seq.indexOf(beforeType)
    seq.splice(i >= 0 ? i : seq.length, 0, type)
  } else {
    seq.push(type)
  }
  prefs.value.order = seq
  persist()
}
function onDragStart(type, ev) {
  dragType.value = type
  ev.dataTransfer.effectAllowed = 'move'
}
function onDrop(section, beforeType) {
  if (!editing.value || !dragType.value) return
  if (beforeType) moveType(dragType.value, section, beforeType)
  else moveType(dragType.value, section, null)
  dragType.value = ''
  dragOver.value = ''
}
function dropClass(section, beforeType) {
  const key = beforeType ? `before:${beforeType}` : section
  return dragOver.value === key && dragType.value ? 'drop' : ''
}

function open(a) {
  if (editing.value) return
  emit('open', a.type)
}
</script>

<template>
  <aside class="nav">
    <div class="logo display" @click="$emit('home')">Console</div>

    <button class="nav-item" :class="{ active: current === 'home' }" @click="$emit('home')">
      🏠 主页
    </button>

    <!-- 置顶区（P7）：常驻展开 -->
    <template v-if="display.pinned.length > 0 || editing">
      <div class="label row" @drop.prevent="onDrop('pinned', null)" @dragover.prevent="dragOver = 'pinned'">
        <span>📌 置顶 <span v-if="display.pinned.length" class="muted">({{ display.pinned.length }})</span></span>
      </div>
      <div
        v-for="a in display.pinned"
        :key="'p-' + a.type"
        class="nav-item wrap"
        role="button"
        tabindex="0"
        :class="{ active: isActive(a.type), drop: dropClass('pinned', a.type) }"
        draggable
        @click="open(a)"
        @keyup.enter="open(a)"
        @dragstart="onDragStart(a.type, $event)"
        @dragover.prevent="dragOver = 'before:' + a.type"
        @drop.prevent="onDrop('pinned', a.type)"
      >
        <span v-if="editing" class="handle">⠿</span>
        <button v-if="editing" class="mini" title="取消置顶" @click.stop="togglePin(a.type)">📌</button>
        <span class="name">{{ label(a) }}</span>
        <span v-if="editing" class="mini muted">{{ a.type }}</span>
        <template v-if="editing">
          <button v-if="renaming !== a.type" class="mini" title="改名" @click.stop="startRename(a.type, a.name)">✏</button>
          <input
            v-if="renaming === a.type"
            v-model="renameValue"
            class="rename"
            @keyup.enter="saveRename(a.type)"
            @keyup.esc="renaming = ''"
            @click.stop
          />
        </template>
      </div>
    </template>

    <!-- 全部应用区（P7）：可整体折叠，区内可排序 -->
    <div
      class="label row"
      @click="toggleCollapseAll"
      @drop.prevent="onDrop('all', null)"
      @dragover.prevent="dragOver = 'all'"
    >
      <span>{{ allCollapsed ? '▸' : '▾' }} 全部应用 <span class="muted">({{ display.all.length }})</span></span>
    </div>
    <template v-if="!allCollapsed">
      <div
        v-for="a in display.all"
        :key="a.type"
        class="nav-item wrap"
        role="button"
        tabindex="0"
        :class="{ active: isActive(a.type), drop: dropClass('all', a.type) }"
        :draggable="editing"
        @click="open(a)"
        @keyup.enter="open(a)"
        @dragstart="onDragStart(a.type, $event)"
        @dragover.prevent="dragOver = 'before:' + a.type"
        @drop.prevent="onDrop('all', a.type)"
      >
        <span v-if="editing" class="handle">⠿</span>
        <button v-if="editing" class="mini" title="置顶" @click.stop="togglePin(a.type)">📍</button>
        <span class="name">{{ label(a) }}</span>
        <span v-if="editing" class="mini muted">{{ a.type }}</span>
        <template v-if="editing">
          <button v-if="renaming !== a.type" class="mini" title="改名" @click.stop="startRename(a.type, a.name)">✏</button>
          <input
            v-if="renaming === a.type"
            v-model="renameValue"
            class="rename"
            @keyup.enter="saveRename(a.type)"
            @keyup.esc="renaming = ''"
            @click.stop
          />
        </template>
      </div>
    </template>
    <div v-if="allCollapsed && editing" class="muted tip">（已折叠——展开后拖拽排序）</div>

    <!-- 插件分组（宿主功能，PLUGIN-CONSOLE-DESIGN §2） -->
    <div class="label">插件</div>
    <button
      class="nav-item"
      :class="{ active: current === '__console' }"
      title="运行时日志"
      @click="$emit('open', '__console')"
    >
      🖥 Console
    </button>
    <button
      class="nav-item"
      :class="{ active: current === '__plugins' }"
      title="安装 / 卸载 / 更新动态插件"
      @click="$emit('open', '__plugins')"
    >
      🧩 插件管理
    </button>
    <button
      class="nav-item"
      :class="{ active: current === '__jobs' }"
      title="宿主后台任务"
      @click="$emit('open', '__jobs')"
    >
      ⏳ 任务
    </button>
    <button
      class="nav-item"
      :class="{ active: current === '__system' }"
      title="运行时信息 / 端口 / 反代规则"
      @click="$emit('open', '__system')"
    >
      📡 系统
    </button>

    <div class="foot">
      <template v-if="editing">
        <button class="editbtn done" @click="editing = false">✓ 完成整理</button>
      </template>
      <template v-else>
        <button class="editbtn" title="排序 / 置顶 / 折叠 / 改名" @click="editing = true">
          整理菜单
        </button>
      </template>
      <div class="label">外观</div>
      <div class="themes">
        <button
          v-for="m in ['light', 'system', 'dark']"
          :key="m"
          :class="{ active: theme === m }"
          @click="$emit('theme', m)"
        >
          {{ m }}
        </button>
      </div>
      <div class="user">
        <span class="muted">{{ identity }}</span>
        <button class="logout" @click="$emit('logout')">登出</button>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.row {
  display: flex;
  justify-content: space-between;
  cursor: pointer;
  user-select: none;
}
.wrap {
  display: flex;
  gap: 4px;
  align-items: center;
  text-align: left;
}
.wrap .name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.handle {
  cursor: grab;
  color: var(--muted, #7a7d88);
}
.mini {
  background: transparent;
  border: 0;
  cursor: pointer;
  font-size: 12px;
  padding: 0 2px;
  color: inherit;
  flex: none;
}
.muted {
  color: var(--muted, #7a7d88);
  font-weight: 400;
}
.rename {
  width: 100%;
  min-width: 0;
  background: transparent;
  border: 1px solid var(--border, #5871c9);
  border-radius: 4px;
  color: inherit;
  font-size: 13px;
  padding: 2px 4px;
}
.drop {
  outline: 2px dashed #5871c9;
  outline-offset: -2px;
  opacity: 0.7;
}
.tip {
  font-size: 12px;
  padding: 2px 8px;
}
.editbtn {
  width: 100%;
  background: transparent;
  border: 1px solid var(--border, #33363f);
  border-radius: 6px;
  color: inherit;
  padding: 5px 0;
  cursor: pointer;
  font-size: 13px;
  margin-bottom: 4px;
}
.editbtn.done {
  border-color: #58c98b;
  color: #58c98b;
}
.disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.user {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 12px;
  padding: 0 4px;
  font-size: 13px;
}
.logout {
  color: var(--muted);
  text-decoration: underline;
}
.logout:hover {
  color: #dc2626;
}
</style>
