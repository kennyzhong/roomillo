<script setup>
defineProps({ apps: { type: Array, required: true } })
defineEmits(['open'])
</script>

<template>
  <div class="home">
    <div class="label">工作区</div>
    <h1 class="display">欢迎回来</h1>
    <p class="muted">选择一个应用开始。</p>

    <div class="label">开始</div>
    <div class="cards">
      <button v-for="a in apps" :key="a.type" class="card" @click="$emit('open', a.type)">
        <div class="card-name">{{ a.name }}</div>
        <div class="card-sub">{{ a.type }}</div>
      </button>
    </div>
  </div>
</template>
