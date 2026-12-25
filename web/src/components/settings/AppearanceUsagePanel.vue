<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Activity, Palette, RefreshCw } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useThemeStore } from '../../stores/theme'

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
const accentInput = ref(theme.accentHex || '#3B82F6')
const density = ref(localStorage.getItem('ui_density') || 'comfortable')
const monoFont = ref(localStorage.getItem('mono_font') || 'JetBrains Mono')
const shikiLight = ref(theme.shikiLight)
const shikiDark = ref(theme.shikiDark)

const maxDailyTokens = computed(() => {
  const days = stats.value?.daily ?? []
  return Math.max(1, ...days.map((d) => d.prompt_tokens + d.completion_tokens))
})

async function loadUsage() {
  err.value = ''
  try {
    stats.value = await api<UsageStats>('/api/v1/ai/usage')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载用量统计失败'
  }
}

async function applyAccent() {
  theme.setAccent(accentInput.value)
  try {
    await theme.syncToServer()
    notice.value = '强调主色已保存并同步'
  } catch {
    notice.value = '强调主色已在本地生效'
  }
}

function resetAccent() {
  theme.setAccent('')
  accentInput.value = '#3B82F6'
  notice.value = '已恢复预设强调色'
}

function applyTypography() {
  localStorage.setItem('ui_density', density.value)
  localStorage.setItem('mono_font', monoFont.value)
  document.documentElement.setAttribute('data-density', density.value)
  document.documentElement.style.setProperty('--font-mono', `'${monoFont.value}', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`)
  notice.value = '界面密度与等宽字体已应用'
}

async function applyShiki() {
  theme.setShikiThemes(shikiLight.value, shikiDark.value)
  try {
    await theme.syncToServer()
    notice.value = '代码块高亮主题已保存并同步'
  } catch {
    notice.value = '代码块高亮主题已在本地生效'
  }
}

onMounted(() => void loadUsage())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>Token 用量与外观定制</h1>
        <p class="muted">查看近 14 天 RAG 问答调用量、首字延迟与质量反馈；按个人偏好调整主色、密度与等宽字体。</p>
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
      <div class="form-row">
        <label>强调主色（Accent）
          <div class="inline">
            <input v-model="accentInput" type="color" />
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
            <option value="JetBrains Mono">JetBrains Mono</option>
            <option value="Fira Code">Fira Code</option>
            <option value="Cascadia Code">Cascadia Code</option>
            <option value="Source Code Pro">Source Code Pro</option>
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
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .sec-title, .inline { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.head-row { justify-content: space-between; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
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
.cap-box.over { border-color: #f87171; color: #f87171; }
.cap-row { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.cap-box.warn .cap-fill { background: var(--accent-warning); }
.cap-box.over .cap-fill { background: #f87171; }
.num { text-align: right; color: var(--text-muted); }
.form-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
.form-row label { display: grid; gap: 6px; font-size: 12px; color: var(--text-muted); }
select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>