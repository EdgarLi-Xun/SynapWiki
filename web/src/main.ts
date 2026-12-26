/**
 * 前端应用入口模块：创建 Vue 应用实例，注册状态管理、路由、国际化与查询插件，并挂载到 DOM。
 */
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { VueQueryPlugin } from '@tanstack/vue-query'
import App from './App.vue'
import router from './router'
import { i18n } from './i18n'
// 引入全局样式入口（含设计令牌、Tailwind 工具类、Shiki 暗色覆盖与动画/打印样式）
import './styles/main.css'

// 基于根组件创建 Vue 应用实例
const app = createApp(App)
// 注册 Pinia 全局状态管理插件
app.use(createPinia())
// 注册 Vue Router 路由插件
app.use(router)
// 注册 vue-i18n 国际化插件
app.use(i18n)
// 注册 TanStack Vue Query 数据请求与缓存插件
app.use(VueQueryPlugin)
// 将应用挂载到 index.html 中的 #app 节点
app.mount('#app')
