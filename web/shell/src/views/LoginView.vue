<script setup>
import { ref } from 'vue'

const emit = defineEmits(['logged'])
const user = ref('')
const err = ref('')
const busy = ref(false)

async function submit() {
  if (!user.value.trim() || busy.value) return
  busy.value = true
  err.value = ''
  try {
    const identity = await login(user.value.trim())
    emit('logged', identity)
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}

import { login } from '../shell/auth.js'
</script>

<template>
  <div class="login-wrap">
    <form class="login-card" @submit.prevent="submit">
      <div class="logo display">Console</div>
      <div class="label">登录</div>
      <input
        v-model="user"
        autofocus
        placeholder="用户名"
        @keyup.enter="submit"
      />
      <button class="go" :disabled="busy || !user.trim()">
        {{ busy ? '登录中…' : '进入' }}
      </button>
      <div v-if="err" class="err">{{ err }}</div>
      <div class="hint muted">PoC：仅用户名（passkeys 下一步接入）</div>
    </form>
  </div>
</template>

<style scoped>
.login-wrap {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
}
.login-card {
  width: 320px;
  background: var(--panel);
  border: 1px solid var(--line);
  border-radius: var(--radius);
  padding: 28px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.login-card .logo { text-align: center; font-size: 28px; }
input {
  font: inherit;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: 8px;
  background: var(--bg);
  color: var(--ink);
}
.go {
  padding: 10px;
  border-radius: 8px;
  background: var(--brand);
  color: var(--brand-ink);
}
.go:disabled { opacity: 0.5; cursor: default; }
.err { color: #dc2626; font-size: 12px; }
.hint { font-size: 12px; text-align: center; }
</style>
