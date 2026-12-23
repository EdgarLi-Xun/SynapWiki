import { defineStore } from 'pinia'
import { ref, watch } from 'vue'

export type ThemeMode = 'dark' | 'light' | 'system'
export type ThemePreset = 'midnight' | 'emerald' | 'slate' | 'paper'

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

export const useThemeStore = defineStore('theme', () => {
  const mode = ref<ThemeMode>(readMode())
  const preset = ref<ThemePreset>(readPreset())
  const accentHex = ref(localStorage.getItem('accent_hex') || '#3B82F6')

  function apply() {
    const root = document.documentElement
    root.setAttribute('data-mode', resolveMode(mode.value))
    root.setAttribute('data-preset', preset.value)
    root.style.setProperty('--accent-primary', accentHex.value)
    localStorage.setItem('mode', mode.value)
    localStorage.setItem('preset', preset.value)
    localStorage.setItem('accent_hex', accentHex.value)
  }

  watch([mode, preset, accentHex], apply, { immediate: true })

  return { mode, preset, accentHex, apply }
})
