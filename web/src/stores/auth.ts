import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import { useThemeStore } from './theme'

export type AuthUser = {
  id: string
  email: string
  username: string
  display_name: string
  avatar_url?: string | null
  global_role: string
  preferences: Record<string, unknown>
}

export type RegistrationMode = 'disabled' | 'invite_only' | 'open'

export type SetupStatus = {
  db_configured: boolean
  db_source: 'env' | 'file' | 'none'
  initialized: boolean
  setup_token_required: boolean
  registration_mode?: RegistrationMode
  registration_locked?: boolean
  app_version?: string
}

export const useAuthStore = defineStore('auth', () => {
  const user = ref<AuthUser | null>(null)
  const initialized = ref<boolean | null>(null)
  const dbConfigured = ref<boolean | null>(null)
  const dbSource = ref<SetupStatus['db_source']>('none')
  const setupTokenRequired = ref(false)
  const registrationMode = ref<RegistrationMode>('invite_only')
  const registrationLocked = ref(false)
  const appVersion = ref('')
  const bootstrapError = ref('')
  const ready = ref(false)

  const isAuthenticated = computed(() => user.value !== null)
  const isAdmin = computed(() => user.value?.global_role === 'admin')
  const isRegistrationDisabled = computed(() => registrationMode.value === 'disabled')
  const isOpenRegistration = computed(() => registrationMode.value === 'open')
  const needsSetup = computed(() => !bootstrapError.value && (dbConfigured.value === false || initialized.value === false))
  const appVersionLabel = computed(() => {
    const v = appVersion.value.trim()
    if (!v) return ''
    return v.startsWith('v') ? v : `v${v}`
  })

  async function loadSetupStatus() {
    const data = await api<SetupStatus>('/api/v1/setup/status')
    dbConfigured.value = data.db_configured
    dbSource.value = data.db_source
    initialized.value = data.initialized
    setupTokenRequired.value = data.setup_token_required
    if (data.registration_mode === 'disabled' || data.registration_mode === 'open') {
      registrationMode.value = data.registration_mode
    } else {
      registrationMode.value = 'invite_only'
    }
    registrationLocked.value = Boolean(data.registration_locked)
    appVersion.value = data.app_version?.trim() ?? ''
    bootstrapError.value = ''
    return data
  }

  function setRegistrationPolicy(mode: RegistrationMode, locked = registrationLocked.value) {
    registrationMode.value = mode
    registrationLocked.value = locked
  }

  async function fetchMe() {
    try {
      user.value = await api<AuthUser>('/api/v1/users/me')
      useThemeStore().hydrateFromPreferences(user.value.preferences)
    } catch {
      user.value = null
    }
  }

  async function bootstrap() {
    try {
      await loadSetupStatus()
      if (initialized.value) {
        await fetchMe()
      }
    } catch {
      // 网络或服务不可用时保留 bootstrapError，避免误判为未初始化跳转 /setup。
      bootstrapError.value = '无法连接后端服务，请稍后重试'
      user.value = null
    }
    ready.value = true
  }

  async function login(username: string, password: string) {
    const data = await api<{ user: AuthUser }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    })
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    bootstrapError.value = ''
    useThemeStore().hydrateFromPreferences(data.user.preferences)
  }

  async function register(payload: Record<string, string>) {
    const data = await api<{ user: AuthUser }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    bootstrapError.value = ''
    useThemeStore().hydrateFromPreferences(data.user.preferences)
  }

  async function setupInit(payload: unknown) {
    const data = await api<{ user: AuthUser }>('/api/v1/setup/init', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    bootstrapError.value = ''
    useThemeStore().hydrateFromPreferences(data.user.preferences)
  }

  async function logout() {
    await api('/api/v1/auth/logout', { method: 'POST' })
    user.value = null
  }

  function setUser(next: AuthUser) {
    user.value = next
  }

  return {
    user,
    initialized,
    dbConfigured,
    dbSource,
    setupTokenRequired,
    registrationMode,
    registrationLocked,
    appVersion,
    appVersionLabel,
    bootstrapError,
    ready,
    isAuthenticated,
    isAdmin,
    isRegistrationDisabled,
    isOpenRegistration,
    needsSetup,
    bootstrap,
    loadSetupStatus,
    setRegistrationPolicy,
    fetchMe,
    setUser,
    login,
    register,
    setupInit,
    logout,
  }
})
