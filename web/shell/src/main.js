import { createApp } from 'vue'
import App from './App.vue'
import './style.css'

// 本 shell 不使用 Service Worker；注销该源上残留的 SW（例如之前调试
// cloudillo 前端时注册的），避免旧缓存/拦截逻辑影响新页面。
if (navigator.serviceWorker) {
  navigator.serviceWorker.getRegistrations().then((regs) => {
    regs.forEach((r) => r.unregister())
    if (regs.length) console.info(`[shell] 已注销 ${regs.length} 个残留 Service Worker`)
  })
}

createApp(App).mount('#app')

