<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Activity, Monitor, Moon, Palette, RefreshCw, Sun } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import {
  MONO_FONT_OPTIONS,
  PRESET_ACCENT,
  useThemeStore,
  type ThemeDensity,
  type ThemeMode,
  type ThemePreset,
} from '../../stores/theme'
import MarkdownPreview from '../editor/MarkdownPreview.vue'

type UsageDay = {
  day: string
  requests: number
  prompt_tokens: number
  completion_tokens: number
}

type UsageStats = {
  requests: number
  prompt_tokens: number
  completion_tokens: number
  avg_ttft_ms: number
  no_answer_count: number
  downvote_count: number
  today_tokens: number
  daily_token_cap: number
  cap_warning: boolean
  daily: UsageDay[]
}

const theme = useThemeStore()
const stats = ref<UsageStats | null>(null)
const err = ref('')
const notice = ref('')
const accentInput = ref(theme.accentHex || PRESET_ACCENT[theme.preset])
const density = ref<ThemeDensity>(theme.density)
const monoFont = ref(theme.monoFont)
const shikiLight = ref(theme.shikiLight)
const shikiDark = ref(theme.shikiDark)

const modeOptions: { id: ThemeMode; label: string; icon: typeof Sun }[] = [
  { id: 'light', label: '亮色', icon: Sun },
  { id: 'dark', label: '暗色', icon: Moon },
  { id: 'system', label: '跟随系统', icon: Monitor },
]

const presetOptions: { id: ThemePreset; label: string; desc: string; swatch: string }[] = [
  { id: 'midnight', label: '午夜蓝', desc: 'Midnight', swatch: PRESET_ACCENT.midnight },
  { id: 'emerald', label: '翡翠绿', desc: 'Emerald', swatch: PRESET_ACCENT.emerald },
  { id: 'slate', label: '岩灰', desc: 'Slate', swatch: PRESET_ACCENT.slate },
  { id: 'paper', label: '暖纸', desc: 'Paper', swatch: PRESET_ACCENT.paper },
]

const livePreviewMarkdown = computed(
  () => `\`\`\`ts
const theme = { mode: '${theme.mode}', preset: '${theme.preset}', density: '${theme.density}' }
export function greet(user: string) {
  return 'SynapWiki (' + theme.preset + ') · Hello, ' + user
}
\`\`\``,
)

const activeModeLabel = computed(() => {
  const found = modeOptions.find((m) => m.id === theme.mode)
  if (!found) return theme.mode
  if (theme.mode === 'system') return `${found.label}（当前${theme.resolvedMode === 'dark' ? '暗色' : '亮色'}）`
  return found.label
})

const activePresetLabel = computed(
  () => presetOptions.find((p) => p.id === theme.preset)?.label ?? theme.preset,
)

const maxDailyTokens = computed(() => {
  const days = stats.value?.daily ?? []
  return Math.max(1, ...days.map((d) => d.prompt_tokens + d.completion_tokens))
})

watch(
  () => [theme.accentHex, theme.preset] as const,
  ([accent, preset]) => {
    accentInput.value = accent || PRESET_ACCENT[preset]
  },
)

watch(
  () => theme.density,
  (val) => { density.value = val },
)

watch(
  () => theme.monoFont,
  (val) => { monoFont.value = val },
)

watch(
  () => [theme.shikiLight, theme.shikiDark] as const,
  ([light, dark]) => {
    shikiLight.value = light
    shikiDark.value = dark
  },
)

async function syncNotice(syncedMsg: string, localMsg: string) {
  try {
    await theme.syncToServer()
    notice.value = syncedMsg
  } catch {
    notice.value = localMsg
  }
}

async function loadUsage() {
  err.value = ''
  try {
    stats.value = await api<UsageStats>('/api/v1/ai/usage')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载用量统计失败'
  }
}

async function selectMode(next: ThemeMode) {
  theme.setMode(next)
  await syncNotice('外观模式已切换并同步', '外观模式已在本地生效')
}

async function selectPreset(next: ThemePreset) {
  theme.setPreset(next)
  accentInput.value = PRESET_ACCENT[next]
  await syncNotice('预设主题色已切换并同步', '预设主题色已在本地生效')
}

function previewAccent() {
  theme.setAccent(accentInput.value)
}

async function applyAccent() {
  theme.setAccent(accentInput.value)
  await syncNotice('强调主色已保存并同步', '强调主色已在本地生效')
}

async function resetAccent() {
  theme.setAccent('')
  accentInput.value = PRESET_ACCENT[theme.preset]
  await syncNotice('已恢复预设强调色并同步', '已恢复预设强调色（本地）')
}

async function applyTypography() {
  theme.setDensity(density.value)
  theme.setMonoFont(monoFont.value)
  await syncNotice('界面密度与等宽字体已应用并同步', '界面密度与等宽字体已在本地生效')
}

async function applyShiki() {
  theme.setShikiThemes(shikiLight.value, shikiDark.value)
  await syncNotice('代码块高亮主题已保存并同步', '代码块高亮主题已在本地生效')
}

onMounted(() => void loadUsage())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>Token 用量与外观定制</h1>
        <p class="muted">查看近 14 天 RAG 问答调用量、首字延迟与质量反馈；按个人偏好调整外观模式、预设色、密度与代码字体。</p>
      </div>
      <button type="button" class="ghost" @click="loadUsage"><RefreshCw :size="14" />刷新</button>
    </div>

    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <section class="card">
      <div class="sec-title"><Activity :size="16" /><strong>AI 调用指标</strong></div>
      <div v-if="stats" class="kpi-grid">
        <div class="kpi"><span>总回答数</span><strong>{{ stats.requests }}</strong></div>
        <div class="kpi"><span>Prompt Tokens</span><strong>{{ stats.prompt_tokens }}</strong></div>
        <div class="kpi"><span>Completion Tokens</span><strong>{{ stats.completion_tokens }}</strong></div>
        <div class="kpi"><span>平均 TTFT</span><strong>{{ stats.avg_ttft_ms }} ms</strong></div>
        <div class="kpi"><span>无依据拒答</span><strong>{{ stats.no_answer_count }}</strong></div>
        <div class="kpi"><span>点踩数</span><strong>{{ stats.downvote_count }}</strong></div>
      </div>
      <div v-if="stats && stats.daily_token_cap > 0" class="cap-box" :class="{ warn: stats.cap_warning, over: stats.today_tokens >= stats.daily_token_cap }">
        <div class="cap-row">
          <span>今日 Token 用量：<strong>{{ stats.today_tokens }}</strong> / {{ stats.daily_token_cap }}</span>
          <span v-if="stats.today_tokens >= stats.daily_token_cap">已达软上限，请留意额度消耗</span>
          <span v-else-if="stats.cap_warning">已超过 80% 软上限阈值</span>
        </div>
        <div class="track"><div class="fill cap-fill" :style="{ width: `${Math.min(100, (stats.today_tokens / stats.daily_token_cap) * 100)}%` }" /></div>
      </div>
      <div v-if="stats?.daily.length" class="bars">
        <div v-for="d in stats.daily" :key="d.day" class="bar-row">
          <span class="day">{{ d.day.slice(5) }}</span>
          <div class="track"><div class="fill" :style="{ width: `${((d.prompt_tokens + d.completion_tokens) / maxDailyTokens) * 100}%` }" /></div>
          <span class="num">{{ d.prompt_tokens + d.completion_tokens }} tok · {{ d.requests }} 次</span>
        </div>
      </div>
      <p v-else class="muted">近 14 天暂无问答记录。</p>
    </section>

    <section class="card">
      <div class="sec-title"><Palette :size="16" /><strong>外观与代码字体</strong></div>

      <div class="field-block">
        <span class="field-label">外观模式</span>
        <div class="mode-group" role="radiogroup" aria-label="外观模式">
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

      <div class="field-block">
        <span class="field-label">预设主题色</span>
        <div class="preset-grid" role="radiogroup" aria-label="预设主题色">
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
              <small>{{ p.desc }}</small>
            </span>
          </button>
        </div>
      </div>

      <div class="form-row">
        <label>强调主色（Accent）
          <div class="inline">
            <input
              v-model="accentInput"
              type="color"
              aria-label="自定义强调主色"
              @input="previewAccent"
              @change="applyAccent"
            />
            <code>{{ accentInput }}</code>
            <button type="button" class="primary" @click="applyAccent">应用</button>
            <button type="button" class="ghost" @click="resetAccent">恢复预设</button>
          </div>
        </label>
        <label>界面密度
          <select v-model="density" @change="applyTypography">
            <option value="comfortable">舒适（Comfortable）</option>
            <option value="compact">紧凑（Compact）</option>
          </select>
        </label>
        <label>代码块等宽字体
          <select v-model="monoFont" @change="applyTypography">
            <option v-for="font in MONO_FONT_OPTIONS" :key="font" :value="font">{{ font }}</option>
          </select>
        </label>
        <label>亮色 Shiki 代码主题
          <select v-model="shikiLight" @change="applyShiki">
            <option value="github-light">github-light</option>
            <option value="vitesse-light">vitesse-light</option>
            <option value="catppuccin-latte">catppuccin-latte</option>
          </select>
        </label>
        <label>暗色 Shiki 代码主题
          <select v-model="shikiDark" @change="applyShiki">
            <option value="tokyo-night">tokyo-night</option>
            <option value="github-dark">github-dark</option>
            <option value="one-dark-pro">one-dark-pro</option>
            <option value="vitesse-dark">vitesse-dark</option>
          </select>
        </label>
      </div>

      <div class="preview-box">
        <div class="preview-head">
          <div class="inline">
            <span class="preview-pill">{{ activeModeLabel }} · {{ activePresetLabel }}</span>
            <span class="muted">密度：{{ theme.density === 'compact' ? '紧凑' : '舒适' }} · 字体：<code>{{ theme.monoFont }}</code></span>
          </div>
          <button type="button" class="primary">主色按钮预览</button>
        </div>
        <MarkdownPreview :source="livePreviewMarkdown" />
      </div>
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: var(--density-gap); }
.head-row, .sec-title, .inline { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.head-row { justify-content: space-between; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: var(--density-pad); display: grid; gap: var(--density-gap); }
.field-block { display: grid; gap: 8px; }
.field-label { font-size: 12px; color: var(--text-muted); }
.mode-group { display: inline-flex; flex-wrap: wrap; gap: 6px; }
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
.mode-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
.mode-btn.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}
.preset-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(136px, 1fr)); gap: 8px; }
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
.preset-card:hover { background: var(--bg-elevated); }
.preset-card.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}
.swatch { width: 18px; height: 18px; border-radius: 999px; flex-shrink: 0; border: 2px solid var(--bg-surface); box-shadow: 0 0 0 1px var(--border-strong); }
.preset-text { display: grid; gap: 1px; line-height: 1.25; }
.preset-text strong { font-size: 13px; }
.preset-text small { font-size: 11px; color: var(--text-muted); }
.kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; }
.kpi { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; display: grid; gap: 4px; }
.kpi span { font-size: 11px; color: var(--text-muted); }
.kpi strong { font-size: 18px; }
.bars { display: grid; gap: 6px; }
.bar-row { display: grid; grid-template-columns: 48px minmax(0, 1fr) 120px; align-items: center; gap: 8px; font-size: 12px; }
.track { height: 8px; border-radius: 999px; background: var(--bg-elevated); overflow: hidden; }
.fill { height: 100%; background: var(--accent-primary); }
.cap-box { display: grid; gap: 6px; padding: 10px 12px; border-radius: 8px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); font-size: 12px; }
.cap-box.warn { border-color: var(--accent-warning); color: var(--accent-warning); }
.cap-box.over { border-color: var(--accent-danger); color: var(--accent-danger); }
.cap-row { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.cap-box.warn .cap-fill { background: var(--accent-warning); }
.cap-box.over .cap-fill { background: var(--accent-danger); }
.num { text-align: right; color: var(--text-muted); }
.form-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
.form-row label { display: grid; gap: 6px; font-size: 12px; color: var(--text-muted); }
input[type='color'] { width: 34px; height: 28px; padding: 2px; border: 1px solid var(--border-subtle); border-radius: 6px; background: var(--bg-canvas); cursor: pointer; }
select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.preview-box { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: var(--density-pad); display: grid; gap: 10px; }
.preview-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.preview-pill { display: inline-flex; align-items: center; padding: 3px 10px; border-radius: 999px; font-size: 12px; font-weight: 600; background: var(--accent-soft); color: var(--accent-primary); border: 1px solid color-mix(in srgb, var(--accent-primary) 30%, transparent); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
