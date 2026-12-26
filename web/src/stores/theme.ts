/**
 * 主题与外观偏好 Store：管理明暗模式、预设配色、强调色、界面密度、等宽字体、Shiki 代码高亮主题及安全过滤后的自定义 CSS。
 */
import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { api } from '../lib/api'
import { tr } from '../i18n'

/** 明暗模式：dark 深色、light 浅色、system 跟随系统 */
export type ThemeMode = 'dark' | 'light' | 'system'
/** 视觉主题预设名称 */
export type ThemePreset = 'midnight' | 'emerald' | 'slate' | 'paper'
/** 界面信息密度：comfortable 舒适、compact 紧凑 */
export type ThemeDensity = 'comfortable' | 'compact'

/**
 * 各主题预设对应的默认强调色（十六进制）。
 */
export const PRESET_ACCENT: Record<ThemePreset, string> = {
  /** 午夜蓝预设默认强调色 */
  midnight: '#3B82F6',
  /** 翡翠绿预设默认强调色 */
  emerald: '#10B981',
  /** 石板灰预设默认强调色 */
  slate: '#64748B',
  /** 温润纸感预设默认强调色 */
  paper: '#B45309',
}

/**
 * 可选的代码与等宽文本字体列表。
 */
export const MONO_FONT_OPTIONS = [
  'JetBrains Mono',
  'Fira Code',
  'Cascadia Code',
  'Source Code Pro',
] as const

// 6 位十六进制颜色校验正则
const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/

/**
 * 从 localStorage 读取主题模式，非法或缺失时回退为 'dark'。
 */
function readMode(): ThemeMode {
  // 读取本地保存的 mode 字段
  const value = localStorage.getItem('mode')
  // 校验是否为合法模式值
  if (value === 'light' || value === 'system' || value === 'dark') {
    return value
  }
  // 默认使用深色模式
  return 'dark'
}

/**
 * 从 localStorage 读取主题预设，非法或缺失时回退为 'midnight'。
 */
function readPreset(): ThemePreset {
  // 读取本地保存的 preset 字段
  const value = localStorage.getItem('preset')
  // 校验是否为内置预设之一
  if (value === 'emerald' || value === 'slate' || value === 'paper' || value === 'midnight') {
    return value
  }
  // 默认使用午夜蓝预设
  return 'midnight'
}

/**
 * 从 localStorage 读取界面密度，仅当显式为 'compact' 时返回紧凑模式，否则返回舒适模式。
 */
function readDensity(): ThemeDensity {
  return localStorage.getItem('ui_density') === 'compact' ? 'compact' : 'comfortable'
}

/**
 * 从 localStorage 读取等宽字体，仅在白名单选项内时生效，否则回退为 'JetBrains Mono'。
 */
function readMonoFont(): string {
  // 读取本地保存的字体名称
  const value = localStorage.getItem('mono_font')
  // 校验是否在允许的等宽字体列表中
  if (value && (MONO_FONT_OPTIONS as readonly string[]).includes(value)) {
    return value
  }
  // 默认使用 JetBrains Mono
  return 'JetBrains Mono'
}

/**
 * 写入根路径 Cookie，供首屏或服务端渲染感知当前主题设置（有效期一年，SameSite=Lax）。
 */
function writeCookie(name: string, value: string) {
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=31536000; SameSite=Lax`
}

/**
 * 校验 Shiki 主题名称是否安全（仅允许小写字母、数字和连字符，长度 2 到 40）。
 */
function isSafeThemeName(value: unknown): value is string {
  return typeof value === 'string' && /^[a-z0-9-]{2,40}$/.test(value)
}

/**
 * 校验输入值是否为合法的 6 位十六进制颜色字符串。
 */
function isSafeHex(value: unknown): value is string {
  return typeof value === 'string' && HEX_COLOR_RE.test(value.trim())
}

/** 自定义 CSS 允许的最大长度（16 KiB，按 JS 字符切片上限控制） */
export const MAX_CUSTOM_CSS_BYTES = 16384

/**
 * 自定义 CSS 中需剥离的高风险模式列表，防范外部资源引入、表达式与脚本注入。
 */
const UNSAFE_CSS_PATTERNS = [
  // 禁止 @import 引入外部样式表
  /@import\b[^;]*;?/gi,
  // 禁止旧版 IE expression() 动态表达式
  /expression\s*\([^)]*\)/gi,
  // 禁止 javascript: 伪协议
  /javascript\s*:/gi,
  // 禁止 vbscript: 伪协议
  /vbscript\s*:/gi,
  // 禁止 url() 引用 javascript/data/http/https 等外部或内联可执行资源
  /url\s*\(\s*['"]?\s*(?:javascript|data|http|https):[^)]*\)/gi,
  // 禁止闭合 style 标签导致标签逃逸
  /<\/style/gi,
]

/**
 * 对用户输入的自定义 CSS 进行长度截断并移除不安全片段。
 */
export function sanitizeCustomCSS(raw: string): string {
  // 截断至允许的最大长度
  let out = raw.slice(0, MAX_CUSTOM_CSS_BYTES)
  // 逐条正则剔除危险 CSS 规则
  for (const re of UNSAFE_CSS_PATTERNS) {
    out = out.replace(re, '')
  }
  // 返回清洗后的 CSS 字符串
  return out
}

/**
 * 将清洗后的自定义 CSS 注入到 <head> 中的专属 <style id="sw-custom-css"> 节点；为空时移除该节点。
 */
function applyCustomCSS(css: string) {
  // 非浏览器环境（如 SSR/测试）直接跳过
  if (typeof document === 'undefined') return
  // 专属自定义样式标签 DOM ID
  const id = 'sw-custom-css'
  // 查找已存在的样式标签
  let el = document.getElementById(id) as HTMLStyleElement | null
  // 再次执行安全清洗并去除首尾空白
  const safe = sanitizeCustomCSS(css || '').trim()
  // 内容为空时移除旧标签并返回
  if (!safe) {
    el?.remove()
    return
  }
  // 标签不存在时创建并追加到 document.head
  if (!el) {
    el = document.createElement('style')
    el.id = id
    document.head.appendChild(el)
  }
  // 使用 textContent 注入，杜绝任何 HTML / 脚本标签执行
  el.textContent = safe
}

/**
 * 主题与外观偏好管理 Store。
 */
export const useThemeStore = defineStore('theme', () => {
  // 当前主题模式（dark / light / system）
  const mode = ref<ThemeMode>(readMode())
  // 当前主题预设
  const preset = ref<ThemePreset>(readPreset())
  // 读取本地存储的自定义强调色原始值
  const accentRaw = localStorage.getItem('accent_hex') || ''
  // 仅当格式合法时保留自定义强调色，否则置空以使用预设默认色
  const accentHex = ref(isSafeHex(accentRaw) ? accentRaw : '')
  // 当前界面密度
  const density = ref<ThemeDensity>(readDensity())
  // 当前等宽代码字体
  const monoFont = ref(readMonoFont())
  // 浅色模式下的 Shiki 代码高亮主题
  const shikiLight = ref(localStorage.getItem('shiki_light') || 'github-light')
  // 深色模式下的 Shiki 代码高亮主题
  const shikiDark = ref(localStorage.getItem('shiki_dark') || 'tokyo-night')
  // 启动时即对本地缓存的自定义 CSS 执行安全清洗
  const customCss = ref(sanitizeCustomCSS(localStorage.getItem('custom_css') || ''))

  // 当前操作系统是否偏好深色模式（环境不支持 matchMedia 时默认视为深色）
  const systemDark = ref(
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : true,
  )

  // 监听操作系统深浅色偏好变化，实时更新 systemDark
  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    // 媒体查询变更回调
    const onSystemChange = (event: MediaQueryListEvent) => {
      systemDark.value = event.matches
    }
    // 兼容可选链注册 change 事件监听
    mq.addEventListener?.('change', onSystemChange)
  }

  // 解析后的实际生效明暗模式（system 模式下映射为系统当前明暗结果）
  const resolvedMode = computed<'dark' | 'light'>(() => {
    // 跟随系统时依据 systemDark 映射
    if (mode.value === 'system') {
      return systemDark.value ? 'dark' : 'light'
    }
    // 显式指定的模式直接返回
    return mode.value
  })

  /**
   * 将当前主题状态写入 DOM 属性/CSS 变量、持久化到 localStorage 与 Cookie，并应用自定义 CSS。
   */
  function apply() {
    // 获取 HTML 根元素
    const root = document.documentElement
    // 写入实际明暗模式、主题预设与界面密度 data 属性
    root.setAttribute('data-mode', resolvedMode.value)
    root.setAttribute('data-preset', preset.value)
    root.setAttribute('data-density', density.value)
    // 设置全局等宽字体 CSS 变量及回退字体族
    root.style.setProperty(
      '--font-mono',
      `'${monoFont.value}', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`,
    )
    // 自定义强调色合法时覆盖主题主色及 14% 透明度的柔化背景色；否则移除覆盖恢复预设
    if (isSafeHex(accentHex.value)) {
      // 去除首尾空白
      const normalized = accentHex.value.trim()
      root.style.setProperty('--accent-primary', normalized)
      root.style.setProperty('--accent-soft', `color-mix(in srgb, ${normalized} 14%, transparent)`)
    } else {
      root.style.removeProperty('--accent-primary')
      root.style.removeProperty('--accent-soft')
    }
    // 持久化基础外观配置到 localStorage
    localStorage.setItem('mode', mode.value)
    localStorage.setItem('preset', preset.value)
    localStorage.setItem('ui_density', density.value)
    localStorage.setItem('mono_font', monoFont.value)
    // 同步模式与预设到 Cookie
    writeCookie('mode', mode.value)
    writeCookie('preset', preset.value)
    // 同步自定义强调色到 localStorage 与 Cookie（无效时清除）
    if (isSafeHex(accentHex.value)) {
      localStorage.setItem('accent_hex', accentHex.value.trim())
      writeCookie('accent_hex', accentHex.value.trim())
    } else {
      localStorage.removeItem('accent_hex')
      writeCookie('accent_hex', '')
    }
    // 清洗自定义 CSS 并回写响应式状态以保持一致性
    const safeCss = sanitizeCustomCSS(customCss.value)
    if (safeCss !== customCss.value) {
      customCss.value = safeCss
    }
    // 非空时持久化自定义 CSS，否则从 localStorage 删除
    if (safeCss.trim()) {
      localStorage.setItem('custom_css', safeCss)
    } else {
      localStorage.removeItem('custom_css')
    }
    // 将清洗后的样式注入页面
    applyCustomCSS(safeCss)
  }

  /**
   * 设置主题明暗模式。
   */
  function setMode(next: ThemeMode) {
    // 更新模式，后续由 watch 自动触发 apply
    mode.value = next
  }

  /**
   * 切换主题预设，并清空自定义强调色以使用新预设默认配色。
   */
  function setPreset(next: ThemePreset) {
    // 更新主题预设
    preset.value = next
    // 重置自定义强调色
    accentHex.value = ''
  }

  /**
   * 设置自定义强调色；传入空串表示清空覆盖，非法颜色值会被忽略。
   */
  function setAccent(hex: string) {
    // 空值时清除自定义强调色
    if (!hex) {
      accentHex.value = ''
      return
    }
    // 仅在格式为合法 6 位十六进制颜色时更新
    if (isSafeHex(hex)) {
      accentHex.value = hex.trim()
    }
  }

  /**
   * 设置界面信息密度。
   */
  function setDensity(next: ThemeDensity) {
    // 更新界面密度
    density.value = next
  }

  /**
   * 设置等宽字体（仅接受内置白名单字体名）。
   */
  function setMonoFont(next: string) {
    // 校验字体是否在白名单中
    if ((MONO_FONT_OPTIONS as readonly string[]).includes(next)) {
      monoFont.value = next
    }
  }

  /**
   * 同时更新浅色与深色模式下的 Shiki 代码高亮主题并写入 localStorage。
   */
  function setShikiThemes(light: string, dark: string) {
    // 更新响应式状态
    shikiLight.value = light
    shikiDark.value = dark
    // 立即持久化到本地存储
    localStorage.setItem('shiki_light', light)
    localStorage.setItem('shiki_dark', dark)
  }

  /**
   * 设置自定义 CSS（写入前先执行安全清洗）。
   */
  function setCustomCss(css: string) {
    customCss.value = sanitizeCustomCSS(css)
  }

  /**
   * 将当前完整主题配置序列化为带缩进的 JSON 字符串供导出备份。
   */
  function exportThemeJSON(): string {
    return JSON.stringify(
      {
        // 配置结构版本号
        version: 1,
        // 当前主题模式
        mode: mode.value,
        // 当前主题预设
        preset: preset.value,
        // 强调色（未自定义时取当前预设默认值）
        accent_hex: accentHex.value || PRESET_ACCENT[preset.value],
        // 界面密度
        density: density.value,
        // 等宽字体
        mono_font: monoFont.value,
        // 浅色 Shiki 主题
        shiki_light: shikiLight.value,
        // 深色 Shiki 主题
        shiki_dark: shikiDark.value,
        // 经安全清洗后的自定义 CSS
        custom_css: sanitizeCustomCSS(customCss.value),
      },
      null,
      2,
    )
  }

  /**
   * 从 JSON 字符串导入并应用主题配置，逐项校验合法性并返回执行结果。
   */
  function importThemeJSON(raw: string): { ok: boolean; error?: string } {
    try {
      // 解析 JSON 字符串
      const parsed = JSON.parse(raw) as Record<string, unknown>
      // 拒绝非普通对象（如 null、原始值或数组）
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return { ok: false, error: tr('common.theme.importInvalidObject') }
      }
      // 校验并应用主题模式
      if (parsed.mode === 'dark' || parsed.mode === 'light' || parsed.mode === 'system') {
        mode.value = parsed.mode
      }
      // 校验并应用主题预设
      if (parsed.preset === 'midnight' || parsed.preset === 'emerald' || parsed.preset === 'slate' || parsed.preset === 'paper') {
        preset.value = parsed.preset
      }
      // 校验并应用自定义强调色
      if (isSafeHex(parsed.accent_hex)) {
        accentHex.value = parsed.accent_hex.trim()
      }
      // 校验并应用界面密度
      if (parsed.density === 'compact' || parsed.density === 'comfortable') {
        density.value = parsed.density
      }
      // 校验并应用白名单等宽字体
      if (typeof parsed.mono_font === 'string' && (MONO_FONT_OPTIONS as readonly string[]).includes(parsed.mono_font)) {
        monoFont.value = parsed.mono_font
      }
      // 仅在浅色与深色主题名均合法时更新 Shiki 配置
      if (isSafeThemeName(parsed.shiki_light) && isSafeThemeName(parsed.shiki_dark)) {
        setShikiThemes(parsed.shiki_light, parsed.shiki_dark)
      }
      // 若包含字符串类型的自定义 CSS，则清洗后应用
      if (typeof parsed.custom_css === 'string') {
        customCss.value = sanitizeCustomCSS(parsed.custom_css)
      }
      // 立即将新配置写入 DOM 与本地持久化
      apply()
      // 返回成功标识
      return { ok: true }
    } catch {
      // JSON 解析异常时返回本地化错误提示
      return { ok: false, error: tr('common.theme.importParseFailed') }
    }
  }

  /**
   * 将当前主题偏好通过 PATCH 接口持久化到后端用户偏好设置。
   */
  async function syncToServer() {
    // 调用用户偏好更新接口提交主题字段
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
          custom_css: sanitizeCustomCSS(customCss.value),
        },
      }),
    })
  }

  /**
   * 从服务端返回的用户偏好对象中水合恢复主题设置，并立即应用到页面。
   */
  function hydrateFromPreferences(preferences: Record<string, unknown> | undefined) {
    // 提取 preferences.theme 子对象，不存在时退化为空对象
    const theme = (preferences?.theme ?? {}) as Record<string, unknown>
    // 恢复合法的主题模式
    if (theme.mode === 'dark' || theme.mode === 'light' || theme.mode === 'system') {
      mode.value = theme.mode
    }
    // 恢复合法的主题预设
    if (theme.preset === 'midnight' || theme.preset === 'emerald' || theme.preset === 'slate' || theme.preset === 'paper') {
      preset.value = theme.preset
    }
    // 若自定义强调色合法且不同于当前预设默认色，则记录为自定义值；否则清空覆盖
    if (isSafeHex(theme.accent_hex) && theme.accent_hex.toLowerCase() !== PRESET_ACCENT[preset.value].toLowerCase()) {
      accentHex.value = theme.accent_hex.trim()
    } else {
      accentHex.value = ''
    }
    // 恢复合法的界面密度
    if (theme.density === 'compact' || theme.density === 'comfortable') {
      density.value = theme.density
    }
    // 恢复白名单内的等宽字体
    if (typeof theme.mono_font === 'string' && (MONO_FONT_OPTIONS as readonly string[]).includes(theme.mono_font)) {
      monoFont.value = theme.mono_font
    }
    // 恢复合法的浅色 Shiki 主题并写入本地存储
    if (isSafeThemeName(theme.shiki_light)) {
      shikiLight.value = theme.shiki_light
      localStorage.setItem('shiki_light', theme.shiki_light)
    }
    // 恢复合法的深色 Shiki 主题并写入本地存储
    if (isSafeThemeName(theme.shiki_dark)) {
      shikiDark.value = theme.shiki_dark
      localStorage.setItem('shiki_dark', theme.shiki_dark)
    }
    // 恢复并清洗自定义 CSS
    if (typeof theme.custom_css === 'string') {
      customCss.value = sanitizeCustomCSS(theme.custom_css)
    }
    // 立即将水合后的主题应用到 DOM 与本地存储
    apply()
  }

  // 监听核心主题响应式字段变化并自动同步应用（初始化时立即执行一次）
  watch([mode, resolvedMode, preset, accentHex, density, monoFont, customCss], apply, { immediate: true })

  // 暴露主题状态、计算属性及操作方法
  return {
    mode,
    preset,
    accentHex,
    density,
    monoFont,
    shikiLight,
    shikiDark,
    customCss,
    resolvedMode,
    apply,
    setMode,
    setPreset,
    setAccent,
    setDensity,
    setMonoFont,
    setShikiThemes,
    setCustomCss,
    exportThemeJSON,
    importThemeJSON,
    syncToServer,
    hydrateFromPreferences,
  }
})
