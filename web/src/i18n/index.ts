/**
 * 前端国际化入口模块。
 * 负责创建 vue-i18n 实例、归一化语言标识、读写本地语言偏好，以及日期与默认标题的展示本地化。
 */
// 引入 vue-i18n 实例工厂
import { createI18n } from 'vue-i18n'
// 引入简体中文文案表
import zhCN from './locales/zh-CN'
// 引入英文文案表
import enUS from './locales/en-US'

/** 应用支持的界面语言。 */
export type AppLocale = 'zh-CN' | 'en-US'

/** 受支持语言的只读列表。 */
export const SUPPORTED_LOCALES: readonly AppLocale[] = ['zh-CN', 'en-US'] as const
/** localStorage 中保存界面语言的键名。 */
export const LOCALE_STORAGE_KEY = 'locale'
/** Cookie 中保存界面语言的键名。 */
export const LOCALE_COOKIE_NAME = 'locale'

/**
 * 将原始语言字符串（来自存储、Cookie、服务端偏好或浏览器）归一化为受支持的界面语言。
 * @param raw 原始语言值
 * @returns 可识别时返回 zh-CN 或 en-US，否则返回 null
 */
export function normalizeLocale(raw: unknown): AppLocale | null {
  // 非字符串无法识别
  if (typeof raw !== 'string') return null
  // 去掉首尾空白并转小写后再匹配前缀
  const value = raw.trim().toLowerCase()
  if (!value) return null
  // 以 en 开头视为英文
  if (value.startsWith('en')) return 'en-US'
  // 以 zh 开头视为简体中文
  if (value.startsWith('zh')) return 'zh-CN'
  return null
}

/**
 * 从 document.cookie 读取指定名称的 Cookie 值。
 * @param name Cookie 名称
 * @returns 解码后的值；不存在或非浏览器环境时返回 null
 */
function readCookie(name: string): string | null {
  // SSR 或无 document 时无法读取
  if (typeof document === 'undefined') return null
  // 按 Cookie 边界匹配目标名称
  const match = document.cookie.match(new RegExp(`(?:^|; )${name}=([^;]*)`))
  return match ? decodeURIComponent(match[1]) : null
}

/**
 * 写入一年有效期、SameSite=Lax 的语言 Cookie。
 * @param name Cookie 名称
 * @param value Cookie 值
 * @returns void
 */
function writeCookie(name: string, value: string) {
  // 非浏览器环境跳过写入
  if (typeof document === 'undefined') return
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=31536000; SameSite=Lax`
}

/**
 * 读取本地已保存的界面语言，优先 localStorage，其次 Cookie。
 * @returns 合法语言或 null
 */
export function readStoredLocale(): AppLocale | null {
  // 非浏览器环境无法读取本地存储
  if (typeof window === 'undefined') return null
  try {
    // 优先使用 localStorage 中的语言
    const ls = normalizeLocale(window.localStorage.getItem(LOCALE_STORAGE_KEY))
    if (ls) return ls
  } catch {
    // 存储不可用时忽略异常，继续尝试 Cookie
  }
  // 回退读取 Cookie 中的语言
  return normalizeLocale(readCookie(LOCALE_COOKIE_NAME))
}

/**
 * 根据浏览器语言列表探测界面语言，无法识别时默认简体中文。
 * @returns 探测得到的界面语言
 */
export function detectBrowserLocale(): AppLocale {
  // 非浏览器环境默认中文
  if (typeof navigator === 'undefined') return 'zh-CN'
  // 合并 navigator.languages 与 navigator.language 作为候选
  const candidates = [
    ...(Array.isArray(navigator.languages) ? navigator.languages : []),
    navigator.language,
  ]
  // 按优先级返回第一个可识别语言
  for (const cand of candidates) {
    const normalized = normalizeLocale(cand)
    if (normalized) return normalized
  }
  return 'zh-CN'
}

/**
 * 解析应用启动时应使用的界面语言：本地存储优先，否则浏览器探测。
 * @returns 初始界面语言
 */
export function resolveInitialLocale(): AppLocale {
  return readStoredLocale() ?? detectBrowserLocale()
}

/**
 * 将语言同步到 `<html lang>`，并按需写入 localStorage 与 Cookie。
 * @param locale 目标语言
 * @param persist 是否持久化，默认 true
 * @returns void
 */
export function applyLocaleToDocument(locale: AppLocale, persist = true) {
  // 更新文档根节点语言，便于无障碍与浏览器翻译识别
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale
  }
  if (persist && typeof window !== 'undefined') {
    try {
      // 写入 localStorage
      window.localStorage.setItem(LOCALE_STORAGE_KEY, locale)
    } catch {
      // 存储不可用时忽略，仍继续写 Cookie
    }
    // 同步写入 Cookie，供公开页与后续请求识别语言
    writeCookie(LOCALE_COOKIE_NAME, locale)
  }
}

/** 全局 vue-i18n 实例：组合式 API、启动语言、中文回退及中英文文案表。 */
export const i18n = createI18n({
  legacy: false,
  locale: resolveInitialLocale(),
  fallbackLocale: 'zh-CN',
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS,
  },
})

/**
 * 读取当前 i18n 实例上的界面语言。
 * @returns 归一化后的语言，无法识别时回退 zh-CN
 */
export function getCurrentLocale(): AppLocale {
  const value = i18n.global.locale.value
  return normalizeLocale(value) ?? 'zh-CN'
}

/**
 * 按当前语言翻译文案键。
 * @param key 文案键路径
 * @param params 可选插值参数
 * @returns 翻译后的字符串
 */
export function tr(key: string, params?: Record<string, unknown>): string {
  return params ? i18n.global.t(key, params) : i18n.global.t(key)
}

/**
 * 按当前界面语言格式化日期时间。
 * @param value 日期字符串、时间戳或 Date；空值返回空串
 * @param options Intl 格式化选项
 * @returns 本地化日期时间；无法解析时返回原始字符串
 */
export function formatDateTime(
  value: string | number | Date | null | undefined,
  options?: Intl.DateTimeFormatOptions,
): string {
  // 空值直接返回空串，避免界面显示 Invalid Date
  if (value === null || value === undefined || value === '') return ''
  const date = value instanceof Date ? value : new Date(value)
  // 无法解析时原样返回，便于排查异常数据
  if (Number.isNaN(date.getTime())) return String(value)
  return date.toLocaleString(getCurrentLocale(), options)
}

/**
 * 按当前界面语言格式化日期（不含时间）。
 * @param value 日期字符串、时间戳或 Date；空值返回空串
 * @param options Intl 格式化选项
 * @returns 本地化日期；无法解析时返回原始字符串
 */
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
 * 仅在展示层本地化未改动的默认个人空间名称，不修改数据库中的存储值。
 * @param space 空间对象，可为空
 * @returns 本地化后的展示名称
 */
export function displaySpaceName(
  space?: { name?: string | null; space_type?: string | null } | null,
): string {
  const raw = space?.name ?? ''
  if (!raw) return ''
  // 仅处理个人空间的默认中英文名称互译
  if (space?.space_type === 'personal') {
    const loc = getCurrentLocale()
    if (loc === 'en-US' && raw === '个人空间') return 'Personal Space'
    if (loc === 'zh-CN' && raw === 'Personal Space') return '个人空间'
  }
  return raw
}

/** 未改动的默认目录/文档标题对照表，用于展示层中英互译。 */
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
 * 仅在展示层本地化未改动的默认文件夹/文档标题，不修改可编辑或已存储标题。
 * @param title 原始标题
 * @returns 本地化后的展示标题
 */
export function displayNodeTitle(title?: string | null): string {
  const raw = title ?? ''
  const entry = DEFAULT_NODE_TITLES[raw]
  // 非默认标题保持用户原文
  if (!entry) return raw
  return getCurrentLocale() === 'en-US' ? entry.en : entry.zh
}

/**
 * 仅在展示层本地化未改动的默认问答会话标题。
 * @param title 原始会话标题
 * @returns 本地化后的展示标题
 */
export function displayConvTitle(title?: string | null): string {
  const raw = title ?? ''
  const loc = getCurrentLocale()
  if (loc === 'en-US' && raw === '新对话') return 'New Chat'
  if (loc === 'zh-CN' && raw === 'New Chat') return '新对话'
  return raw
}
