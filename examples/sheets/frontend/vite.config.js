import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 目录名必须等于 Recipe.Type（/apps/sheets/ 伺服）。
export default defineConfig({
  base: '/apps/sheets/',
  plugins: [react()],
  build: {
    outDir: 'dist',
    emptyOutDir: true
  },
  server: {
    port: 5177,
    proxy: {
      '/ws': { target: 'ws://localhost:8090', ws: true },
      '/api': 'http://localhost:8090'
    }
  }
})
