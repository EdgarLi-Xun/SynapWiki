/**
 * Vite 开发与构建配置：注册 Vue 插件、设置源码别名，并将 API/公开页代理到本地 Go 服务。
 * 构建产物输出到 server/internal/webui/dist，供 Go 二进制嵌入。
 */
import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      // 将 @ 映射到前端 src 目录
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    proxy: {
      // 业务 API 与 MCP 入口转发到本地后端
      '/api': 'http://localhost:8080',
      '/mcp': 'http://localhost:8080',
      // 使用路径边界，避免 /setup 被 /s 前缀误匹配
      '^/p(?:/|$)': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '^/s(?:/|$)': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
  build: {
    // 输出到 Go 服务嵌入目录，构建前清空旧产物
    outDir: '../server/internal/webui/dist',
    emptyOutDir: true,
  },
})
