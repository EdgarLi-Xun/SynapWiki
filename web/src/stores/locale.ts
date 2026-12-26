/**
 * 界面语言状态 Store：维护当前 UI 语言，负责本地持久化、文档 lang 同步，以及登录后与服务端偏好互相同步。
 */
// 引入 Pinia Store 定义函数
import { defineStore } from 'pinia'
// 引入 Vue 计算属性与响应式引用
import { computed, ref } from 'vue'
// 引入统一 HTTP 请求封装
import { api } from '../lib/api'
// 引入语言归一化、本地读写、浏览器探测及文档同步工具
import {
  applyLocaleToDocument,
  detectBrowserLocale,
  i18n,
  normalizeLocale,
  readStoredLocale,
  type AppLocale,
} from '../i18n'

/**
 * 界面语言 Store。
 * 初始化时优先读取本地已存语言，否则回退浏览器语言；切换后同步 i18n 实例与 `<html lang>`。
 */
export const useLocaleStore = defineStore('locale', () => {
  // 启动时解析初始语言：本地存储优先，否则使用浏览器语言
  const initial = readStoredLocale() ?? detectBrowserLocale()
  // 当前界面语言
  const locale = ref<AppLocale>(initial)

  // 同步 vue-i18n 全局语言，保证首屏文案与 Store 一致
  i18n.global.locale.value = initial
  // 始终同步 <html lang>；仅当用户曾经保存过语言时才回写本地存储
  applyLocaleToDocument(initial, readStoredLocale() !== null)

  // 当前是否为英文界面
  const isEn = computed(() => locale.value === 'en-US')
  // 当前是否为简体中文界面
  const isZh = computed(() => locale.value === 'zh-CN')

  /**
   * 将当前语言写入已登录用户的服务端偏好。
   * @returns Promise<void>
   */
  async function syncToServer() {
    // 通过个人偏好接口持久化 locale 字段
    await api('/api/v1/users/me/preferences', {
      method: 'PATCH',
      body: JSON.stringify({ locale: locale.value }),
    })
  }

  /**
   * 立即切换本地语言，并按需写入本地存储与 Cookie。
   * @param next 目标语言
   * @param persist 是否持久化到 localStorage 与 Cookie，默认 true
   * @returns void
   */
  function setLocale(next: AppLocale, persist = true) {
    // 更新 Store 中的当前语言
    locale.value = next
    // 同步 vue-i18n 全局语言
    i18n.global.locale.value = next
    // 同步文档 lang，并按 persist 决定是否落盘
    applyLocaleToDocument(next, persist)
  }

  /**
   * 切换语言并可选同步到服务端。
   * @param next 目标语言
   * @param syncServer 是否在本地切换后请求服务端，默认 true
   * @returns 未同步或同步成功返回 true，同步失败返回 false
   */
  async function changeLocale(next: AppLocale, syncServer = true) {
    // 先完成本地切换并持久化
    setLocale(next, true)
    // 调用方明确跳过服务端同步时直接返回成功
    if (!syncServer) return false
    try {
      // 已登录场景下把语言偏好写回服务端
      await syncToServer()
      return true
    } catch {
      // 服务端失败时保留本地已切换结果
      return false
    }
  }

  /**
   * 在中英文之间切换。
   * @param syncServer 是否同步到服务端，默认 true
   * @returns 与 changeLocale 相同的同步结果
   */
  async function toggleLocale(syncServer = true) {
    // 当前为中文则切到英文，否则切回中文
    const next: AppLocale = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
    return changeLocale(next, syncServer)
  }

  /**
   * 用服务端用户偏好覆盖本地语言；服务端未设置时保持当前本地或浏览器语言。
   * @param preferences 用户偏好对象，可能为空
   * @returns void
   */
  function hydrateFromPreferences(preferences: Record<string, unknown> | undefined) {
    // 从偏好中解析受支持的语言标识
    const serverLocale = normalizeLocale(preferences?.locale)
    if (serverLocale) {
      // 服务端已有合法语言时覆盖本地并持久化
      setLocale(serverLocale, true)
      return
    }
    // 服务端未设置语言时，保持当前本地或浏览器探测结果，并按是否已有本地记录决定是否落盘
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
