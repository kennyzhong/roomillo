<script setup>
import { ref, watch, nextTick } from 'vue'
import AppFrame from '../shell/AppFrame.vue'

const props = defineProps({
  apps: { type: Array, required: true },
  current: { type: String, required: true },
  theme: { type: String, required: true },
  identity: { type: String, default: '' }
})

// 保活：打开过的应用 iframe 常驻 DOM，v-show 切换——地图/编辑器状态不丢失
const opened = ref([])
const hostEl = ref(null)

watch(
  () => props.current,
async (c) => {
    if (c === 'home') return
    if (!opened.value.some((a) => a.type === c)) {
      const app = props.apps.find((x) => x.type === c)
      if (app) opened.value.push(app)
    }
    // canvas 类应用（fortune-sheet/地图）在 display:none 期间画布尺寸归零，
    // 切回可见后向其 contentWindow 派发 resize 触发重绘
    await nextTick()
    hostEl.value?.querySelectorAll('iframe').forEach((f) => {
      if (f.closest('.host-app')?.style.display !== 'none') {
        f.contentWindow?.dispatchEvent(new Event('resize'))
      }
    })
  },
  { immediate: true }
)
</script>

<template>
  <div class="host" ref="hostEl">
    <div v-for="a in opened" :key="a.type" v-show="a.type === current" class="host-app">
      <AppFrame :app="a" :theme="theme" :identity="identity" />
    </div>
  </div>
</template>
