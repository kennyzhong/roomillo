import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 子应用构建产物进 embed/plugins/ui-template（/apps/template/ 伺服）。
// dev 代理：/ws 与 /api 打到 Go 服务器（默认 :8090）。
export default defineConfig({
  plugins: [vue()],
  base: '/apps/template/',
  build: {
    outDir: '../../../internal/webassets/dist/apps/template',
    emptyOutDir: true
  },
  server: {
    port: 5176,
    proxy: {
      '/ws': { target: 'ws://localhost:8090', ws: true },
      '/api': 'http://localhost:8090'
    }
  }
})
