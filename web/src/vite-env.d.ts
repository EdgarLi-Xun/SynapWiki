/// <reference types="vite/client" />

/**
 * Vite 前端环境类型声明：引入客户端资源类型，并为 Vue 单文件组件提供默认模块声明。
 */
declare module '*.vue' {
  // 引入 Vue 通用组件类型定义
  import type { DefineComponent } from 'vue'
  // 声明 *.vue 模块默认导出的占位组件类型（具体 Props/Emits 由 IDE Volar 插件推断）
  const component: DefineComponent<object, object, unknown>
  // 导出组件类型以通过 TypeScript 模块导入检查
  export default component
}
