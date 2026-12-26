<script setup lang="ts">
/**
 * 智能问答独立视图组件
 * 提供顶栏空间切换、AI 相关设置快捷导航、主题与语言切换，
 * 并支持在常规问答面板（QAPanel）与多文档深度综合研报（SSE 流式）模式间切换。
 */
// 引入 Vue 计算属性、挂载钩子与响应式引用工具
import { computed, onMounted, ref } from 'vue'
// 引入国际化文案翻译钩子
import { useI18n } from 'vue-i18n'
// 引入空间名称本地化展示工具
import { displaySpaceName } from '../i18n'
// 引入路由链接及当前路由、导航实例钩子
import { RouterLink, useRoute, useRouter } from 'vue-router'
// 引入视图所需的 Lucide 图标组件
import { Activity, ArrowLeft, ChevronDown, Cpu, KeyRound, Moon, Sparkles, Square, Sun } from 'lucide-vue-next'
// 引入问答抽屉主面板组件
import QAPanel from '../components/qa-drawer/QAPanel.vue'
// 引入 Markdown 预览渲染组件（用于展示深度综合输出）
import MarkdownPreview from '../components/editor/MarkdownPreview.vue'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'
// 引入统一 HTTP 请求封装与业务错误类型
import { api, ApiClientError } from '../lib/api'
// 引入 POST SSE 流式事件订阅工具
import { postSSE } from '../lib/sse'
// 引入认证状态仓库
import { useAuthStore } from '../stores/auth'
// 引入空间状态仓库
import { useSpaceStore } from '../stores/space'
// 引入主题状态仓库
import { useThemeStore } from '../stores/theme'

/**
 * 已配置模型摘要信息结构
 */
type ModelSummary = {
  /** 模型配置唯一标识 */
  id: string
  /** 可选的多模型能力类型列表（如 chat、embedding） */
  model_types?: string[]
  /** 兼容旧版字段的单模型能力类型 */
  model_type: string
}

// 国际化翻译函数
const { t } = useI18n()
// 认证状态仓库实例
const auth = useAuthStore()
// 空间状态仓库实例
const spaces = useSpaceStore()
// 主题状态仓库实例
const theme = useThemeStore()
// 当前路由对象（用于读写 tab 查询参数）
const route = useRoute()
// 路由跳转实例
const router = useRouter()

// 已配置 AI 模型摘要列表
const modelList = ref<ModelSummary[]>([])
// 深度综合模式面板开关
const synthesisOpen = ref(false)
// 深度综合提问输入文本
const synthQuestion = ref('')
// 深度综合流式任务运行中状态
const synthRunning = ref(false)
// 深度综合当前阶段进度文案
const synthStage = ref('')
// 深度综合拆解出的子查询列表
const synthSubQueries = ref<string[]>([])
// 深度综合引用的来源文档列表
// 字段说明：index 引用序号；doc_id 文档标识；title 文档标题；stale_warning 是否存在过期警示
const synthCitations = ref<{ index: number; doc_id: string; title: string; stale_warning?: boolean }[]>([])
// 深度综合流式拼接的 Markdown 正文内容
const synthMarkdown = ref('')
// 深度综合异常错误提示文案
const synthErr = ref('')
// 当前进行中的深度综合请求中止控制器
let synthAbort: AbortController | null = null

/**
 * 发起深度综合 SSE 流式问答并实时更新阶段、子查询、引用与正文
 * @returns Promise<void>
 */
async function runDeepSynthesis() {
  // 去除提问首尾空白
  const q = synthQuestion.value.trim()
  // 问题为空或已有任务在运行时直接跳过
  if (!q || synthRunning.value) return
  // 标记进入运行中状态
  synthRunning.value = true
  // 设置初始阶段文案
  synthStage.value = t('qa.synthesis.starting')
  // 清空上一轮拆解子查询
  synthSubQueries.value = []
  // 清空上一轮引用文档列表
  synthCitations.value = []
  // 清空上一轮流式输出内容
  synthMarkdown.value = ''
  // 清空上一轮错误提示
  synthErr.value = ''
  // 创建新的中止控制器以便用户手动停止
  synthAbort = new AbortController()
  // 发起深度综合 SSE 流式请求
  try {
    // 若已选中空间则限定检索范围至当前空间，否则全空间检索
    const scope = spaces.currentId ? { space_ids: [spaces.currentId] } : {}
    // 建立混合检索模式的深度综合 SSE 流
    await postSSE(
      '/api/v1/qa/deep-synthesis',
      { question: q, scope_filter: scope, mode: 'hybrid' },
      (ev) => {
        // 将事件载荷规整为字典对象便于字段检查
        const d = (ev.data ?? {}) as Record<string, unknown>
        // 处理阶段进度事件
        if (ev.event === 'stage' && typeof d.label === 'string') synthStage.value = d.label
        // 处理子查询拆解结果事件
        else if (ev.event === 'subqueries' && Array.isArray(d.queries)) synthSubQueries.value = d.queries.map(String)
        // 处理引用文档清单事件
        else if (ev.event === 'citations' && Array.isArray(d.items)) {
          // 保存引用文档数组
          synthCitations.value = d.items as { index: number; doc_id: string; title: string; stale_warning?: boolean }[]
        // 处理流式增量文本事件
        } else if (ev.event === 'delta' && typeof d.text === 'string') synthMarkdown.value += d.text
        // 处理流结束事件并展示引用文档统计文案
        else if (ev.event === 'done') synthStage.value = t('qa.synthesis.done', { count: String(d.doc_count ?? synthCitations.value.length) })
        // 处理服务端推送的错误事件
        else if (ev.event === 'error' && typeof d.message === 'string') synthErr.value = d.message
      },
      synthAbort.signal,
    )
  } catch (e) {
    // 忽略用户主动中断引发的 AbortError，仅提示实际失败错误
    if ((e as Error)?.name !== 'AbortError') {
      // 优先展示业务错误消息，否则展示通用失败文案
      synthErr.value = e instanceof ApiClientError ? e.message : t('qa.synthesis.failed')
    }
  } finally {
    // 复位运行中状态
    synthRunning.value = false
    // 释放中止控制器引用
    synthAbort = null
  }
}

/**
 * 主动中止正在进行的深度综合流式请求
 * @returns void
 */
function stopSynthesis() {
  // 若存在活动控制器则触发中断信号
  synthAbort?.abort()
}

// 根据路由 query.tab 确定问答面板初始激活标签（inspector 或 chat）
const initialTab = computed<'chat' | 'inspector'>(() =>
  route.query.tab === 'inspector' ? 'inspector' : 'chat',
)

// 计算模型配置就绪状态标签与圆点样式类
const modelStatus = computed(() => {
  // 判断当前已配置模型列表中是否包含指定能力类型
  const hasType = (t: string) =>
    modelList.value.some((m) =>
      (Array.isArray(m.model_types) && m.model_types.length > 0 ? m.model_types : [m.model_type]).includes(t),
    )
  // 是否存在对话模型
  const hasChat = hasType('chat')
  // 是否存在向量嵌入模型
  const hasEmbed = hasType('embedding')
  // 同时具备对话与向量模型时为就绪态
  if (hasChat && hasEmbed) return { label: t('qa.modelStatus.both'), cls: 'dot-ok' }
  // 缺少向量模型时提示警告
  if (hasChat) return { label: t('qa.modelStatus.needEmbed'), cls: 'dot-warn' }
  // 缺少对话模型时提示警告
  if (hasEmbed) return { label: t('qa.modelStatus.needChat'), cls: 'dot-warn' }
  // 两者皆未配置时显示静音灰点
  return { label: t('qa.modelStatus.unconfigured'), cls: 'dot-muted' }
})

// 当前空间名称（无选中空间时回退至全部空间兜底文案）
const currentSpaceName = computed(() => spaces.current?.name ?? t('qa.allSpaceFallback'))

// 组件挂载后确保空间列表就绪并拉取模型配置摘要
onMounted(async () => {
  // 尚无当前空间时先拉取空间列表
  if (!spaces.currentId) {
    // 加载个人与团队空间
    await spaces.load()
  }
  // 尝试获取已配置的 AI 模型摘要
  try {
    // 拉取模型列表用于展示导航状态圆点
    modelList.value = await api<ModelSummary[]>('/api/v1/models')
  } catch {
    // 接口异常时回退为空数组，不阻断问答页面展示
    modelList.value = []
  }
})

/**
 * 跳转工作区打开指定文档
 * @param docId 目标文档 ID
 * @returns void
 */
function openDoc(docId: string) {
  // 导航至 /app 并以 query.doc 传递文档标识
  void router.push({ path: '/app', query: { doc: docId } })
}

/**
 * 响应 QAPanel 标签页切换并同步更新路由 query.tab
 * @param tab 当前切换后的标签（chat 或 inspector）
 * @returns void
 */
function onTabChange(tab: 'chat' | 'inspector') {
  // 复制现有查询参数对象
  const nextQuery = { ...route.query }
  // 切换至检索检查器时写入 tab=inspector
  if (tab === 'inspector') nextQuery.tab = 'inspector'
  // 切换回对话标签时移除 tab 参数保持地址简洁
  else delete nextQuery.tab
  // 仅当参数实际变化时执行 replace 更新路由
  if ((route.query.tab ?? undefined) !== (nextQuery.tab ?? undefined)) {
    // 使用 replace 避免污染浏览器历史栈
    void router.replace({ query: nextQuery })
  }
}

/**
 * 切换明暗主题模式，并在已登录时尝试同步偏好至服务端
 * @returns Promise<void>
 */
async function toggleMode() {
  // 在 dark 与 light 模式间取反
  theme.mode = theme.resolvedMode === 'dark' ? 'light' : 'dark'
  // 已登录用户将主题偏好持久化至后端
  if (auth.isAuthenticated) {
    // 尝试远程同步主题设置
    try {
      // 调用主题同步方法
      await theme.syncToServer()
    } catch {
      // 远端同步失败时保留本地主题偏好
      // keep local preference even if remote sync fails
    }
  }
}
</script>

<template>
  <!-- 智能问答独立页全屏容器 -->
  <div class="qa-page">
    <!-- 顶部导航栏 -->
    <header class="qa-top">
      <!-- 顶栏左侧：返回工作区、分隔线、品牌与页面标题 -->
      <div class="qa-top-left">
        <!-- 返回工作区按钮 -->
        <RouterLink class="top-back" to="/app" :title="t('common.actions.backToWorkspace')">
          <ArrowLeft :size="15" />
          <span class="back-label">{{ t('common.actions.backToWorkspace') }}</span>
        </RouterLink>
        <!-- 垂直分隔线 -->
        <span class="top-divider" aria-hidden="true" />
        <!-- 品牌图标与问答页标题 -->
        <div class="brand">
          <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="22" height="22" />
          <strong class="brand-title">{{ t('qa.title') }}</strong>
        </div>
      </div>

      <!-- 顶栏右侧：空间切换、AI 功能导航、语言与主题切换 -->
      <div class="qa-top-right">
        <!-- 存在任意空间时渲染分组空间下拉选择器 -->
        <div v-if="spaces.personal.length || spaces.team.length" class="space-wrap">
          <select
            class="space-select"
            :value="spaces.currentId"
            :aria-label="t('qa.switchSpaceAria')"
            @change="spaces.select(($event.target as HTMLSelectElement).value)"
          >
            <optgroup v-if="spaces.personal.length" :label="t('qa.personalGroup')">
              <option v-for="sp in spaces.personal" :key="sp.id" :value="sp.id">{{ displaySpaceName(sp) }}</option>
            </optgroup>
            <optgroup v-if="spaces.team.length" :label="t('qa.teamGroup')">
              <option v-for="sp in spaces.team" :key="sp.id" :value="sp.id">{{ displaySpaceName(sp) }}</option>
            </optgroup>
          </select>
          <ChevronDown :size="13" class="space-caret" aria-hidden="true" />
        </div>

        <!-- AI 相关快捷导航组：深度综合切换、模型配置、用量、MCP 令牌 -->
        <nav class="ai-nav-group" :aria-label="t('qa.navAria')">
          <!-- 深度综合模式切换按钮 -->
          <button
            type="button"
            class="nav-link synth-toggle"
            :class="{ active: synthesisOpen }"
            :title="t('qa.nav.synthesisTitle')"
            @click="synthesisOpen = !synthesisOpen"
          >
            <Sparkles :size="14" />
            <span class="nav-label">{{ t('qa.nav.synthesis') }}</span>
          </button>
          <!-- 模型配置页链接及就绪状态圆点 -->
          <RouterLink class="nav-link" to="/app/settings?section=models" :title="t('qa.nav.modelsTitle', { status: modelStatus.label })">
            <Cpu :size="14" />
            <span class="nav-label">{{ t('qa.nav.models') }}</span>
            <span class="status-dot" :class="modelStatus.cls" />
          </RouterLink>
          <!-- 用量统计页链接 -->
          <RouterLink class="nav-link" to="/app/settings?section=usage" :title="t('qa.nav.usageTitle')">
            <Activity :size="14" />
            <span class="nav-label">{{ t('qa.nav.usage') }}</span>
          </RouterLink>
          <!-- MCP 访问令牌设置页链接 -->
          <RouterLink class="nav-link" to="/app/settings?section=tokens" :title="t('qa.nav.mcpTitle')">
            <KeyRound :size="14" />
            <span class="nav-label">{{ t('qa.nav.mcp') }}</span>
          </RouterLink>
        </nav>

        <!-- 界面语言切换控件 -->
        <LocaleToggle />
        <!-- 明暗主题切换按钮（图标按当前解析模式切换） -->
        <button type="button" class="icon-btn" :title="t('common.theme.toggleMode')" :aria-label="t('common.theme.toggleMode')" @click="toggleMode">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="15" />
          <Moon v-else :size="15" />
        </button>
      </div>
    </header>

    <!-- 主内容区域：在深度综合研报视图与常规问答面板间切换 -->
    <div class="qa-body">
      <section v-if="synthesisOpen" class="synth-wrap">
        <!-- 深度综合卡片容器 -->
        <div class="synth-card">
          <!-- 深度综合标题与副标题 -->
          <div class="synth-head">
            <strong>{{ t('qa.synthesis.title') }}</strong>
            <span class="synth-muted">{{ t('qa.synthesis.subtitle') }}</span>
          </div>
          <!-- 深度综合提问表单 -->
          <form class="synth-form" @submit.prevent="runDeepSynthesis">
            <!-- 综合问题输入框 -->
            <input v-model="synthQuestion" required :placeholder="t('qa.synthesis.placeholder')" />
            <!-- 运行中显示停止按钮，空闲时显示开始按钮 -->
            <button v-if="synthRunning" type="button" class="synth-btn ghost" @click="stopSynthesis"><Square :size="13" />{{ t('qa.synthesis.stop') }}</button>
            <button v-else type="submit" class="synth-btn primary"><Sparkles :size="13" />{{ t('qa.synthesis.start') }}</button>
          </form>
          <!-- 当前阶段进度提示 -->
          <p v-if="synthStage" class="synth-stage">{{ synthStage }}</p>
          <!-- 深度综合错误提示 -->
          <p v-if="synthErr" class="synth-err">{{ synthErr }}</p>
          <!-- 拆解出的子查询标签列表 -->
          <div v-if="synthSubQueries.length" class="synth-chips">
            <span class="synth-chip-label">{{ t('qa.synthesis.subQueriesLabel') }}</span>
            <span v-for="sq in synthSubQueries" :key="sq" class="synth-chip">{{ sq }}</span>
          </div>
          <!-- 引用来源文档跳转按钮列表 -->
          <div v-if="synthCitations.length" class="synth-chips">
            <span class="synth-chip-label">{{ t('qa.synthesis.citationsLabel') }}</span>
            <button v-for="c in synthCitations" :key="c.doc_id" type="button" class="synth-cite" @click="openDoc(c.doc_id)">
              [{{ c.index }}] {{ c.title }}<template v-if="c.stale_warning">{{ t('qa.synthesis.staleTag') }}</template>
            </button>
          </div>
          <!-- 流式 Markdown 综合输出渲染区 -->
          <div v-if="synthMarkdown" class="synth-output">
            <MarkdownPreview :source="synthMarkdown" />
          </div>
        </div>
      </section>
      <QAPanel
        v-else
        :current-space-id="spaces.currentId"
        :space-name="currentSpaceName"
        :initial-tab="initialTab"
        @open-doc="openDoc"
        @saved-note="openDoc"
        @tab-change="onTabChange"
      />
    </div>
  </div>
</template>

<style scoped>
/* 问答页视口全高网格布局（兼容动态视口高度） */
.qa-page {
  height: 100vh;
  height: 100dvh;
  display: grid;
  grid-template-rows: 52px minmax(0, 1fr);
  background: var(--bg-canvas);
  color: var(--text-primary);
  overflow: hidden;
}
/* 顶栏主容器 */
.qa-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 16px;
  background: var(--bg-chrome);
  border-bottom: 1px solid var(--border-subtle);
  min-width: 0;
}
/* 顶栏左右分区水平弹性布局 */
.qa-top-left,
.qa-top-right {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
/* 返回工作区按钮样式与过渡动画 */
.top-back {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 9px;
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  color: var(--text-secondary);
  text-decoration: none;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}
/* 返回按钮悬停高亮 */
.top-back:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}
/* 顶栏垂直分隔线 */
.top-divider {
  width: 1px;
  height: 16px;
  background: var(--border-subtle);
  flex-shrink: 0;
}
/* 品牌标识容器 */
.brand {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
/* 品牌图标尺寸与圆角 */
.brand-mark {
  width: 22px;
  height: 22px;
  border-radius: var(--radius-xs);
  object-fit: contain;
  flex-shrink: 0;
}
/* 品牌标题文字截断保护 */
.brand-title {
  font-size: 13.5px;
  font-weight: 600;
  letter-spacing: -0.01em;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
/* 空间选择器外层定位容器 */
.space-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  min-width: 0;
}
/* 自定义外观空间下拉框 */
.space-select {
  height: 30px;
  max-width: 180px;
  padding: 0 26px 0 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  outline: none;
  appearance: none;
  -webkit-appearance: none;
  box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}
/* 空间下拉框悬停边框高亮 */
.space-select:hover { border-color: var(--border-strong); }
/* 空间下拉框聚焦态光环 */
.space-select:focus { border-color: var(--accent-primary); box-shadow: 0 0 0 3px var(--accent-soft); }
/* 空间下拉框右侧指示箭头 */
.space-caret {
  position: absolute;
  right: 8px;
  color: var(--text-muted);
  pointer-events: none;
}
/* AI 功能快捷导航胶囊容器 */
.ai-nav-group {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border-radius: var(--radius-sm);
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}
/* 导航项基础样式与过渡效果 */
.nav-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 8px;
  border-radius: var(--radius-xs);
  color: var(--text-secondary);
  text-decoration: none;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  transition: background-color 0.12s ease, color 0.12s ease, box-shadow 0.12s ease;
}
/* 导航项悬停样式 */
.nav-link:hover {
  background: var(--bg-surface);
  color: var(--text-primary);
  box-shadow: var(--shadow-xs);
}
/* 深度综合切换按钮重置样式 */
.synth-toggle { border: 0; background: transparent; cursor: pointer; font-family: inherit; }
/* 深度综合按钮激活态样式 */
.synth-toggle.active { background: var(--accent-soft); color: var(--accent-primary); }
/* 深度综合内容滚动外层 */
.synth-wrap { flex: 1; overflow: auto; padding: 20px; }
/* 深度综合居中卡片容器 */
.synth-card { max-width: 960px; margin: 0 auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 18px; display: grid; gap: 12px; }
/* 深度综合卡片头部纵向排版 */
.synth-head { display: flex; flex-direction: column; gap: 4px; }
/* 深度综合辅助文本统一样式 */
.synth-muted, .synth-stage, .synth-chip-label { margin: 0; font-size: 12px; color: var(--text-muted); }
/* 阶段进度提示主题色 */
.synth-stage { color: var(--accent-primary); }
/* 深度综合错误提示警示色 */
.synth-err { margin: 0; font-size: 12px; color: #f87171; }
/* 深度综合提问表单布局 */
.synth-form { display: flex; gap: 8px; flex-wrap: wrap; }
/* 深度综合问题输入框样式 */
.synth-form input { flex: 1; min-width: 240px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 深度综合按钮基础样式 */
.synth-btn { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 8px 14px; font-size: 12.5px; cursor: pointer; }
/* 深度综合主按钮 */
.synth-btn.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 深度综合幽灵停止按钮 */
.synth-btn.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 子查询与引用文档胶囊列表容器 */
.synth-chips { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
/* 子查询与引用胶囊共用样式 */
.synth-chip, .synth-cite { font-size: 12px; padding: 3px 9px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); border: 1px solid var(--border-subtle); }
/* 可点击引用文档标签高亮色 */
.synth-cite { cursor: pointer; color: var(--accent-primary); }
/* Markdown 综合输出结果分割线与留白 */
.synth-output { border-top: 1px solid var(--border-subtle); padding-top: 12px; }
/* 模型配置状态圆点基础尺寸 */
.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}
/* 对话与向量模型均已就绪 */
.status-dot.dot-ok { background: var(--accent-success); box-shadow: 0 0 5px var(--accent-success); }
/* 仅配置部分模型警示态 */
.status-dot.dot-warn { background: var(--accent-warning); box-shadow: 0 0 5px var(--accent-warning); }
/* 未配置任何模型静音态 */
.status-dot.dot-muted { background: var(--text-muted); }
/* 顶栏图标按钮样式 */
.icon-btn {
  width: 30px;
  height: 30px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}
/* 顶栏图标按钮悬停样式 */
.icon-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}
/* 问答主内容区容器 */
.qa-body {
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
/* 平板与窄屏响应式断点：隐藏文字标签仅保留图标 */
@media (max-width: 760px) {
  .qa-top { padding: 0 10px; gap: 6px; }
  .back-label, .nav-label, .top-divider { display: none; }
  .top-back { width: 30px; padding: 0; justify-content: center; }
  .brand-title { font-size: 13px; }
  .space-select { max-width: 120px; padding-left: 8px; }
  .nav-link { padding: 0 6px; }
}
/* 手机超窄屏响应式断点：进一步压缩间距与隐藏品牌标题 */
@media (max-width: 480px) {
  .qa-top { padding: 0 8px; gap: 4px; }
  .qa-top-left, .qa-top-right { gap: 4px; }
  .brand-title { display: none; }
  .space-select { max-width: 96px; }
}
</style>
