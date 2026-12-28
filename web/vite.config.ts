/**
 * Vite 开发与构建配置：注册 Vue 插件、设置源码别名，并将 API/公开页代理到本地 Go 服务。
 * 构建产物输出到 server/internal/webui/dist，供 Go 二进制嵌入。
 * 额外输出 public-preview.js，供公开站 SSR 按需加载附件预览。
 */
import { cpSync, existsSync, mkdirSync } from 'node:fs'
import { fileURLToPath, URL } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'

/** 将 pdf.js 的 cMap / 字体 / wasm 复制到 dist/assets/pdfjs，保证离线中文 PDF 可渲染。 */
function copyPdfjsAssets(): Plugin {
  return {
    name: 'copy-pdfjs-assets',
    closeBundle() {
      const srcRoot = fileURLToPath(new URL('./node_modules/pdfjs-dist', import.meta.url))
      const destRoot = fileURLToPath(new URL('../server/internal/webui/dist/assets/pdfjs', import.meta.url))
      mkdirSync(destRoot, { recursive: true })
      for (const dir of ['cmaps', 'standard_fonts', 'wasm', 'iccs']) {
        const from = `${srcRoot}/${dir}`
        if (existsSync(from)) cpSync(from, `${destRoot}/${dir}`, { recursive: true })
      }
    },
  }
}

export default defineConfig({
  plugins: [vue(), copyPdfjsAssets()],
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
    rollupOptions: {
      input: {
        main: fileURLToPath(new URL('./index.html', import.meta.url)),
        'public-preview': fileURLToPath(new URL('./src/public-preview.ts', import.meta.url)),
      },
      output: {
        entryFileNames: (chunk) => (chunk.name === 'public-preview' ? 'public-preview.js' : 'assets/[name]-[hash].js'),
        assetFileNames: (asset) => (asset.names?.includes('public-preview.css') || asset.name === 'public-preview.css' ? 'public-preview.css' : 'assets/[name]-[hash][extname]'),
      },
    },
  },
})
