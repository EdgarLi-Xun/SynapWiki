import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/mcp': 'http://localhost:8080',
      // Use path boundaries so /setup is not captured by the /s prefix.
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
    outDir: '../server/internal/webui/dist',
    emptyOutDir: true,
  },
})
