import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import { useThemeStore } from './theme'

export type AuthUser = {
  id: string
  email: string
  username: string
  display_name: string
  global_role: string
  preferences: Record<string, unknown>
}

export const useAuthStore = defineStore('auth', () => {
  const user = ref<AuthUser | null>(null)
  const initialized = ref<boolean | null>(null)
  const ready = ref(false)

  const isAuthenticated = computed(() => user.value !== null)
  const isAdmin = computed(() => user.value?.global_role === 'admin')

  async function loadSetupStatus() {
    const data = await api<{ initialized: boolean }>('/api/v1/setup/status')
    initialized.value = data.initialized
    return data.initialized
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
      initialized.value = false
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
    useThemeStore().hydrateFromPreferences(data.user.preferences)
  }

  async function register(payload: Record<string, string>) {
    const data = await api<{ user: AuthUser }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    user.value = data.user
    initialized.value = true
  }

  async function setupInit(payload: unknown) {
    const data = await api<{ user: AuthUser }>('/api/v1/setup/init', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    user.value = data.user
    initialized.value = true
  }

  async function logout() {
    await api('/api/v1/auth/logout', { method: 'POST' })
    user.value = null
  }

  return {
    user,
    initialized,
    ready,
    isAuthenticated,
    isAdmin,
    bootstrap,
    loadSetupStatus,
    fetchMe,
    login,
    register,
    setupInit,
    logout,
  }
})
