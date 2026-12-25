import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { api } from '../lib/api'

export type ThemeMode = 'dark' | 'light' | 'system'
export type ThemePreset = 'midnight' | 'emerald' | 'slate' | 'paper'

const PRESET_ACCENT: Record<ThemePreset, string> = {
  midnight: '#3B82F6',
  emerald: '#10B981',
  slate: '#64748B',
  paper: '#B45309',
}

function readMode(): ThemeMode {
  const value = localStorage.getItem('mode')
  if (value === 'light' || value === 'system' || value === 'dark') {
    return value
  }
  return 'dark'
}

function readPreset(): ThemePreset {
  const value = localStorage.getItem('preset')
  if (value === 'emerald' || value === 'slate' || value === 'paper' || value === 'midnight') {
    return value
  }
  return 'midnight'
}

function resolveMode(mode: ThemeMode): 'dark' | 'light' {
  if (mode === 'system') {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  }
  return mode
}

function writeCookie(name: string, value: string) {
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=31536000; SameSite=Lax`
}

function isSafeThemeName(value: unknown): value is string {
  return typeof value === 'string' && /^[a-z0-9-]{2,40}$/.test(value)
}

export const useThemeStore = defineStore('theme', () => {
  const mode = ref<ThemeMode>(readMode())
  const preset = ref<ThemePreset>(readPreset())
  const accentHex = ref(localStorage.getItem('accent_hex') || '')
  const shikiLight = ref(localStorage.getItem('shiki_light') || 'github-light')
  const shikiDark = ref(localStorage.getItem('shiki_dark') || 'tokyo-night')
  const resolvedMode = computed(() => resolveMode(mode.value))

  function apply() {
    const root = document.documentElement
    root.setAttribute('data-mode', resolvedMode.value)
    root.setAttribute('data-preset', preset.value)
    if (accentHex.value) {
      root.style.setProperty('--accent-primary', accentHex.value)
    } else {
      root.style.removeProperty('--accent-primary')
    }
    localStorage.setItem('mode', mode.value)
    localStorage.setItem('preset', preset.value)
    writeCookie('mode', mode.value)
    writeCookie('preset', preset.value)
    if (accentHex.value) {
      localStorage.setItem('accent_hex', accentHex.value)
      writeCookie('accent_hex', accentHex.value)
    } else {
      localStorage.removeItem('accent_hex')
      writeCookie('accent_hex', '')
    }
  }

  function setPreset(next: ThemePreset) {
    preset.value = next
    accentHex.value = ''
  }

  function setAccent(hex: string) {
    accentHex.value = hex
  }

  function setShikiThemes(light: string, dark: string) {
    shikiLight.value = light
    shikiDark.value = dark
    localStorage.setItem('shiki_light', light)
    localStorage.setItem('shiki_dark', dark)
  }

  async function syncToServer() {
    await api('/api/v1/users/me/preferences', {
      method: 'PATCH',
      body: JSON.stringify({
        theme: {
          mode: mode.value,
          preset: preset.value,
          accent_hex: accentHex.value || PRESET_ACCENT[preset.value],
          shiki_light: shikiLight.value,
          shiki_dark: shikiDark.value,
        },
      }),
    })
  }

  function hydrateFromPreferences(preferences: Record<string, unknown> | undefined) {
    const theme = (preferences?.theme ?? {}) as Record<string, string>
    if (theme.mode === 'dark' || theme.mode === 'light' || theme.mode === 'system') {
      mode.value = theme.mode
    }
    if (theme.preset === 'midnight' || theme.preset === 'emerald' || theme.preset === 'slate' || theme.preset === 'paper') {
      preset.value = theme.preset
    }
    if (theme.accent_hex && theme.accent_hex !== PRESET_ACCENT[preset.value]) {
      accentHex.value = theme.accent_hex
    } else {
      accentHex.value = ''
    }
    if (isSafeThemeName(theme.shiki_light)) {
      shikiLight.value = theme.shiki_light
      localStorage.setItem('shiki_light', theme.shiki_light)
    }
    if (isSafeThemeName(theme.shiki_dark)) {
      shikiDark.value = theme.shiki_dark
      localStorage.setItem('shiki_dark', theme.shiki_dark)
    }
    apply()
  }

  watch([mode, preset, accentHex], apply, { immediate: true })

  return { mode, preset, accentHex, shikiLight, shikiDark, resolvedMode, apply, setPreset, setAccent, setShikiThemes, syncToServer, hydrateFromPreferences }
})
