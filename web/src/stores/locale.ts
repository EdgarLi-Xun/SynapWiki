import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import {
  applyLocaleToDocument,
  detectBrowserLocale,
  i18n,
  normalizeLocale,
  readStoredLocale,
  type AppLocale,
} from '../i18n'

export const useLocaleStore = defineStore('locale', () => {
  const initial = readStoredLocale() ?? detectBrowserLocale()
  const locale = ref<AppLocale>(initial)

  i18n.global.locale.value = initial
  // Always sync <html lang>; only persist when the user has previously stored or explicitly changes locale.
  applyLocaleToDocument(initial, readStoredLocale() !== null)

  const isEn = computed(() => locale.value === 'en-US')
  const isZh = computed(() => locale.value === 'zh-CN')

  async function syncToServer() {
    await api('/api/v1/users/me/preferences', {
      method: 'PATCH',
      body: JSON.stringify({ locale: locale.value }),
    })
  }

  function setLocale(next: AppLocale, persist = true) {
    locale.value = next
    i18n.global.locale.value = next
    applyLocaleToDocument(next, persist)
  }

  async function changeLocale(next: AppLocale, syncServer = true) {
    setLocale(next, true)
    if (!syncServer) return false
    try {
      await syncToServer()
      return true
    } catch {
      return false
    }
  }

  async function toggleLocale(syncServer = true) {
    const next: AppLocale = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
    return changeLocale(next, syncServer)
  }

  function hydrateFromPreferences(preferences: Record<string, unknown> | undefined) {
    const serverLocale = normalizeLocale(preferences?.locale)
    if (serverLocale) {
      setLocale(serverLocale, true)
      return
    }
    // Keep current stored or browser-detected locale when server preference is unset.
    applyLocaleToDocument(locale.value, readStoredLocale() !== null)
  }

  return {
    locale,
    isEn,
    isZh,
    setLocale,
    changeLocale,
    toggleLocale,
    syncToServer,
    hydrateFromPreferences,
  }
})
