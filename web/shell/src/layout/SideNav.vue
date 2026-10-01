<script setup>
defineProps({
  apps: { type: Array, required: true },
  current: { type: String, required: true },
  theme: { type: String, required: true },
  identity: { type: String, default: '' }
})
defineEmits(['open', 'home', 'theme', 'logout'])
</script>

<template>
  <aside class="nav">
    <div class="logo display" @click="$emit('home')">Console</div>

    <button class="nav-item" :class="{ active: current === 'home' }" @click="$emit('home')">
      🏠 主页
    </button>

    <div class="label">应用</div>
    <button
      v-for="a in apps"
      :key="a.type"
      class="nav-item"
      :class="{ active: current === a.type }"
      @click="$emit('open', a.type)"
    >
      {{ a.name }}
    </button>

    <div class="foot">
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
.logout:hover { color: #dc2626; }
</style>
