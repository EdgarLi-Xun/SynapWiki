/**
 * 前端路由配置模块：声明所有页面路由并定义全局前置守卫，处理初始化向导与登录态跳转控制。
 */
import { createRouter, createWebHistory } from 'vue-router'
import SetupView from '../views/SetupView.vue'
import LoginView from '../views/LoginView.vue'
import RegisterView from '../views/RegisterView.vue'
import WorkspaceView from '../views/WorkspaceView.vue'
import SettingsView from '../views/SettingsView.vue'
import QAView from '../views/QAView.vue'
import SnippetsView from '../views/SnippetsView.vue'
import DatabaseView from '../views/DatabaseView.vue'
import DocRequestsView from '../views/DocRequestsView.vue'
import { useAuthStore } from '../stores/auth'

/**
 * 应用路由实例，使用 HTML5 History 模式管理浏览器地址与视图映射。
 */
const router = createRouter({
  // 启用基于 History API 的无哈希路径模式
  history: createWebHistory(),
  routes: [
    // 根路径默认重定向到主工作区
    { path: '/', redirect: '/app' },
    // 首次部署初始化向导页（配置数据库与管理员账号）
    { path: '/setup', name: 'setup', component: SetupView },
    // 用户登录页
    { path: '/login', name: 'login', component: LoginView },
    // 用户注册页（受后端注册策略控制）
    { path: '/register', name: 'register', component: RegisterView },
    // 文档知识库主工作区
    { path: '/app', name: 'workspace', component: WorkspaceView },
    // 系统与个人设置页
    { path: '/app/settings', name: 'settings', component: SettingsView },
    // 智能问答（QA）视图
    { path: '/app/qa', name: 'qa', component: QAView },
    // 代码片段库视图
    { path: '/app/snippets', name: 'snippets', component: SnippetsView },
    // 数据库视图（多维表格/结构化集合）
    { path: '/app/database', name: 'database', component: DatabaseView },
    // 文档请求与协作申请视图
    { path: '/app/requests', name: 'requests', component: DocRequestsView },
  ],
})

/**
 * 全局前置路由守卫：确保认证状态已完成引导加载，并按引导错误、初始化状态及登录态决定目标路由。
 */
router.beforeEach(async (to) => {
  // 获取认证与引导状态 Store
  const auth = useAuthStore()
  // 首次导航尚未完成引导检测时，先拉取部署状态与当前用户信息
  if (!auth.ready) {
    await auth.bootstrap()
  }

  // 引导阶段出现网络或服务错误时，统一导向登录页展示错误提示，避免误跳初始化页
  if (auth.bootstrapError && to.name !== 'login') {
    return { name: 'login' }
  }
  // 系统未完成数据库配置或初始化时，强制重定向到初始化向导页
  if (auth.needsSetup && to.name !== 'setup') {
    return { name: 'setup' }
  }
  // 已完成初始化后再访问 /setup 时，已登录跳工作区，未登录跳登录页
  if (auth.initialized && to.name === 'setup') {
    return auth.isAuthenticated ? { name: 'workspace' } : { name: 'login' }
  }
  // 已初始化但未登录用户访问受保护页面时，跳转登录页（放行登录页与注册页）
  if (auth.initialized && !auth.isAuthenticated && to.name !== 'login' && to.name !== 'register') {
    return { name: 'login' }
  }
  // 已登录用户访问登录页或注册页时，直接重定向回主工作区
  if (auth.isAuthenticated && (to.name === 'login' || to.name === 'register')) {
    return { name: 'workspace' }
  }
  // 其余情况放行本次路由导航
  return true
})

// 导出路由实例供 main.ts 注册使用
export default router
