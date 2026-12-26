import { createI18n } from 'vue-i18n'
import zhCN from './locales/zh-CN'
import enUS from './locales/en-US'

export type AppLocale = 'zh-CN' | 'en-US'

export const SUPPORTED_LOCALES: readonly AppLocale[] = ['zh-CN', 'en-US'] as const
export const LOCALE_STORAGE_KEY = 'locale'
export const LOCALE_COOKIE_NAME = 'locale'

/**
 * Normalize a raw locale string (from storage, cookie, server preferences, or browser)
 * into one of the supported UI locales.
 */
export function normalizeLocale(raw: unknown): AppLocale | null {
  if (typeof raw !== 'string') return null
  const value = raw.trim().toLowerCase()
  if (!value) return null
  if (value.startsWith('en')) return 'en-US'
  if (value.startsWith('zh')) return 'zh-CN'
  return null
}

function readCookie(name: string): string | null {
  if (typeof document === 'undefined') return null
  const match = document.cookie.match(new RegExp(`(?:^|; )${name}=([^;]*)`))
  return match ? decodeURIComponent(match[1]) : null
}

function writeCookie(name: string, value: string) {
  if (typeof document === 'undefined') return
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=31536000; SameSite=Lax`
}

export function readStoredLocale(): AppLocale | null {
  if (typeof window === 'undefined') return null
  try {
    const ls = normalizeLocale(window.localStorage.getItem(LOCALE_STORAGE_KEY))
    if (ls) return ls
  } catch {
    // Ignore storage access errors
  }
  return normalizeLocale(readCookie(LOCALE_COOKIE_NAME))
}

export function detectBrowserLocale(): AppLocale {
  if (typeof navigator === 'undefined') return 'zh-CN'
  const candidates = [
    ...(Array.isArray(navigator.languages) ? navigator.languages : []),
    navigator.language,
  ]
  for (const cand of candidates) {
    const normalized = normalizeLocale(cand)
    if (normalized) return normalized
  }
  return 'zh-CN'
}

export function resolveInitialLocale(): AppLocale {
  return readStoredLocale() ?? detectBrowserLocale()
}

export function applyLocaleToDocument(locale: AppLocale, persist = true) {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale
  }
  if (persist && typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, locale)
    } catch {
      // Ignore storage access errors
    }
    writeCookie(LOCALE_COOKIE_NAME, locale)
  }
}

export const i18n = createI18n({
  legacy: false,
  locale: resolveInitialLocale(),
  fallbackLocale: 'zh-CN',
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS,
  },
})

export function getCurrentLocale(): AppLocale {
  const value = i18n.global.locale.value
  return normalizeLocale(value) ?? 'zh-CN'
}

export function tr(key: string, params?: Record<string, unknown>): string {
  return params ? i18n.global.t(key, params) : i18n.global.t(key)
}

export function formatDateTime(
  value: string | number | Date | null | undefined,
  options?: Intl.DateTimeFormatOptions,
): string {
  if (value === null || value === undefined || value === '') return ''
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  return date.toLocaleString(getCurrentLocale(), options)
}

export function formatDate(
  value: string | number | Date | null | undefined,
  options?: Intl.DateTimeFormatOptions,
): string {
  if (value === null || value === undefined || value === '') return ''
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  return date.toLocaleDateString(getCurrentLocale(), options)
}

/**
 * Localize untouched default personal space names for display without mutating stored DB records.
 */
export function displaySpaceName(
  space?: { name?: string | null; space_type?: string | null } | null,
): string {
  const raw = space?.name ?? ''
  if (!raw) return ''
  if (space?.space_type === 'personal') {
    const loc = getCurrentLocale()
    if (loc === 'en-US' && raw === '个人空间') return 'Personal Space'
    if (loc === 'zh-CN' && raw === 'Personal Space') return '个人空间'
  }
  return raw
}

const DEFAULT_NODE_TITLES: Record<string, { zh: string; en: string }> = {
  新建文件夹: { zh: '新建文件夹', en: 'New Folder' },
  'New Folder': { zh: '新建文件夹', en: 'New Folder' },
  未命名文档: { zh: '未命名文档', en: 'Untitled Document' },
  'Untitled Document': { zh: '未命名文档', en: 'Untitled Document' },
  闪念收集箱: { zh: '闪念收集箱', en: 'Idea Inbox' },
  'Idea Inbox': { zh: '闪念收集箱', en: 'Idea Inbox' },
  已删除文档: { zh: '已删除文档', en: 'Deleted Document' },
  'Deleted Document': { zh: '已删除文档', en: 'Deleted Document' },
}

/**
 * Localize untouched default folder/document display labels without mutating editable/stored titles.
 */
export function displayNodeTitle(title?: string | null): string {
  const raw = title ?? ''
  const entry = DEFAULT_NODE_TITLES[raw]
  if (!entry) return raw
  return getCurrentLocale() === 'en-US' ? entry.en : entry.zh
}

/**
 * Localize untouched default QA conversation titles for display.
 */
export function displayConvTitle(title?: string | null): string {
  const raw = title ?? ''
  const loc = getCurrentLocale()
  if (loc === 'en-US' && raw === '新对话') return 'New Chat'
  if (loc === 'zh-CN' && raw === 'New Chat') return '新对话'
  return raw
}
