<script setup>
import { ref, onMounted, computed } from 'vue'
import SideNav from './layout/SideNav.vue'
import HomeView from './views/HomeView.vue'
import AppHost from './views/AppHost.vue'
import ConsoleView from './views/ConsoleView.vue'
import PluginManageView from './views/PluginManageView.vue'
import LoginView from './views/LoginView.vue'
import { fetchApps } from './shell/registry.js'
import { whoami, logout } from './shell/auth.js'

const identity = ref(null) // null = 未登录（锁页面）
const booted = ref(false) // boot 检查完成前不渲染任何视图（防登录页闪现）
const apps = ref([])
const current = ref('home') // 'home' 或 app.type
const theme = ref(localStorage.getItem('theme') ?? 'light')

onMounted(async () => {
  // boot 流程对齐 cloudillo：先查会话，再决定渲染 shell 还是登录页
  identity.value = await whoami()
  if (identity.value) apps.value = await fetchApps()
  booted.value = true
  applyTheme(theme.value)
})

async function onLogged(id) {
  identity.value = id
  apps.value = await fetchApps()
  current.value = 'home'
}

async function doLogout() {
  await logout()
  identity.value = null
  apps.value = []
  current.value = 'home'
}

function openApp(type) {
  current.value = type
}
function goHome() {
  current.value = 'home'
}
function setTheme(mode) {
  theme.value = mode
  localStorage.setItem('theme', mode)
  applyTheme(mode)
}
function applyTheme(mode) {
  const dark =
    mode === 'dark' ||
    (mode === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.dataset.theme = dark ? 'dark' : 'light'
}

// 分工模式规则：只有一个应用时隐藏 sidebar，应用直接最大化
const hideNav = computed(() => apps.value.length <= 1)
</script>

<template>
  <!-- boot 未完成：空白防闪现 -->
  <div v-if="!booted" class="boot" />
  <!-- 锁页面：未登录只见登录页 -->
  <LoginView v-else-if="!identity" @logged="onLogged" />
  <div v-else class="app">
    <SideNav
      :apps="apps"
      :current="current"
      :theme="theme"
      :identity="identity"
      @open="openApp"
      @home="goHome"
      @theme="setTheme"
      @logout="doLogout"
    />
    <main class="main">
      <HomeView v-if="current === 'home'" :apps="apps" :identity="identity" @open="openApp" />
      <ConsoleView v-else-if="current === '__console'" />
      <PluginManageView v-else-if="current === '__plugins'" />
      <AppHost v-else :apps="apps" :current="current" :theme="theme" :identity="identity" />
    </main>
  </div>
</template>

<style scoped>
.app {
  display: flex;
  height: 100%;
}
.boot {
  height: 100%;
  background: var(--bg);
}
.main {
  flex: 1;
  min-width: 0;
  overflow: auto;
  background: var(--bg);
}
</style>
