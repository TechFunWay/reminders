import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  base: process.env.VITE_BASE_PATH || '/',
  plugins: [vue()],
  server: {
    port: 3000,
    // 教程 Markdown 直接引用仓库 docs/ 下的原文（?raw 内联），开发服务器需要放行上一级目录。
    fs: { allow: ['..'] },
    proxy: {
      '/api': {
        target: 'http://localhost:8906',
        changeOrigin: true
      },
      '/uploads': {
        target: 'http://localhost:8906',
        changeOrigin: true
      }
    }
  }
})
