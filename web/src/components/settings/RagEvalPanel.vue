<!--
  组件职责：RAG 检索评测面板组件。
  提供评测用例的列表展示、新增、删除，以及面向管理员的检索评测执行与核心指标（通过率、Hit@K、MRR、无答案准确率）看板展示。
-->
<script setup lang="ts">
// 引入 Vue 组合式 API：计算属性、挂载生命周期与响应式引用
import { computed, onMounted, ref } from 'vue'
// 引入国际化钩子
import { useI18n } from 'vue-i18n'
// 引入面板操作与用例标识图标
import { FlaskConical, Play, Plus, Trash2 } from 'lucide-vue-next'
// 引入统一 HTTP 请求方法与业务异常类型
import { api, ApiClientError } from '../../lib/api'
// 引入认证状态仓库（用于判断管理员权限）
import { useAuthStore } from '../../stores/auth'
// 引入空间状态仓库（用于加载并选择用例所属空间）
import { useSpaceStore } from '../../stores/space'
// 引入全局确认弹窗方法
import { confirmDialog } from '../ui/dialog'

/**
 * 单条 RAG 评测用例的数据结构。
 */
type EvalCase = {
  /** 用例唯一标识 */
  id: string
  /** 限定检索的空间 ID，为 null 时表示覆盖全部可访问空间 */
  space_id: string | null
  /** 评测问题文本 */
  question: string
  /** 预期命中的文档 ID 列表 */
  expected_doc_ids: string[]
  /** 预期回答或片段中应包含的关键词列表 */
  expected_keywords: string[]
  /** 是否预期为无答案场景 */
  expect_no_answer: boolean
  /** 最近一次执行评测的时间字符串，未执行过则为 null */
  last_run_at: string | null
}

/**
 * 单条评测用例在一次评测运行中的结果明细。
 */
type CaseResult = {
  /** 对应的评测用例 ID */
  case_id: string
  /** 该条评测问题文本 */
  question: string
  /** 用例本身是否预期无答案 */
  expect_no_answer: boolean
  /** 实际检索结果是否判定为无答案 */
  is_no_answer: boolean
  /** 首个命中结果的排名（从 1 开始，未命中时为 0） */
  matched_rank: number
  /** 倒数排名值，用于计算 MRR */
  reciprocal_rank: number
  /** 实际命中的预期关键词列表 */
  found_keywords: string[]
  /** 召回靠前的文档标题列表 */
  top_doc_titles: string[]
  /** 该条用例是否判定通过 */
  passed: boolean
}

/**
 * 一次完整 RAG 评测运行的汇总指标与各用例明细。
 */
type EvalSummary = {
  /** 本次评测使用的检索模式 */
  mode: string
  /** 本次评测的 Top K 截断数量 */
  top_k: number
  /** 参与评测的用例总数 */
  total_cases: number
  /** 通过评测的用例数量 */
  passed_cases: number
  /** 整体通过率（0 到 1 的小数） */
  pass_rate: number
  /** Top K 命中率（0 到 1 的小数） */
  hit_at_k: number
  /** 平均倒数排名 MRR */
  mrr: number
  /** 无答案场景判断准确率（0 到 1 的小数） */
  no_answer_accuracy: number
  /** 各评测用例的结果明细列表 */
  results: CaseResult[]
}

// 获取国际化文案翻译函数
const { t } = useI18n()
// 获取认证状态仓库实例
const auth = useAuthStore()
// 获取空间状态仓库实例
const spaces = useSpaceStore()
// 已加载的评测用例列表
const cases = ref<EvalCase[]>([])
// 最近一次评测运行的汇总结果，未运行时为 null
const summary = ref<EvalSummary | null>(null)
// 当前面板的错误提示文案
const err = ref('')
// 当前面板的成功提示文案
const notice = ref('')
// 是否正在执行评测任务
const running = ref(false)
// 新增评测用例表单是否展开
const formOpen = ref(false)

// 执行评测时的检索模式：hybrid（混合检索）或 lexical（词法检索）
const runMode = ref<'hybrid' | 'lexical'>('hybrid')
// 执行评测时召回的 Top K 文档数
const topK = ref(5)
// 新增用例表单中的问题输入值
const question = ref('')
// 新增用例表单中的预期关键词文本（支持中英文逗号分隔）
const keywordsText = ref('')
// 新增用例表单选定的空间 ID，空字符串代表全部可访问空间
const spaceId = ref('')
// 新增用例表单是否勾选预期无答案
const expectNoAnswer = ref(false)

// 合并个人空间与团队空间列表，供下拉选择器使用
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

/**
 * 加载可选空间列表及全部 RAG 评测用例。
 */
async function load() {
  // 发起加载前清空旧的错误提示
  err.value = ''
  try {
    // 刷新空间列表，保证空间名称与可选项最新
    await spaces.load()
    // 请求后端获取全部评测用例
    cases.value = await api<EvalCase[]>('/api/v1/rag/eval/cases')
  } catch (e) {
    // 优先展示接口返回的错误信息，否则回退为通用加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rageval.loadFailed')
  }
}

/**
 * 提交表单创建新的评测用例，成功后重置表单并刷新列表。
 */
async function createCase() {
  // 问题为空白时不发起创建请求
  if (!question.value.trim()) return
  // 清空旧的错误与成功横幅
  err.value = ''
  notice.value = ''
  try {
    // 调用创建接口，将关键词按中英文逗号拆分并过滤空白项
    await api('/api/v1/rag/eval/cases', {
      method: 'POST',
      body: JSON.stringify({
        space_id: spaceId.value || null,
        question: question.value.trim(),
        expected_keywords: keywordsText.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean),
        expect_no_answer: expectNoAnswer.value,
      }),
    })
    // 清空问题输入框
    question.value = ''
    // 清空关键词输入框
    keywordsText.value = ''
    // 重置预期无答案勾选状态
    expectNoAnswer.value = false
    // 收起新增表单卡片
    formOpen.value = false
    // 展示创建成功提示
    notice.value = t('settings.rageval.createdNotice')
    // 重新拉取用例列表以反映新增项
    await load()
  } catch (e) {
    // 捕获异常并设置错误提示文案
    err.value = e instanceof ApiClientError ? e.message : t('settings.rageval.createFailed')
  }
}

/**
 * 弹窗确认后删除指定评测用例并刷新列表。
 * @param c 待删除的评测用例对象
 */
async function removeCase(c: EvalCase) {
  // 弹出危险操作确认框，防止误删评测用例
  const ok = await confirmDialog({
    title: t('settings.rageval.deleteTitle'),
    message: t('settings.rageval.deleteMessage', { question: c.question }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消确认时直接返回
  if (!ok) return
  // 清空旧的错误提示
  err.value = ''
  try {
    // 调用删除接口移除指定 ID 的评测用例
    await api(`/api/v1/rag/eval/cases/${c.id}`, { method: 'DELETE' })
    // 删除成功后刷新用例列表
    await load()
  } catch (e) {
    // 捕获异常并设置删除失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rageval.deleteFailed')
  }
}

/**
 * 按当前所选检索模式与 Top K 触发一次全量 RAG 评测。
 */
async function runEval() {
  // 标记运行中状态，禁用运行按钮防止重复提交
  running.value = true
  // 清空旧的错误与成功提示
  err.value = ''
  notice.value = ''
  try {
    // 调用评测执行接口并保存返回的汇总指标与明细
    summary.value = await api<EvalSummary>('/api/v1/rag/eval/run', {
      method: 'POST',
      body: JSON.stringify({ mode: runMode.value, top_k: topK.value }),
    })
    // 展示包含用例总数与通过数的完成提示
    notice.value = t('settings.rageval.runDoneNotice', {
      total: summary.value.total_cases,
      passed: summary.value.passed_cases,
    })
  } catch (e) {
    // 捕获异常并展示运行失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rageval.runFailed')
  } finally {
    // 无论成功或失败均恢复运行状态
    running.value = false
  }
}

/**
 * 将 0 到 1 的比率小数格式化为保留一位小数的百分比字符串。
 * @param v 原始比率数值
 * @returns 百分比文本
 */
function pct(v: number) {
  // 乘以 100 并固定保留一位小数后拼接百分号
  return `${(v * 100).toFixed(1)}%`
}

/**
 * 在最近一次评测结果中按用例 ID 查找对应的执行明细。
 * @param id 评测用例 ID
 * @returns 匹配的用例结果对象，未找到时返回 undefined
 */
function findResult(id: string): CaseResult | undefined {
  // 从汇总结果的 results 列表中匹配 case_id
  return summary.value?.results.find((x) => x.case_id === id)
}

// 组件挂载完成后立即加载空间与评测用例数据
onMounted(() => void load())
</script>

<template>
  <!-- RAG 评测面板根容器 -->
  <div class="panel">
    <!-- 顶部标题栏与管理员评测操作工具组 -->
    <div class="head-row">
      <!-- 面板标题与副标题 -->
      <div>
        <h1>{{ t('settings.rageval.title') }}</h1>
        <p class="muted">{{ t('settings.rageval.subtitle') }}</p>
      </div>
      <!-- 管理员可见的操作按钮组：选择模式、设置 Top K、运行评测、展开新增表单 -->
      <div v-if="auth.isAdmin" class="actions">
        <select v-model="runMode">
          <option value="hybrid">{{ t('settings.rageval.modeHybrid') }}</option>
          <option value="lexical">{{ t('settings.rageval.modeLexical') }}</option>
        </select>
        <input v-model.number="topK" type="number" min="1" max="20" style="width:72px" title="Top K" />
        <button type="button" class="primary" :disabled="running || !cases.length" @click="runEval">
          <Play :size="14" />{{ running ? t('settings.rageval.running') : t('settings.rageval.runBtn') }}
        </button>
        <button type="button" class="ghost" @click="formOpen = !formOpen"><Plus :size="14" />{{ t('settings.rageval.addCase') }}</button>
      </div>
    </div>

    <!-- 错误态提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 操作成功提示横幅 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 最近一次评测的 KPI 指标汇总卡片网格 -->
    <section v-if="summary" class="kpi-grid">
      <div class="kpi"><span>{{ t('settings.rageval.passRate') }}</span><strong>{{ pct(summary.pass_rate) }}</strong></div>
      <div class="kpi"><span>Hit@{{ summary.top_k }}</span><strong>{{ pct(summary.hit_at_k) }}</strong></div>
      <div class="kpi"><span>MRR</span><strong>{{ summary.mrr.toFixed(3) }}</strong></div>
      <div class="kpi"><span>{{ t('settings.rageval.noAnswerAccuracy') }}</span><strong>{{ pct(summary.no_answer_accuracy) }}</strong></div>
    </section>

    <!-- 管理员新增评测用例表单卡片 -->
    <section v-if="formOpen && auth.isAdmin" class="card">
      <form class="form" @submit.prevent="createCase">
        <!-- 评测问题输入项 -->
        <label>{{ t('settings.rageval.questionLabel') }}<input v-model="question" required :placeholder="t('settings.rageval.questionPlaceholder')" /></label>
        <!-- 限定空间与预期关键词双列输入区 -->
        <div class="grid2">
          <label>{{ t('settings.rageval.spaceLabel') }}
            <select v-model="spaceId">
              <option value="">{{ t('settings.rageval.allAccessibleSpaces') }}</option>
              <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
            </select>
          </label>
          <label>{{ t('settings.rageval.keywordsLabel') }}
            <input v-model="keywordsText" :disabled="expectNoAnswer" placeholder="maxActive, timeout, pool" />
          </label>
        </div>
        <!-- 预期无答案开关 -->
        <label class="chk"><input v-model="expectNoAnswer" type="checkbox" /> {{ t('settings.rageval.expectNoAnswerLabel') }}</label>
        <!-- 表单取消与保存按钮组 -->
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary">{{ t('settings.rageval.saveCase') }}</button>
        </div>
      </form>
    </section>

    <!-- 评测用例内容区：无数据时展示空态卡片，有数据时渲染用例列表 -->
    <div v-if="!cases.length" class="card muted">{{ t('settings.rageval.empty') }}</div>
    <div v-else class="list">
      <!-- 单条评测用例卡片 -->
      <article v-for="c in cases" :key="c.id" class="card row">
        <!-- 用例详情信息与最近评测结果摘要 -->
        <div class="info">
          <!-- 图标、问题标题、无答案徽章与预期关键词徽章行 -->
          <div class="title-line">
            <FlaskConical :size="14" />
            <strong>{{ c.question }}</strong>
            <span v-if="c.expect_no_answer" class="pill warn">{{ t('settings.rageval.expectNoAnswerPill') }}</span>
            <span v-for="kw in c.expected_keywords" :key="kw" class="pill">{{ kw }}</span>
          </div>
          <!-- 对应评测结果状态、命中排名与靠前文档标题 -->
          <p v-if="findResult(c.id)" class="muted">
            <strong :class="findResult(c.id)!.passed ? 'ok' : 'bad'">{{ findResult(c.id)!.passed ? t('settings.rageval.passed') : t('settings.rageval.failed') }}</strong>
            · {{ t('settings.rageval.matchedRank', { rank: findResult(c.id)!.matched_rank || t('settings.rageval.unmatched') }) }}
            <template v-if="findResult(c.id)!.top_doc_titles.length"> · {{ t('settings.rageval.topDocs', { titles: findResult(c.id)!.top_doc_titles.join(' / ') }) }}</template>
          </p>
        </div>
        <!-- 管理员删除用例操作按钮 -->
        <button v-if="auth.isAdmin" type="button" class="ghost danger" @click="removeCase(c)"><Trash2 :size="13" /></button>
      </article>
    </div>
  </div>
</template>

<style scoped>
/* 面板主容器：纵向网格布局并统一模块间距 */
.panel { display: grid; gap: 14px; }
/* 通用水平弹性行：用于页头、按钮组、卡片行与标题徽章行 */
.head-row, .actions, .row, .title-line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 页头与列表卡片行采用两端对齐 */
.head-row, .row { justify-content: space-between; }
/* 主标题间距与字号 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 辅助说明文本样式 */
.muted { margin: 0; font-size: 12px; color: var(--text-muted); }
/* KPI 指标卡片自适应网格 */
.kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; }
/* 单个 KPI 指标卡片容器 */
.kpi { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 4px; }
/* KPI 指标标签文字 */
.kpi span { font-size: 11px; color: var(--text-muted); }
/* KPI 指标核心数值 */
.kpi strong { font-size: 20px; }
/* 通用内容卡片样式（用于表单、空态与单条用例） */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 10px; }
/* 新增用例表单容器 */
.form { display: grid; gap: 10px; }
/* 表单双列自适应网格 */
.grid2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; }
/* 表单字段标签与输入框纵向排布 */
.form label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
/* 复选框标签改为水平居中排布 */
.form label.chk { display: flex; align-items: center; gap: 6px; }
/* 统一输入框与下拉框基础样式 */
input, select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 13px; }
/* 评测用例列表容器 */
.list { display: grid; gap: 8px; }
/* 单条用例左侧信息区，允许收缩以防溢出 */
.info { display: grid; gap: 4px; min-width: 0; flex: 1; }
/* 关键词与状态胶囊徽章样式 */
.pill { font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 警示色徽章（用于预期无答案标记） */
.pill.warn { color: var(--accent-warning); }
/* 用例通过状态文字颜色 */
.ok { color: var(--accent-success); }
/* 用例未通过状态文字颜色 */
.bad { color: #f87171; }
/* 主按钮与幽灵按钮共用基础排版 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
/* 主操作按钮样式 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 主按钮禁用态 */
.primary:disabled { opacity: 0.5; cursor: not-allowed; }
/* 次要幽灵按钮样式 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 危险操作幽灵按钮文字颜色 */
.ghost.danger { color: #f87171; }
/* 错误与成功提示横幅共用样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 错误提示横幅配色 */
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
/* 成功提示横幅配色 */
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
