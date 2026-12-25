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

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/app' },
    { path: '/setup', name: 'setup', component: SetupView },
    { path: '/login', name: 'login', component: LoginView },
    { path: '/register', name: 'register', component: RegisterView },
    { path: '/app', name: 'workspace', component: WorkspaceView },
    { path: '/app/settings', name: 'settings', component: SettingsView },
    { path: '/app/qa', name: 'qa', component: QAView },
    { path: '/app/snippets', name: 'snippets', component: SnippetsView },
    { path: '/app/database', name: 'database', component: DatabaseView },
    { path: '/app/requests', name: 'requests', component: DocRequestsView },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.ready) {
    await auth.bootstrap()
  }

  if (auth.bootstrapError && to.name !== 'login') {
    return { name: 'login' }
  }
  if (auth.needsSetup && to.name !== 'setup') {
    return { name: 'setup' }
  }
  if (auth.initialized && to.name === 'setup') {
    return auth.isAuthenticated ? { name: 'workspace' } : { name: 'login' }
  }
  if (auth.initialized && !auth.isAuthenticated && to.name !== 'login' && to.name !== 'register') {
    return { name: 'login' }
  }
  if (auth.isAuthenticated && (to.name === 'login' || to.name === 'register')) {
    return { name: 'workspace' }
  }
  return true
})

export default router
