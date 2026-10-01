import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 构建产物直接进 embed/shell（go:embed 目标）。
// dev 模式通过代理打到 Go 服务器（默认 :8090，配合 bin/app.exe 使用）。
export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true
  },
  server: {
    port: 5175,
    proxy: {
      '/ws': { target: 'ws://localhost:8090', ws: true },
      '/api': 'http://localhost:8090',
      '/.well-known': 'http://localhost:8090'
    }
  }
})
