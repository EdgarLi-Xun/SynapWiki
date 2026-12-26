<script setup lang="ts">
/**
 * 组件职责：设置页「外观与用量」面板，负责展示 AI 请求与 Token 统计、
 * 每日上限告警、语言与主题模式切换、预设色板/主色/排版/代码高亮配置，
 * 以及自定义 CSS 与主题 JSON 的导入导出预览。
 */
// 引入 Vue 响应式与生命周期 API。
import { computed, onMounted, ref, watch } from 'vue'
// 引入国际化翻译 Hook。
import { useI18n } from 'vue-i18n'
// 引入面板中使用的 lucide 图标组件。
import { Activity, Monitor, Moon, Palette, RefreshCw, Sun } from 'lucide-vue-next'
// 引入统一 API 请求封装与自定义错误类。
import { api, ApiClientError } from '../../lib/api'
// 引入应用支持的语言类型。
import type { AppLocale } from '../../i18n'
// 引入语言状态 Store。
import { useLocaleStore } from '../../stores/locale'
// 引入主题常量、Store 及相关联合类型。
import {
  MONO_FONT_OPTIONS,
  PRESET_ACCENT,
  useThemeStore,
  type ThemeDensity,
  type ThemeMode,
  type ThemePreset,
} from '../../stores/theme'
// 引入用于主题实时预览的 Markdown 渲染组件。
import MarkdownPreview from '../editor/MarkdownPreview.vue'

/**
 * 单日 AI 用量统计记录结构。
 */
type UsageDay = {
  /** 日期字符串（YYYY-MM-DD）。 */
  day: string
  /** 当日请求总次数。 */
  requests: number
  /** 当日消耗的输入 Token 数。 */
  prompt_tokens: number
  /** 当日消耗的输出 Token 数。 */
  completion_tokens: number
}

/**
 * AI 用量汇总统计接口返回结构。
 */
type UsageStats = {
  /** 累计请求总次数。 */
  requests: number
  /** 累计输入 Token 总数。 */
  prompt_tokens: number
  /** 累计输出 Token 总数。 */
  completion_tokens: number
  /** 平均首字延迟（毫秒）。 */
  avg_ttft_ms: number
  /** 无答案响应次数。 */
  no_answer_count: number
  /** 点踩反馈次数。 */
  downvote_count: number
  /** 今日已消耗 Token 数。 */
  today_tokens: number
  /** 每日 Token 上限（0 表示未限制）。 */
  daily_token_cap: number
  /** 是否触发每日上限预警。 */
  cap_warning: boolean
  /** 每日用量明细数组。 */
  daily: UsageDay[]
}

// 获取国际化翻译函数。
const { t } = useI18n()
// 获取主题配置 Store 实例。
const theme = useThemeStore()
// 获取界面语言 Store 实例。
const localeStore = useLocaleStore()
// 存储后端返回的 AI 用量统计数据。
const stats = ref<UsageStats | null>(null)
// 存储当前面板错误提示文案。
const err = ref('')
// 存储当前面板成功/状态提示文案。
const notice = ref('')
// 存储主色选择器当前编辑值，优先使用自定义主色，否则回退预设色。
const accentInput = ref(theme.accentHex || PRESET_ACCENT[theme.preset])
// 存储当前界面密度选项草稿值。
const density = ref<ThemeDensity>(theme.density)
// 存储当前等宽字体选项草稿值。
const monoFont = ref(theme.monoFont)
// 存储浅色模式下的 Shiki 代码高亮主题草稿值。
const shikiLight = ref(theme.shikiLight)
// 存储深色模式下的 Shiki 代码高亮主题草稿值。
const shikiDark = ref(theme.shikiDark)
// 存储自定义 CSS 文本框草稿内容。
const customCssInput = ref(theme.customCss)
// 存储导入/导出的主题 JSON 文本框内容。
const themeJsonInput = ref('')

// 界面语言可选列表（使用各语言自身名称展示）。
const languageOptions: { id: AppLocale; label: string }[] = [
  { id: 'zh-CN', label: '简体中文' },
  { id: 'en-US', label: 'English' },
]

// 主题模式选项列表（浅色、深色、跟随系统），随语言切换响应式更新文案。
const modeOptions = computed<{ id: ThemeMode; label: string; icon: typeof Sun }[]>(() => [
  { id: 'light', label: t('common.theme.light'), icon: Sun },
  { id: 'dark', label: t('common.theme.dark'), icon: Moon },
  { id: 'system', label: t('common.theme.system'), icon: Monitor },
])

// 主题预设色板选项列表，包含显示名、英文描述和主色色块。
const presetOptions = computed<{ id: ThemePreset; label: string; desc: string; swatch: string }[]>(() => [
  { id: 'midnight', label: t('common.theme.presets.midnight'), desc: 'Midnight', swatch: PRESET_ACCENT.midnight },
  { id: 'emerald', label: t('common.theme.presets.emerald'), desc: 'Emerald', swatch: PRESET_ACCENT.emerald },
  { id: 'slate', label: t('common.theme.presets.slate'), desc: 'Slate', swatch: PRESET_ACCENT.slate },
  { id: 'paper', label: t('common.theme.presets.paper'), desc: 'Paper', swatch: PRESET_ACCENT.paper },
])

// 构造动态 Markdown 代码块文本，用于实时预览当前主题与代码高亮效果。
const livePreviewMarkdown = computed(
  () => `\`\`\`ts
const theme = { mode: '${theme.mode}', preset: '${theme.preset}', density: '${theme.density}' }
export function greet(user: string) {
  return 'SynapWiki (' + theme.preset + ') · Hello, ' + user
}
\`\`\``,
)

// 计算预览头部展示的当前模式标签；跟随系统时附带实际解析出的明暗模式。
const activeModeLabel = computed(() => {
  // 在选项列表中查找当前模式对应的显示项。
  const found = modeOptions.value.find((m) => m.id === theme.mode)
  // 未匹配到选项时直接回退原始模式标识。
  if (!found) return theme.mode
  // 当处于跟随系统模式时追加解析后的浅色或深色标签。
  if (theme.mode === 'system') {
    // 根据解析模式取出对应的国际化名称。
    const resolved = theme.resolvedMode === 'dark' ? t('common.theme.dark') : t('common.theme.light')
    // 组合返回带当前解析结果的系统模式文案。
    return t('settings.usage.modeSystemCurrent', { mode: found.label, resolved })
  }
  // 普通明暗模式直接返回选项名称。
  return found.label
})

// 计算预览头部展示的当前主题预设名称，未匹配时回退原始预设 key。
const activePresetLabel = computed(
  () => presetOptions.value.find((p) => p.id === theme.preset)?.label ?? theme.preset,
)

// 计算每日柱状图归一化基数（至少为 1，避免除零）。
const maxDailyTokens = computed(() => {
  // 取出每日用量数组，未加载时为空数组。
  const days = stats.value?.daily ?? []
  // 取 1 与所有日期总 Token 数的最大值作为比例分母。
  return Math.max(1, ...days.map((d) => d.prompt_tokens + d.completion_tokens))
})

// 监听 Store 中自定义主色与预设变化，同步刷新颜色选择器输入值。
watch(
  () => [theme.accentHex, theme.preset] as const,
  ([accent, preset]) => {
    // 有自定义主色则回显自定义值，否则回退为预设主色。
    accentInput.value = accent || PRESET_ACCENT[preset]
  },
)

// 监听界面密度变化，保持本地表单选择项一致。
watch(
  () => theme.density,
  (val) => { density.value = val },
)

// 监听等宽字体变化，保持本地下拉选择项一致。
watch(
  () => theme.monoFont,
  (val) => { monoFont.value = val },
)

// 监听浅/深色代码高亮主题变化，同步本地下拉选择项。
watch(
  () => [theme.shikiLight, theme.shikiDark] as const,
  ([light, dark]) => {
    // 同步浅色高亮主题。
    shikiLight.value = light
    // 同步深色高亮主题。
    shikiDark.value = dark
  },
)

// 监听自定义 CSS 变化，保持编辑框内容与 Store 同步。
watch(
  () => theme.customCss,
  (val) => { customCssInput.value = val },
)

/**
 * 将当前主题偏好同步至服务端，并按成功或失败设置提示消息。
 * @param syncedMsg 服务端同步成功时的提示文案
 * @param localMsg 同步失败仅本地生效时的提示文案
 */
async function syncNotice(syncedMsg: string, localMsg: string) {
  try {
    // 调用 Store 方法将主题配置持久化到后端。
    await theme.syncToServer()
    // 同步成功后展示服务端已保存提示。
    notice.value = syncedMsg
  } catch {
    // 同步失败时降级展示仅本地生效提示。
    notice.value = localMsg
  }
}

/**
 * 拉取 AI 用量汇总及每日明细数据。
 */
async function loadUsage() {
  // 请求前清空上一次错误提示。
  err.value = ''
  try {
    // 请求用量统计接口并写入响应式状态。
    stats.value = await api<UsageStats>('/api/v1/ai/usage')
  } catch (e) {
    // 区分业务 API 错误与其他异常并写入错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('settings.usage.notices.loadUsageFailed')
  }
}

/**
 * 切换界面语言并尝试同步至服务端。
 * @param next 目标语言代码
 */
async function selectLanguage(next: AppLocale) {
  // 若目标语言与当前一致则忽略重复点击。
  if (localeStore.locale === next) return
  // 更新语言并触发服务端同步，返回是否同步成功。
  const synced = await localeStore.changeLocale(next, true)
  // 根据同步结果展示对应提示文案。
  notice.value = synced ? t('settings.usage.langSynced') : t('settings.usage.langLocal')
}

/**
 * 切换明暗主题模式并同步偏好。
 * @param next 目标主题模式
 */
async function selectMode(next: ThemeMode) {
  // 更新本地主题模式并立即应用样式变量。
  theme.setMode(next)
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.modeSynced'), t('settings.usage.notices.modeLocal'))
}

/**
 * 切换主题预设色板并同步偏好。
 * @param next 目标主题预设
 */
async function selectPreset(next: ThemePreset) {
  // 切换主题预设并清空自定义主色覆盖。
  theme.setPreset(next)
  // 同步更新颜色输入框为新预设的默认主色。
  accentInput.value = PRESET_ACCENT[next]
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.presetSynced'), t('settings.usage.notices.presetLocal'))
}

/**
 * 拖动取色器时实时预览主色（不触发服务端同步）。
 */
function previewAccent() {
  // 直接将输入色值应用到当前页面主题变量。
  theme.setAccent(accentInput.value)
}

/**
 * 确认应用当前自定义主色并同步至服务端。
 */
async function applyAccent() {
  // 写入自定义主色配置。
  theme.setAccent(accentInput.value)
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.accentSynced'), t('settings.usage.notices.accentLocal'))
}

/**
 * 清除自定义主色并恢复当前预设默认色值。
 */
async function resetAccent() {
  // 清空自定义主色设置。
  theme.setAccent('')
  // 将取色器回显重置为当前预设色值。
  accentInput.value = PRESET_ACCENT[theme.preset]
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.accentResetSynced'), t('settings.usage.notices.accentResetLocal'))
}

/**
 * 应用界面密度与等宽字体设置并同步至服务端。
 */
async function applyTypography() {
  // 更新界面排版密度。
  theme.setDensity(density.value)
  // 更新代码与界面等宽字体。
  theme.setMonoFont(monoFont.value)
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.typographySynced'), t('settings.usage.notices.typographyLocal'))
}

/**
 * 应用浅色与深色模式下的 Shiki 代码高亮主题并同步至服务端。
 */
async function applyShiki() {
  // 更新双模式代码高亮主题名称。
  theme.setShikiThemes(shikiLight.value, shikiDark.value)
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.shikiSynced'), t('settings.usage.notices.shikiLocal'))
}

/**
 * 应用并清洗自定义 CSS 后同步至服务端。
 */
async function applyCustomCss() {
  // 提交自定义 CSS（Store 内会执行安全过滤）。
  theme.setCustomCss(customCssInput.value)
  // 回填经过安全清洗后的实际 CSS 文本。
  customCssInput.value = theme.customCss
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.cssSynced'), t('settings.usage.notices.cssLocal'))
}

/**
 * 清空自定义 CSS 并同步至服务端。
 */
async function clearCustomCss() {
  // 将 Store 中的自定义 CSS 置空。
  theme.setCustomCss('')
  // 清空本地文本域内容。
  customCssInput.value = ''
  // 同步至服务端并更新通知栏。
  await syncNotice(t('settings.usage.notices.cssClearedSynced'), t('settings.usage.notices.cssClearedLocal'))
}

/**
 * 导出当前主题配置为 JSON 文本并触发浏览器文件下载。
 */
function handleExportTheme() {
  // 生成序列化后的主题 JSON 字符串。
  const jsonText = theme.exportThemeJSON()
  // 同步填充到 JSON 文本框便于查看或复制。
  themeJsonInput.value = jsonText
  // 封装为 JSON Blob 对象。
  const blob = new Blob([jsonText], { type: 'application/json' })
  // 生成临时下载 URL。
  const url = URL.createObjectURL(blob)
  // 创建临时锚点元素执行下载。
  const a = document.createElement('a')
  // 设置下载地址。
  a.href = url
  // 按当前预设名称生成导出文件名。
  a.download = `synapwiki-theme-${theme.preset}.json`
  // 模拟点击触发保存对话框。
  a.click()
  // 释放临时对象 URL 避免内存泄漏。
  URL.revokeObjectURL(url)
  // 提示导出已完成。
  notice.value = t('settings.usage.notices.themeExported')
}

/**
 * 解析并导入文本框中的主题 JSON 配置，成功后同步至服务端。
 */
async function handleImportTheme() {
  // 导入前清空历史错误提示。
  err.value = ''
  // 调用 Store 校验并应用 JSON 配置。
  const res = theme.importThemeJSON(themeJsonInput.value)
  // 校验失败时展示错误信息并终止后续同步。
  if (!res.ok) {
    // 优先展示校验返回的详细原因，否则回退通用失败文案。
    err.value = res.error || t('settings.usage.notices.themeImportFailed')
    return
  }
  // 导入成功后同步至服务端并展示通知。
  await syncNotice(t('settings.usage.notices.themeImportedSynced'), t('settings.usage.notices.themeImportedLocal'))
}

// 组件挂载后立即加载 AI 用量统计数据。
onMounted(() => void loadUsage())
</script>

<template>
  <!-- 外观与用量设置面板根容器 -->
  <div class="panel">
    <!-- 顶部标题说明与刷新操作按钮行 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.usage.title') }}</h1>
        <p class="muted">{{ t('settings.usage.subtitle') }}</p>
      </div>
      <button type="button" class="ghost" @click="loadUsage"><RefreshCw :size="14" />{{ t('common.actions.refresh') }}</button>
    </div>

    <!-- 错误与成功状态提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- AI 用量指标统计卡片 -->
    <section class="card">
      <div class="sec-title"><Activity :size="16" /><strong>{{ t('settings.usage.aiMetricsTitle') }}</strong></div>
      <!-- 核心 KPI 指标网格（仅在统计数据加载后显示） -->
      <div v-if="stats" class="kpi-grid">
        <div class="kpi"><span>{{ t('settings.usage.totalRequests') }}</span><strong>{{ stats.requests }}</strong></div>
        <div class="kpi"><span>Prompt Tokens</span><strong>{{ stats.prompt_tokens }}</strong></div>
        <div class="kpi"><span>Completion Tokens</span><strong>{{ stats.completion_tokens }}</strong></div>
        <div class="kpi"><span>{{ t('settings.usage.avgTtft') }}</span><strong>{{ stats.avg_ttft_ms }} ms</strong></div>
        <div class="kpi"><span>{{ t('settings.usage.noAnswerCount') }}</span><strong>{{ stats.no_answer_count }}</strong></div>
        <div class="kpi"><span>{{ t('settings.usage.downvoteCount') }}</span><strong>{{ stats.downvote_count }}</strong></div>
      </div>
      <!-- 今日 Token 配额进度条与预警状态（仅配置了日上限时显示） -->
      <div v-if="stats && stats.daily_token_cap > 0" class="cap-box" :class="{ warn: stats.cap_warning, over: stats.today_tokens >= stats.daily_token_cap }">
        <div class="cap-row">
          <span>{{ t('settings.usage.todayTokensPrefix') }}<strong>{{ stats.today_tokens }}</strong> / {{ stats.daily_token_cap }}</span>
          <span v-if="stats.today_tokens >= stats.daily_token_cap">{{ t('settings.usage.capReached') }}</span>
          <span v-else-if="stats.cap_warning">{{ t('settings.usage.capWarning') }}</span>
        </div>
        <div class="track"><div class="fill cap-fill" :style="{ width: `${Math.min(100, (stats.today_tokens / stats.daily_token_cap) * 100)}%` }" /></div>
      </div>
      <!-- 每日 Token 消耗柱状图与无数据空态提示 -->
      <div v-if="stats?.daily.length" class="bars">
        <div v-for="d in stats.daily" :key="d.day" class="bar-row">
          <span class="day">{{ d.day.slice(5) }}</span>
          <div class="track"><div class="fill" :style="{ width: `${((d.prompt_tokens + d.completion_tokens) / maxDailyTokens) * 100}%` }" /></div>
          <span class="num">{{ t('settings.usage.dailyBarMeta', { tokens: d.prompt_tokens + d.completion_tokens, requests: d.requests }) }}</span>
        </div>
      </div>
      <p v-else class="muted">{{ t('settings.usage.emptyDaily') }}</p>
    </section>

    <!-- 外观与主题配置卡片 -->
    <section class="card">
      <div class="sec-title"><Palette :size="16" /><strong>{{ t('settings.usage.appearanceTitle') }}</strong></div>

      <!-- 界面语言单选按钮组 -->
      <div class="field-block">
        <span class="field-label">{{ t('settings.usage.langLabel') }}</span>
        <div class="mode-group" role="radiogroup" :aria-label="t('settings.usage.langLabel')">
          <button
            v-for="opt in languageOptions"
            :key="opt.id"
            type="button"
            class="mode-btn"
            :class="{ active: localeStore.locale === opt.id }"
            :aria-pressed="localeStore.locale === opt.id"
            @click="selectLanguage(opt.id)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <!-- 主题明暗模式单选按钮组 -->
      <div class="field-block">
        <span class="field-label">{{ t('settings.usage.modeLabel') }}</span>
        <div class="mode-group" role="radiogroup" :aria-label="t('settings.usage.modeLabel')">
          <button
            v-for="opt in modeOptions"
            :key="opt.id"
            type="button"
            class="mode-btn"
            :class="{ active: theme.mode === opt.id }"
            :aria-pressed="theme.mode === opt.id"
            @click="selectMode(opt.id)"
          >
            <component :is="opt.icon" :size="14" />
            {{ opt.label }}
          </button>
        </div>
      </div>

      <!-- 主题预设色板网格 -->
      <div class="field-block">
        <span class="field-label">{{ t('settings.usage.presetLabel') }}</span>
        <div class="preset-grid" role="radiogroup" :aria-label="t('settings.usage.presetLabel')">
          <button
            v-for="p in presetOptions"
            :key="p.id"
            type="button"
            class="preset-card"
            :class="{ active: theme.preset === p.id && !theme.accentHex }"
            :aria-pressed="theme.preset === p.id && !theme.accentHex"
            @click="selectPreset(p.id)"
          >
            <span class="swatch" :style="{ background: p.swatch }" />
            <span class="preset-text">
              <strong>{{ p.label }}</strong>
              <small v-if="p.label.toLowerCase() !== p.desc.toLowerCase()">{{ p.desc }}</small>
            </span>
          </button>
        </div>
      </div>

      <!-- 主色、界面密度、等宽字体及代码高亮主题表单行 -->
      <div class="form-row">
        <!-- 主色取色器及应用/重置按钮组 -->
        <label>{{ t('settings.usage.accentLabel') }}
          <div class="inline">
            <input
              v-model="accentInput"
              type="color"
              :aria-label="t('settings.usage.accentAria')"
              @input="previewAccent"
              @change="applyAccent"
            />
            <code>{{ accentInput }}</code>
            <button type="button" class="primary" @click="applyAccent">{{ t('common.actions.apply') }}</button>
            <button type="button" class="ghost" @click="resetAccent">{{ t('settings.usage.resetPreset') }}</button>
          </div>
        </label>
        <!-- 界面显示密度下拉框 -->
        <label>{{ t('settings.usage.densityLabel') }}
          <select v-model="density" @change="applyTypography">
            <option value="comfortable">{{ t('settings.usage.densityComfortable') }}</option>
            <option value="compact">{{ t('settings.usage.densityCompact') }}</option>
          </select>
        </label>
        <!-- 等宽字体下拉框 -->
        <label>{{ t('settings.usage.monoFontLabel') }}
          <select v-model="monoFont" @change="applyTypography">
            <option v-for="font in MONO_FONT_OPTIONS" :key="font" :value="font">{{ font }}</option>
          </select>
        </label>
        <!-- 浅色模式代码高亮主题下拉框 -->
        <label>{{ t('settings.usage.shikiLightLabel') }}
          <select v-model="shikiLight" @change="applyShiki">
            <option value="github-light">github-light</option>
            <option value="vitesse-light">vitesse-light</option>
            <option value="catppuccin-latte">catppuccin-latte</option>
          </select>
        </label>
        <!-- 深色模式代码高亮主题下拉框 -->
        <label>{{ t('settings.usage.shikiDarkLabel') }}
          <select v-model="shikiDark" @change="applyShiki">
            <option value="tokyo-night">tokyo-night</option>
            <option value="github-dark">github-dark</option>
            <option value="one-dark-pro">one-dark-pro</option>
            <option value="vitesse-dark">vitesse-dark</option>
          </select>
        </label>
      </div>

      <!-- 当前主题与代码块实时预览区 -->
      <div class="preview-box">
        <div class="preview-head">
          <div class="inline">
            <span class="preview-pill">{{ activeModeLabel }} · {{ activePresetLabel }}</span>
            <span class="muted">{{ t('settings.usage.previewMetaDensity', { density: theme.density === 'compact' ? t('settings.usage.densityShortCompact') : t('settings.usage.densityShortComfortable') }) }} · {{ t('settings.usage.previewMetaFont') }}<code>{{ theme.monoFont }}</code></span>
          </div>
          <button type="button" class="primary">{{ t('settings.usage.previewBtn') }}</button>
        </div>
        <MarkdownPreview :source="livePreviewMarkdown" />
      </div>
    </section>

    <!-- 高级自定义 CSS 与主题 JSON 导入导出卡片 -->
    <section class="card">
      <div class="sec-title"><strong>{{ t('settings.usage.customThemeTitle') }}</strong></div>
      <p class="muted">{{ t('settings.usage.customThemeDescPart1') }} <code>@import</code>{{ t('settings.usage.customThemeDescPart2') }} <code>url()</code>{{ t('settings.usage.customThemeDescPart3') }} <code>expression()</code> {{ t('settings.usage.customThemeDescPart4') }}</p>
      <!-- 自定义 CSS 编辑区与操作按钮组 -->
      <div class="field-block">
        <span class="field-label">{{ t('settings.usage.customCssLabel') }}</span>
        <textarea v-model="customCssInput" rows="4" class="css-area" :placeholder="t('settings.usage.customCssPlaceholder')" />
        <div class="inline">
          <button type="button" class="primary" @click="applyCustomCss">{{ t('settings.usage.applyCss') }}</button>
          <button type="button" class="ghost" @click="clearCustomCss">{{ t('settings.usage.clearCss') }}</button>
        </div>
      </div>
      <!-- 主题 JSON 导入导出编辑区与按钮组 -->
      <div class="field-block">
        <span class="field-label">{{ t('settings.usage.themeJsonLabel') }}</span>
        <textarea v-model="themeJsonInput" rows="5" class="css-area" :placeholder="t('settings.usage.themeJsonPlaceholder')" />
        <div class="inline">
          <button type="button" class="ghost" @click="handleExportTheme">{{ t('settings.usage.exportThemeJson') }}</button>
          <button type="button" class="primary" :disabled="!themeJsonInput.trim()" @click="handleImportTheme">{{ t('settings.usage.importThemeJson') }}</button>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* 面板根布局：纵向网格，间距随当前密度变量动态变化 */
.panel { display: grid; gap: var(--density-gap); }
/* 自定义 CSS / JSON 文本域：等宽字体并允许纵向拉伸 */
.css-area { width: 100%; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-family: var(--font-mono); font-size: 12px; box-sizing: border-box; resize: vertical; }
/* 通用水平弹性行：用于头部、区块标题及内联控件组 */
.head-row, .sec-title, .inline { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
/* 顶部标题与刷新按钮两端对齐 */
.head-row { justify-content: space-between; }
/* 面板主标题排版 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 次要说明文字样式 */
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
/* 通用卡片容器：内边距与间距随密度变量联动 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: var(--density-pad); display: grid; gap: var(--density-gap); }
/* 表单字段块与标签样式 */
.field-block { display: grid; gap: 8px; }
.field-label { font-size: 12px; color: var(--text-muted); }
/* 语言与主题模式单选按钮组 */
.mode-group { display: inline-flex; flex-wrap: wrap; gap: 6px; }
/* 单选按钮基础样式与平滑过渡 */
.mode-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  border-radius: 8px;
  padding: 7px 14px;
  font-size: 13px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}
/* 单选按钮悬停高亮态 */
.mode-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 单选按钮激活态：主色描边与浅底色 */
.mode-btn.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}
/* 主题预设网格：自适应多列排列 */
.preset-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(136px, 1fr)); gap: 8px; }
/* 单个主题预设卡片样式 */
.preset-card {
  display: flex;
  align-items: center;
  gap: 10px;
  text-align: left;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 10px;
  padding: 9px 12px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}
/* 预设卡片悬停与激活态 */
.preset-card:hover { background: var(--bg-elevated); }
.preset-card.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}
/* 圆形主色色块指示器 */
.swatch { width: 18px; height: 18px; border-radius: 999px; flex-shrink: 0; border: 2px solid var(--bg-surface); box-shadow: 0 0 0 1px var(--border-strong); }
/* 预设名称与英文副标题堆叠 */
.preset-text { display: grid; gap: 1px; line-height: 1.25; }
.preset-text strong { font-size: 13px; }
.preset-text small { font-size: 11px; color: var(--text-muted); }
/* KPI 指标卡片自适应网格 */
.kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; }
/* 单个 KPI 指标项 */
.kpi { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; display: grid; gap: 4px; }
.kpi span { font-size: 11px; color: var(--text-muted); }
.kpi strong { font-size: 18px; }
/* 每日 Token 柱状图列表与三列对齐行 */
.bars { display: grid; gap: 6px; }
.bar-row { display: grid; grid-template-columns: 48px minmax(0, 1fr) 120px; align-items: center; gap: 8px; font-size: 12px; }
/* 进度条轨道与填充条 */
.track { height: 8px; border-radius: 999px; background: var(--bg-elevated); overflow: hidden; }
.fill { height: 100%; background: var(--accent-primary); }
/* 每日上限配额卡片及预警/超限配色变体 */
.cap-box { display: grid; gap: 6px; padding: 10px 12px; border-radius: 8px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); font-size: 12px; }
.cap-box.warn { border-color: var(--accent-warning); color: var(--accent-warning); }
.cap-box.over { border-color: var(--accent-danger); color: var(--accent-danger); }
.cap-row { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.cap-box.warn .cap-fill { background: var(--accent-warning); }
.cap-box.over .cap-fill { background: var(--accent-danger); }
/* 柱状图右侧数值列右对齐 */
.num { text-align: right; color: var(--text-muted); }
/* 排版与高亮表单行：自适应网格布局 */
.form-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
.form-row label { display: grid; gap: 6px; font-size: 12px; color: var(--text-muted); }
/* 颜色选择器与下拉框控件样式 */
input[type='color'] { width: 34px; height: 28px; padding: 2px; border: 1px solid var(--border-subtle); border-radius: 6px; background: var(--bg-canvas); cursor: pointer; }
select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
/* 主题实时预览盒及头部状态胶囊 */
.preview-box { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: var(--density-pad); display: grid; gap: 10px; }
.preview-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.preview-pill { display: inline-flex; align-items: center; padding: 3px 10px; border-radius: 999px; font-size: 12px; font-weight: 600; background: var(--accent-soft); color: var(--accent-primary); border: 1px solid color-mix(in srgb, var(--accent-primary) 30%, transparent); }
/* 主按钮与幽灵按钮样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
/* 错误与成功提示横幅 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
