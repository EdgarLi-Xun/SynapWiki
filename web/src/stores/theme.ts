import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { api } from '../lib/api'

export type ThemeMode = 'dark' | 'light' | 'system'
export type ThemePreset = 'midnight' | 'emerald' | 'slate' | 'paper'
export type ThemeDensity = 'comfortable' | 'compact'

export const PRESET_ACCENT: Record<ThemePreset, string> = {
  midnight: '#3B82F6',
  emerald: '#10B981',
  slate: '#64748B',
  paper: '#B45309',
}

export const MONO_FONT_OPTIONS = [
  'JetBrains Mono',
  'Fira Code',
  'Cascadia Code',
  'Source Code Pro',
] as const

const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/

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

function readDensity(): ThemeDensity {
  return localStorage.getItem('ui_density') === 'compact' ? 'compact' : 'comfortable'
}

function readMonoFont(): string {
  const value = localStorage.getItem('mono_font')
  if (value && (MONO_FONT_OPTIONS as readonly string[]).includes(value)) {
    return value
  }
  return 'JetBrains Mono'
}

function writeCookie(name: string, value: string) {
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=31536000; SameSite=Lax`
}

function isSafeThemeName(value: unknown): value is string {
  return typeof value === 'string' && /^[a-z0-9-]{2,40}$/.test(value)
}

function isSafeHex(value: unknown): value is string {
  return typeof value === 'string' && HEX_COLOR_RE.test(value.trim())
}

export const useThemeStore = defineStore('theme', () => {
  const mode = ref<ThemeMode>(readMode())
  const preset = ref<ThemePreset>(readPreset())
  const accentRaw = localStorage.getItem('accent_hex') || ''
  const accentHex = ref(isSafeHex(accentRaw) ? accentRaw : '')
  const density = ref<ThemeDensity>(readDensity())
  const monoFont = ref(readMonoFont())
  const shikiLight = ref(localStorage.getItem('shiki_light') || 'github-light')
  const shikiDark = ref(localStorage.getItem('shiki_dark') || 'tokyo-night')

  const systemDark = ref(
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : true,
  )

  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    const onSystemChange = (event: MediaQueryListEvent) => {
      systemDark.value = event.matches
    }
    mq.addEventListener?.('change', onSystemChange)
  }

  const resolvedMode = computed<'dark' | 'light'>(() => {
    if (mode.value === 'system') {
      return systemDark.value ? 'dark' : 'light'
    }
    return mode.value
  })

  function apply() {
    const root = document.documentElement
    root.setAttribute('data-mode', resolvedMode.value)
    root.setAttribute('data-preset', preset.value)
    root.setAttribute('data-density', density.value)
    root.style.setProperty(
      '--font-mono',
      `'${monoFont.value}', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`,
    )
    if (isSafeHex(accentHex.value)) {
      const normalized = accentHex.value.trim()
      root.style.setProperty('--accent-primary', normalized)
      root.style.setProperty('--accent-soft', `color-mix(in srgb, ${normalized} 14%, transparent)`)
    } else {
      root.style.removeProperty('--accent-primary')
      root.style.removeProperty('--accent-soft')
    }
    localStorage.setItem('mode', mode.value)
    localStorage.setItem('preset', preset.value)
    localStorage.setItem('ui_density', density.value)
    localStorage.setItem('mono_font', monoFont.value)
    writeCookie('mode', mode.value)
    writeCookie('preset', preset.value)
    if (isSafeHex(accentHex.value)) {
      localStorage.setItem('accent_hex', accentHex.value.trim())
      writeCookie('accent_hex', accentHex.value.trim())
    } else {
      localStorage.removeItem('accent_hex')
      writeCookie('accent_hex', '')
    }
  }

  function setMode(next: ThemeMode) {
    mode.value = next
  }

  function setPreset(next: ThemePreset) {
    preset.value = next
    accentHex.value = ''
  }

  function setAccent(hex: string) {
    if (!hex) {
      accentHex.value = ''
      return
    }
    if (isSafeHex(hex)) {
      accentHex.value = hex.trim()
    }
  }

  function setDensity(next: ThemeDensity) {
    density.value = next
  }

  function setMonoFont(next: string) {
    if ((MONO_FONT_OPTIONS as readonly string[]).includes(next)) {
      monoFont.value = next
    }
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
          density: density.value,
          mono_font: monoFont.value,
        },
      }),
    })
  }

  function hydrateFromPreferences(preferences: Record<string, unknown> | undefined) {
    const theme = (preferences?.theme ?? {}) as Record<string, unknown>
    if (theme.mode === 'dark' || theme.mode === 'light' || theme.mode === 'system') {
      mode.value = theme.mode
    }
    if (theme.preset === 'midnight' || theme.preset === 'emerald' || theme.preset === 'slate' || theme.preset === 'paper') {
      preset.value = theme.preset
    }
    if (isSafeHex(theme.accent_hex) && theme.accent_hex.toLowerCase() !== PRESET_ACCENT[preset.value].toLowerCase()) {
      accentHex.value = theme.accent_hex.trim()
    } else {
      accentHex.value = ''
    }
    if (theme.density === 'compact' || theme.density === 'comfortable') {
      density.value = theme.density
    }
    if (typeof theme.mono_font === 'string' && (MONO_FONT_OPTIONS as readonly string[]).includes(theme.mono_font)) {
      monoFont.value = theme.mono_font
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

  watch([mode, resolvedMode, preset, accentHex, density, monoFont], apply, { immediate: true })

  return {
    mode,
    preset,
    accentHex,
    density,
    monoFont,
    shikiLight,
    shikiDark,
    resolvedMode,
    apply,
    setMode,
    setPreset,
    setAccent,
    setDensity,
    setMonoFont,
    setShikiThemes,
    syncToServer,
    hydrateFromPreferences,
  }
})
