<script setup lang="ts">
/**
 * 全局命令面板与混合检索弹窗组件
 * 支持文档全文/混合检索、空间与类型筛选、AI 检索概览、代码片段检索及发起文档需求
 */
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Bot, FilePlus2, FileText, Loader2, Search, Sparkles, Terminal, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { formatHeadingPath, formatSnippet } from '../../lib/ragDisplay'
import { postSSE } from '../../lib/sse'
import { useEscapeLayer } from '../ui/dialog'

/** 命令行/代码片段命中项 */
type SnippetHit = {
  /** 片段唯一标识 */
  id: string
  /** 片段标题 */
  title: string
  /** 片段所属语言或 shell 类型 */
  language: string
  /** 可复制的命令模板正文 */
  command_template: string
}

/** 文档检索命中项 */
export type SearchHit = {
  /** 命中的文档分块标识 */
  chunk_id: string
  /** 所属文档唯一标识 */
  doc_id: string
  /** 所属空间唯一标识 */
  space_id: string
  /** 所属空间 URL slug */
  space_slug: string
  /** 所属空间显示名称 */
  space_name: string
  /** 文档标题 */
  title: string
  /** 文档类型（如 rfc、tech_doc、faq、blog） */
  doc_type: string
  /** 命中分块的标题路径 */
  heading_path: string
  /** 命中文本摘要片段 */
  snippet: string
  /** 检索相关性得分 */
  score: number
  /** 文档是否带有过期警告标记 */
  stale_warning: boolean
}

/** 检索接口响应结构 */
type SearchResult = {
  /** 命中文档分块列表 */
  items: SearchHit[]
  /** 实际执行的检索模式：混合或纯词法 */
  mode: 'hybrid' | 'lexical'
  /** 是否发生了检索降级（例如向量服务不可用） */
  degraded: boolean
  /** 检索降级原因提示文案（仅降级时返回） */
  degrade_reason?: string
}

/** 组件入参：控制弹窗开关与当前上下文空间 */
const props = defineProps<{
  /** 弹窗是否打开 */
  open: boolean
  /** 当前所在空间标识；为空时禁用“仅当前空间”与文档需求按钮 */
  currentSpaceId?: string
}>()
/** 组件事件定义 */
const emit = defineEmits<{
  /** 关闭命令面板 */
  close: []
  /** 选中某条文档命中结果 */
  select: [hit: SearchHit]
  /** 将当前查询词转交给 AI 助手继续提问 */
  ask: [query: string]
}>()

// 国际化翻译函数
const { t } = useI18n()
// 搜索输入框 DOM 引用，用于弹窗打开后自动聚焦
const inputRef = ref<HTMLInputElement | null>(null)
// 当前检索关键词
const query = ref('')
// 检索模式：'hybrid' 混合检索 | 'lexical' 词法检索
const mode = ref<'hybrid' | 'lexical'>('hybrid')
// 文档类型筛选值，空字符串表示全部类型
const docTypeFilter = ref('')
// 是否仅限定在当前空间内检索
const onlyCurrentSpace = ref(false)
// 检索请求进行中标志
const loading = ref(false)
// 错误提示文本（检索、AI 概览或文档需求失败时写入）
const error = ref('')
// 发起文档需求成功后的提示文本
const requestNotice = ref('')
// 发起文档需求请求进行中标志
const requestBusy = ref(false)
// 最近一次文档检索结果
const result = ref<SearchResult | null>(null)
// 命中的命令/代码片段列表（最多展示 5 条）
const snippetHits = ref<SnippetHit[]>([])
// 当前键盘高亮的文档命中索引
const activeIndex = ref(0)
// AI 检索概览流式累积内容
const aiOverview = ref('')
// AI 检索概览生成中标志
const aiOverviewBusy = ref(false)
// 进行中的 AI 概览 SSE 中止控制器
let aiOverviewAbort: AbortController | null = null
// 输入与筛选条件变更的防抖定时器句柄
let debounceTimer: number | null = null

/**
 * 基于当前前 6 条文档命中结果流式生成 AI 检索概览
 */
async function runAIOverview() {
  // 提取命中列表，空结果或正在生成时直接跳过
  const hits = result.value?.items ?? []
  if (!hits.length || aiOverviewBusy.value) return
  // 中止上一轮尚未结束的流式请求并新建控制器
  aiOverviewAbort?.abort()
  aiOverviewAbort = new AbortController()
  // 清空旧概览并进入生成态
  aiOverview.value = ''
  aiOverviewBusy.value = true
  try {
    // 选取前 6 条命中拼装编号上下文，控制提示词长度
    const contextText = hits
      .slice(0, 6)
      .map((h, i) => `[${i + 1}] ${h.title} (${formatHeadingPath(h.heading_path)}): ${formatSnippet(h.snippet, h.heading_path)}`)
      .join('\n')
    // 发起 SSE 流式 summarize 请求并将增量文本追加到 aiOverview
    await postSSE(
      '/api/v1/ai/assist',
      { action: 'summarize', selection_md: t('workspace.palette.aiOverviewPrompt', { query: query.value.trim(), context: contextText }) },
      ({ event, data }) => {
        // 仅处理 delta 增量事件
        if (event === 'delta') {
          const payload = data as { content?: string }
          // 若存在增量内容则拼接显示
          if (payload?.content) aiOverview.value += payload.content
        }
      },
      aiOverviewAbort.signal,
    )
  } catch (err) {
    // 忽略主动 abort 引发的中止异常，其余错误写入提示条
    if ((err as Error)?.name !== 'AbortError') {
      error.value = err instanceof ApiClientError ? err.message : t('workspace.palette.aiOverviewFailed')
    }
  } finally {
    // 无论成功或失败均复位生成状态与中止控制器
    aiOverviewBusy.value = false
    aiOverviewAbort = null
  }
}

/**
 * 对文本执行 HTML 实体转义，防止 v-html 高亮渲染时注入脚本
 */
function escapeHtml(text: string) {
  // 将五类特殊字符映射为对应的 HTML 实体
  return text.replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch] || ch))
}

/**
 * 在安全转义后的摘要中用 <mark> 标签高亮查询词
 */
function highlightSnippet(snippet: string, q: string) {
  // 先转义原始摘要文本保证 HTML 安全
  const safe = escapeHtml(snippet)
  // 拆分查询词，过滤单字符噪声并最多保留 6 个词项
  const terms = q
    .trim()
    .split(/\s+/)
    .filter((t) => t.length >= 2)
    .slice(0, 6)
  // 无有效高亮词时直接返回转义文本
  if (!terms.length) return safe
  // 对每个词项先转义 HTML 再转义正则元字符，构造大小写不敏感匹配模式
  const pattern = terms.map((t) => escapeHtml(t).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')
  // 将命中片段包裹 <mark> 高亮标签
  return safe.replace(new RegExp(`(${pattern})`, 'gi'), '<mark>$1</mark>')
}

/**
 * 并行执行文档检索与代码片段检索
 */
async function runSearch() {
  // 去除首尾空白；为空时重置结果与各类提示
  const trimmed = query.value.trim()
  if (!trimmed) {
    result.value = null
    snippetHits.value = []
    error.value = ''
    requestNotice.value = ''
    return
  }
  // 进入加载状态，清空旧错误/通知/AI 概览并中止上轮概览流
  loading.value = true
  error.value = ''
  requestNotice.value = ''
  aiOverview.value = ''
  aiOverviewAbort?.abort()
  try {
    // 并行拉取文档检索结果和最多 5 条代码片段，片段接口失败时降级为空数组
    const [res, snips] = await Promise.all([
      api<SearchResult>('/api/v1/search', {
        method: 'POST',
        body: JSON.stringify({
          query: trimmed,
          mode: mode.value,
          // 勾选“仅当前空间”且具备空间 ID 时追加空间过滤
          space_ids: onlyCurrentSpace.value && props.currentSpaceId ? [props.currentSpaceId] : undefined,
          // 选中具体文档类型时追加类型过滤
          doc_types: docTypeFilter.value ? [docTypeFilter.value] : undefined,
          limit: 15,
        }),
      }),
      api<SnippetHit[]>(`/api/v1/snippets?q=${encodeURIComponent(trimmed)}`).catch(() => []),
    ])
    // 写入文档结果、截取前 5 条片段并将高亮索引复位到首项
    result.value = res
    snippetHits.value = snips.slice(0, 5)
    activeIndex.value = 0
  } catch (err) {
    // 区分业务 API 错误与未知异常，写入错误提示
    error.value = err instanceof ApiClientError ? err.message : t('workspace.palette.searchFailed')
  } finally {
    // 结束加载状态
    loading.value = false
  }
}

// 监听弹窗打开状态，打开后等待 DOM 挂载并自动聚焦输入框
watch(
  () => props.open,
  async (val) => {
    if (val) {
      await nextTick()
      inputRef.value?.focus()
    }
  },
)

// 监听查询词与筛选条件变化，使用 220ms 防抖触发检索
watch([query, mode, docTypeFilter, onlyCurrentSpace], () => {
  // 清除尚未触发的旧定时器
  if (debounceTimer) window.clearTimeout(debounceTimer)
  // 重新调度检索任务
  debounceTimer = window.setTimeout(() => void runSearch(), 220)
})

// 注册层级式 Escape 键监听（优先级 100），关闭当前命令面板
useEscapeLayer(() => props.open, () => emit('close'), 100)

/**
 * 处理面板内方向键切换命中项与回车打开选中文档
 */
function onKeydown(event: KeyboardEvent) {
  // 读取当前文档命中列表
  const items = result.value?.items ?? []
  if (event.key === 'ArrowDown' && items.length) {
    // 向下循环移动高亮索引
    event.preventDefault()
    activeIndex.value = (activeIndex.value + 1) % items.length
  } else if (event.key === 'ArrowUp' && items.length) {
    // 向上循环移动高亮索引
    event.preventDefault()
    activeIndex.value = (activeIndex.value - 1 + items.length) % items.length
  } else if (event.key === 'Enter' && items[activeIndex.value]) {
    // 回车确认选中当前高亮文档并关闭弹窗
    event.preventDefault()
    emit('select', items[activeIndex.value])
    emit('close')
  }
}

/**
 * 将当前非空查询词转交给 AI 问答并关闭面板
 */
function askWithAI() {
  // 校验查询词非空
  const q = query.value.trim()
  if (!q) return
  // 上抛提问事件并关闭弹窗
  emit('ask', q)
  emit('close')
}

/**
 * 以当前查询词在当前空间下创建一条待补文档需求
 */
async function createDocRequest() {
  // 校验查询词、当前空间 ID 且避免重复提交
  const q = query.value.trim()
  if (!q || !props.currentSpaceId || requestBusy.value) return
  // 进入提交态并清空旧提示
  requestBusy.value = true
  error.value = ''
  requestNotice.value = ''
  try {
    // 调用文档需求创建接口
    await api(`/api/v1/spaces/${props.currentSpaceId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: q, description: t('workspace.palette.requestDesc', { query: q }) }),
    })
    // 展示创建成功提示
    requestNotice.value = t('workspace.palette.requestCreated', { query: q })
  } catch (err) {
    // 展示后端错误信息或通用失败文案
    error.value = err instanceof ApiClientError ? err.message : t('workspace.palette.requestFailed')
  } finally {
    // 解除提交锁定态
    requestBusy.value = false
  }
}

/**
 * 复制命中的命令/代码片段，上报使用计数并关闭面板
 */
function copySnippetHit(s: SnippetHit) {
  // 尝试写入系统剪贴板
  void navigator.clipboard?.writeText(s.command_template)
  // 异步上报片段使用次数，忽略统计请求失败
  void api(`/api/v1/snippets/${s.id}/use`, { method: 'POST' }).catch(() => {})
  // 关闭命令面板
  emit('close')
}
</script>

<template>
  <!-- 挂载到 body 顶层以规避局部层叠上下文裁切 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="palette-mask" @click.self="emit('close')" @keydown="onKeydown">
        <!-- 命令面板对话框主体 -->
        <div class="palette" role="dialog" aria-modal="true" :aria-label="t('workspace.palette.ariaLabel')">
          <!-- 顶部搜索输入栏与加载/关闭控件 -->
          <div class="palette-head">
            <Search :size="17" class="muted-icon" />
            <input
              ref="inputRef"
              v-model="query"
              :placeholder="t('workspace.palette.placeholder')"
            />
            <Loader2 v-if="loading" :size="15" class="spin muted-icon" />
            <button type="button" class="icon-btn" :title="t('workspace.palette.closeTitle')" :aria-label="t('common.actions.close')" @click="emit('close')">
              <X :size="15" />
            </button>
          </div>

        <!-- 检索模式切换、空间范围、文档类型筛选与 AI 概览触发栏 -->
        <div class="palette-filters">
          <button type="button" :class="{ active: mode === 'hybrid' }" @click="mode = 'hybrid'">{{ t('workspace.palette.modeHybrid') }}</button>
          <button type="button" :class="{ active: mode === 'lexical' }" @click="mode = 'lexical'">{{ t('workspace.palette.modeLexical') }}</button>
          <button type="button" :class="{ active: onlyCurrentSpace }" :disabled="!currentSpaceId" @click="onlyCurrentSpace = !onlyCurrentSpace">{{ t('workspace.palette.onlyCurrentSpace') }}</button>
          <select v-model="docTypeFilter">
            <option value="">{{ t('workspace.palette.allTypes') }}</option>
            <option value="rfc">{{ t('workspace.palette.typeRfc') }}</option>
            <option value="tech_doc">{{ t('workspace.palette.typeTechDoc') }}</option>
            <option value="faq">{{ t('workspace.palette.typeFaq') }}</option>
            <option value="blog">{{ t('workspace.palette.typeBlog') }}</option>
            <option value="mindmap">{{ t('workspace.palette.typeMindmap') }}</option>
            <option value="flowchart">{{ t('workspace.palette.typeFlowchart') }}</option>
          </select>
          <button
            v-if="result?.items.length"
            type="button"
            class="ai-overview-btn"
            :disabled="aiOverviewBusy"
            @click="runAIOverview"
          >
            <Sparkles :size="12" />
            {{ aiOverviewBusy ? t('workspace.palette.aiOverviewBusy') : t('workspace.palette.aiOverview') }}
          </button>
        </div>

        <!-- 检索降级提示与错误提示栏 -->
        <p v-if="result?.degraded" class="degrade-tip">{{ result.degrade_reason }}</p>
        <p v-if="error" class="err-tip">{{ error }}</p>

        <!-- 可滚动的检索结果区域 -->
        <div class="palette-body">
          <!-- AI 检索概览卡片 -->
          <section v-if="aiOverview || aiOverviewBusy" class="ai-overview-card">
            <div class="ai-ov-head"><Sparkles :size="12" /><strong>{{ t('workspace.palette.aiOverviewTitle') }}</strong></div>
            <p>{{ aiOverview || t('workspace.palette.aiOverviewLoading') }}</p>
          </section>
          <!-- 空输入引导态与无结果兜底态 -->
          <div v-if="!query.trim()" class="hint-empty">
            {{ t('workspace.palette.emptyHint') }}
          </div>
          <div v-else-if="result && !result.items.length && !loading" class="hint-empty">
            <!-- 无命中提示与 AI 提问/新建文档需求按钮组 -->
            <p>{{ t('workspace.palette.noResults') }}</p>
            <div style="display:flex;gap:8px;flex-wrap:wrap;justify-content:center">
              <button type="button" class="ask-btn" @click="askWithAI">
                <Bot :size="14" />
                {{ t('workspace.palette.askAi', { query: query.trim() }) }}
              </button>
              <button v-if="currentSpaceId" type="button" class="ask-btn" :disabled="requestBusy" @click="createDocRequest">
                <FilePlus2 :size="14" />
                {{ requestBusy ? t('common.actions.submitting') : t('workspace.palette.requestDoc', { query: query.trim() }) }}
              </button>
            </div>
            <!-- 文档需求提交成功反馈 -->
            <p v-if="requestNotice" style="color:var(--accent-success);margin:0">{{ requestNotice }}</p>
          </div>
          <!-- 文档命中列表 -->
          <button
            v-for="(item, idx) in result?.items ?? []"
            :key="item.chunk_id"
            type="button"
            class="hit-row"
            :class="{ active: idx === activeIndex }"
            @mouseenter="activeIndex = idx"
            @click="emit('select', item); emit('close')"
          >
            <!-- 命中标题、空间徽标、过期警告与分数 -->
            <div class="hit-head">
              <FileText :size="14" />
              <strong>{{ item.title }}</strong>
              <span class="hit-space">{{ item.space_name }}</span>
              <span v-if="item.stale_warning" class="hit-stale">{{ t('workspace.palette.staleBadge') }}</span>
              <span class="hit-score">{{ item.score.toFixed(2) }}</span>
            </div>
            <!-- 命中章节路径与高亮摘要 -->
            <p v-if="formatHeadingPath(item.heading_path)" class="hit-path">{{ formatHeadingPath(item.heading_path) }}</p>
            <p class="hit-snippet" v-html="highlightSnippet(formatSnippet(item.snippet, item.heading_path), query)" />
          </button>
          <!-- 命令/代码片段命中分组 -->
          <template v-if="snippetHits.length">
            <div class="hit-path" style="padding:6px 12px 2px">{{ t('workspace.palette.snippetsHeading') }}</div>
            <button
              v-for="sn in snippetHits"
              :key="sn.id"
              type="button"
              class="hit-row"
              @click="copySnippetHit(sn)"
            >
              <!-- 片段标题与语言徽标 -->
              <div class="hit-head">
                <Terminal :size="13" />
                <strong>{{ sn.title }}</strong>
                <span class="hit-space">{{ sn.language }}</span>
              </div>
              <p class="hit-path">{{ sn.command_template }}</p>
            </button>
          </template>
        </div>

        <!-- 底部快捷提示与 AI 汇总入口 -->
        <div v-if="query.trim()" class="palette-foot">
          <span>{{ t('workspace.palette.footerHint') }}</span>
          <button type="button" class="ask-link" @click="askWithAI">
            <Bot :size="13" />
            {{ t('workspace.palette.askSummarize') }}
          </button>
        </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 弹窗遮罩与居中定位 */
.palette-mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: start center; padding: 10vh 16px 16px; }
/* 命令面板主体容器 */
.palette { width: min(680px, 100%); max-height: 76vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; display: grid; grid-template-rows: auto auto auto minmax(0, 1fr) auto; overflow: hidden; box-shadow: var(--shadow-lg); }
/* 顶部搜索栏与输入框 */
.palette-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-bottom: 1px solid var(--border-subtle); }
.palette-head input { flex: 1; border: 0; background: transparent; color: var(--text-primary); font-size: 15px; outline: none; }
/* 次要图标与关闭按钮 */
.muted-icon { color: var(--text-muted); flex-shrink: 0; }
.icon-btn { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: 4px; border-radius: 7px; transition: background-color 0.14s ease, color 0.14s ease; }
.icon-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 筛选条件栏与激活态 */
.palette-filters { display: flex; gap: 6px; align-items: center; padding: 8px 14px; border-bottom: 1px solid var(--border-subtle); flex-wrap: wrap; }
.palette-filters button, .palette-filters select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
.palette-filters button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
/* AI 概览触发按钮与结果卡片 */
.ai-overview-btn { margin-left: auto; display: inline-flex; align-items: center; gap: 4px; border-color: color-mix(in srgb, var(--accent-primary) 45%, transparent) !important; color: var(--accent-primary) !important; }
.ai-overview-card { margin: 4px 4px 8px; padding: 10px 12px; border-radius: 10px; border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); background: var(--accent-soft); display: grid; gap: 4px; font-size: 12px; }
.ai-ov-head { display: flex; align-items: center; gap: 5px; color: var(--accent-primary); }
.ai-overview-card p { margin: 0; white-space: pre-wrap; line-height: 1.5; color: var(--text-primary); }
/* 降级提示与错误信息条 */
.degrade-tip { margin: 0; padding: 6px 14px; font-size: 12px; color: var(--accent-warning); background: var(--accent-warning-soft); }
.err-tip { margin: 0; padding: 6px 14px; font-size: 12px; color: var(--accent-danger); }
/* 滚动结果区与空态提示 */
.palette-body { overflow: auto; padding: 8px; display: grid; gap: 4px; align-content: start; }
.hint-empty { padding: 28px 16px; text-align: center; color: var(--text-muted); font-size: 13px; display: grid; gap: 10px; justify-items: center; }
/* 检索命中行及其元信息样式 */
.hit-row { width: 100%; border: 1px solid transparent; background: transparent; color: var(--text-primary); text-align: left; padding: 10px 12px; border-radius: 8px; cursor: pointer; display: grid; gap: 3px; min-width: 0; overflow: hidden; }
.hit-row.active { background: var(--bg-elevated); border-color: color-mix(in srgb, var(--accent-primary) 40%, transparent); }
.hit-head { display: flex; align-items: center; gap: 6px; font-size: 13px; min-width: 0; }
.hit-head strong { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.hit-space { font-size: 11px; color: var(--text-muted); background: var(--bg-canvas); padding: 1px 6px; border-radius: 999px; flex-shrink: 0; }
.hit-stale { font-size: 11px; color: var(--accent-warning); flex-shrink: 0; }
.hit-score { margin-left: auto; font-size: 11px; color: var(--text-muted); font-family: monospace; flex-shrink: 0; }
.hit-path { margin: 0; font-size: 11px; color: var(--text-muted); min-width: 0; overflow-wrap: anywhere; word-break: break-word; }
/* 命中摘要与关键词高亮标记 */
.hit-snippet { margin: 0; font-size: 12px; color: var(--text-primary); opacity: 0.88; line-height: 1.5; min-width: 0; overflow-wrap: anywhere; word-break: break-word; }
.hit-snippet :deep(mark) { background: color-mix(in srgb, var(--accent-primary) 30%, transparent); color: var(--text-primary); border-radius: 3px; padding: 0 2px; }
/* 底部栏与 AI 提问按钮 */
.palette-foot { display: flex; justify-content: space-between; align-items: center; padding: 8px 14px; border-top: 1px solid var(--border-subtle); font-size: 12px; color: var(--text-muted); }
.ask-btn, .ask-link { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 15%, transparent); color: var(--accent-primary); border-radius: 8px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
/* 加载图标旋转动画 */
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
