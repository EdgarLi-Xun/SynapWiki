<script setup lang="ts">
/**
 * 文档需求与知识盲点洞察视图组件
 * 展示当前空间的知识库健康度 KPI 指标、知识周报摘要与推送、高频标签及问答盲点词条，
 * 并提供文档需求的发起、点赞、认领、标记已解决、编辑、删除以及一键生成 FAQ 文档的能力。
 */
// 引入 Vue 计算属性、挂载钩子、响应式引用与侦听器
import { computed, onMounted, ref, watch } from 'vue'
// 引入路由链接及编程式导航钩子
import { RouterLink, useRouter } from 'vue-router'
// 引入国际化文案翻译钩子
import { useI18n } from 'vue-i18n'
// 引入视图所需的 Lucide 图标组件
import { ArrowLeft, CheckCircle2, FilePlus2, FileQuestion, Hand, Pencil, Plus, Send, ThumbsUp, Trash2 } from 'lucide-vue-next'
// 引入统一 HTTP 请求封装与业务错误类型
import { api, ApiClientError } from '../lib/api'
// 引入空间状态仓库
import { useSpaceStore } from '../stores/space'
// 引入统一确认对话框工具函数
import { confirmDialog } from '../components/ui/dialog'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

/**
 * 文档需求条目结构
 */
type DocRequest = {
  /** 需求唯一标识 */
  id: string
  /** 需求标题 */
  title: string
  /** 需求详细说明（可为空） */
  description: string | null
  /** 需求处理状态：open 待认领 / claimed 已认领 / resolved 已解决 / closed 已关闭 */
  status: 'open' | 'claimed' | 'resolved' | 'closed'
  /** 点赞投票总数 */
  upvote_count: number
  /** 创建时间 ISO 字符串 */
  created_at: string
}

/**
 * 空间知识库健康度洞察统计结构
 */
type Insights = {
  /** 文档总数 */
  doc_count: number
  /** 过期或待维护文档数 */
  stale_doc_count: number
  /** 待处理文档需求数 */
  open_request_count: number
  /** 问答未命中/无答案次数 */
  no_answer_count: number
  /** 问答踩/负向反馈次数 */
  downvote_count: number
  /** 高频文档标签统计列表（tag 为标签名，count 为出现次数） */
  top_tags: { tag: string; count: number }[]
  /** 可选的高频盲点检索词统计列表（tag 为词条名，count 为出现次数） */
  top_terms?: { tag: string; count: number }[]
}

/**
 * 空间知识周报摘要结构
 */
type WeeklyDigest = {
  /** 空间名称 */
  space_name: string
  /** 统计周期开始日期 */
  period_start: string
  /** 统计周期结束日期 */
  period_end: string
  /** 周期内新增文档数 */
  new_docs_count: number
  /** 周期内更新文档数 */
  updated_count: number
  /** 当前过期文档数 */
  stale_count: number
  /** 当前待处理需求数 */
  open_requests_count: number
  /** 周期内累计学习打卡时长（分钟） */
  checkin_minutes: number
  /** 周期内活跃学习人数 */
  active_learners: number
  /** 盲点高频词条列表（tag 为词条，count 为频次） */
  blind_spot_terms: { tag: string; count: number }[]
  /** 周期内新增文档简要列表（id 为文档标识，title 为标题） */
  new_docs: { id: string; title: string }[]
  /** 学习时长排行列表（display_name 为展示名，minutes 为分钟数，count 为打卡次数） */
  top_learners: { display_name: string; minutes: number; count: number }[]
}

// 国际化翻译函数
const { t } = useI18n()
// 空间状态仓库实例
const spaces = useSpaceStore()
// 路由跳转实例
const router = useRouter()
// 当前空间的文档需求列表
const items = ref<DocRequest[]>([])
// 当前空间的洞察 KPI 与标签/词条统计（未加载时为 null）
const insights = ref<Insights | null>(null)
// 当前空间的知识周报数据（接口异常或无数据时为 null）
const digest = ref<WeeklyDigest | null>(null)
// 周报推送成功提示文案
const digestNotice = ref('')
// 周报推送进行中状态，用于禁用重复点击
const pushingDigest = ref(false)
// 新建需求表单标题输入
const title = ref('')
// 新建需求表单描述输入
const description = ref('')
// 页面级错误提示文案
const err = ref('')
// 当前处于行内编辑态的需求 ID（null 表示未编辑）
const editingId = ref<string | null>(null)
// 行内编辑态标题输入
const editTitle = ref('')
// 行内编辑态描述输入
const editDesc = ref('')

// 合并个人空间与团队空间列表，供顶栏空间下拉框展示
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

// 文档需求状态码到国际化展示文案的映射表
const statusLabels = computed<Record<string, string>>(() => ({
  open: t('views.docRequests.statuses.open'),
  claimed: t('views.docRequests.statuses.claimed'),
  resolved: t('views.docRequests.statuses.resolved'),
  closed: t('views.docRequests.statuses.closed'),
}))

/**
 * 获取需求状态对应的本地化展示文案
 * @param status 需求状态码
 * @returns 映射后的中文或当前语言标签，未知状态原样返回
 */
function statusLabel(status: string) {
  // 优先取映射表文案，缺失时回退原始状态值
  return statusLabels.value[status] || status
}

/**
 * 并行加载当前空间的文档需求、洞察统计与周报摘要
 * @returns Promise<void>
 */
async function load() {
  // 未选中空间时直接跳过请求
  if (!spaces.currentId) return
  // 清空旧错误提示
  err.value = ''
  // 并行拉取需求列表、洞察指标和周报数据
  try {
    // 使用 Promise.all 并发请求三个接口，周报失败时降级为 null 不阻塞主内容
    const [reqs, ins, dg] = await Promise.all([
      api<DocRequest[]>(`/api/v1/spaces/${spaces.currentId}/doc-requests`),
      api<Insights>(`/api/v1/spaces/${spaces.currentId}/insights`),
      api<WeeklyDigest>(`/api/v1/spaces/${spaces.currentId}/weekly-digest`).catch(() => null),
    ])
    // 更新文档需求列表状态
    items.value = reqs
    // 更新洞察 KPI 与词条统计状态
    insights.value = ins
    // 更新周报摘要状态
    digest.value = dg
  } catch (e) {
    // 优先展示后端业务错误消息，否则展示通用加载失败文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.loadFailed')
  }
}

/**
 * 在当前空间下新建一条文档需求并刷新列表
 * @returns Promise<void>
 */
async function createReq() {
  // 缺少空间 ID 或标题去空格后为空时忽略提交
  if (!spaces.currentId || !title.value.trim()) return
  // 清空旧错误提示
  err.value = ''
  // 调用创建需求接口
  try {
    // 发送新建请求，标题与描述均去除首尾空白
    await api(`/api/v1/spaces/${spaces.currentId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: title.value.trim(), description: description.value.trim() }),
    })
    // 提交成功后清空表单标题输入
    title.value = ''
    // 提交成功后清空表单描述输入
    description.value = ''
    // 重新加载页面数据以同步最新需求与 KPI
    await load()
  } catch (e) {
    // 记录创建失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.createFailed')
  }
}

/**
 * 对指定文档需求执行状态流转或互动操作
 * @param id 需求唯一标识
 * @param action 操作类型：upvote 点赞 / claim 认领 / resolve 标记解决
 * @returns Promise<void>
 */
async function act(id: string, action: 'upvote' | 'claim' | 'resolve') {
  // 清空旧错误提示
  err.value = ''
  // 发起对应动作的 POST 请求
  try {
    // 调用需求动作接口
    await api(`/api/v1/doc-requests/${id}/${action}`, { method: 'POST', body: JSON.stringify({}) })
    // 操作完成后刷新需求列表与 KPI 计数
    await load()
  } catch (e) {
    // 记录操作失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.actionFailed')
  }
}

/**
 * 切换指定需求的行内编辑态并回填表单字段
 * @param it 目标文档需求对象
 * @returns void
 */
function startEdit(it: DocRequest) {
  // 若再次点击当前编辑项则收起编辑框，否则切换为目标项 ID
  editingId.value = editingId.value === it.id ? null : it.id
  // 回填当前需求标题
  editTitle.value = it.title
  // 回填当前需求描述（空值归一化为空字符串）
  editDesc.value = it.description || ''
}

/**
 * 保存对文档需求标题和描述的修改
 * @param it 正在编辑的文档需求对象
 * @returns Promise<void>
 */
async function saveEdit(it: DocRequest) {
  // 标题去空格后为空时阻止提交
  if (!editTitle.value.trim()) return
  // 清空旧错误提示
  err.value = ''
  // 发起 PATCH 请求更新需求内容
  try {
    // 提交去除首尾空白后的标题和描述
    await api(`/api/v1/doc-requests/${it.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ title: editTitle.value.trim(), description: editDesc.value.trim() }),
    })
    // 退出编辑态
    editingId.value = null
    // 刷新页面数据
    await load()
  } catch (e) {
    // 记录编辑失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.editFailed')
  }
}

/**
 * 弹窗确认后删除指定文档需求
 * @param it 待删除的文档需求对象
 * @returns Promise<void>
 */
async function removeReq(it: DocRequest) {
  // 弹出危险样式确认对话框等待用户确认
  const confirmed = await confirmDialog({
    title: t('views.docRequests.deleteConfirm.title'),
    message: t('views.docRequests.deleteConfirm.message', { title: it.title }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消确认时终止删除流程
  if (!confirmed) return
  // 清空旧错误提示
  err.value = ''
  // 调用删除接口
  try {
    // 按需求 ID 发起 DELETE 请求
    await api(`/api/v1/doc-requests/${it.id}`, { method: 'DELETE' })
    // 删除成功后重新加载列表与指标
    await load()
  } catch (e) {
    // 记录删除失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.deleteFailed')
  }
}

/**
 * 手动触发推送当前空间的知识周报
 * @returns Promise<void>
 */
async function pushDigest() {
  // 未选中空间时直接返回
  if (!spaces.currentId) return
  // 标记进入推送中状态
  pushingDigest.value = true
  // 清空旧错误提示
  err.value = ''
  // 清空上次推送成功提示
  digestNotice.value = ''
  // 调用周报推送接口
  try {
    // 发送 POST 请求执行周报推送
    await api(`/api/v1/spaces/${spaces.currentId}/weekly-digest/push`, { method: 'POST' })
    // 写入推送成功通知文案
    digestNotice.value = t('views.docRequests.digest.pushSuccess')
  } catch (e) {
    // 记录推送失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.pushDigestFailed')
  } finally {
    // 复位推送中状态
    pushingDigest.value = false
  }
}

/**
 * 基于需求或盲点词条创建一份 FAQ 文档并跳转至编辑器打开
 * @param faqTitle FAQ 文档标题
 * @param desc 可选的问题现象或需求描述
 * @returns Promise<void>
 */
async function createFAQ(faqTitle: string, desc?: string | null) {
  // 未选中空间时直接返回
  if (!spaces.currentId) return
  // 清空旧错误提示
  err.value = ''
  // 创建 FAQ 文档并跳转至工作区
  try {
    // 使用国际化 FAQ 模板创建非文件夹文档
    const doc = await api<{ id: string }>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: faqTitle,
        doc_type: 'faq',
        content_md: t('views.docRequests.faqTemplate', { title: faqTitle, symptom: desc || faqTitle }),
      }),
    })
    // 导航到工作区并携带新文档 ID 参数
    void router.push({ path: '/app', query: { doc: doc.id } })
  } catch (e) {
    // 记录创建 FAQ 失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.docRequests.errors.createFaqFailed')
  }
}

// 挂载后先加载空间列表，再拉取当前空间的需求、洞察与周报数据
onMounted(async () => {
  // 拉取个人和团队空间列表并初始化当前空间
  await spaces.load()
  // 加载当前空间页面数据
  await load()
})
// 当前空间切换时自动重新拉取数据
watch(() => spaces.currentId, () => void load())
</script>

<template>
  <!-- 文档需求与洞察页主容器 -->
  <div class="page">
    <!-- 顶部导航栏：返回工作区、页面标题、空间选择器与语言切换 -->
    <header class="top">
      <!-- 返回工作区链接 -->
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />{{ t('common.actions.backToWorkspace') }}</RouterLink>
      <!-- 页面图标 -->
      <FileQuestion :size="16" />
      <!-- 页面标题 -->
      <strong>{{ t('views.docRequests.title') }}</strong>
      <!-- 空间切换下拉框 -->
      <select class="sp-sel" :value="spaces.currentId" @change="spaces.select(($event.target as HTMLSelectElement).value)">
        <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
      </select>
      <!-- 界面语言切换控件 -->
      <LocaleToggle />
    </header>

    <!-- 页面主内容区域 -->
    <main class="main">
      <!-- 页面级错误提示 -->
      <p v-if="err" class="err">{{ err }}</p>

      <!-- 知识库健康度核心 KPI 指标网格 -->
      <section v-if="insights" class="kpi-grid">
        <!-- 文档总数 -->
        <div class="kpi"><span>{{ t('views.docRequests.kpi.totalDocs') }}</span><strong>{{ insights.doc_count }}</strong></div>
        <!-- 过期文档数（警示色） -->
        <div class="kpi warn"><span>{{ t('views.docRequests.kpi.staleDocs') }}</span><strong>{{ insights.stale_doc_count }}</strong></div>
        <!-- 待处理需求数 -->
        <div class="kpi"><span>{{ t('views.docRequests.kpi.openRequests') }}</span><strong>{{ insights.open_request_count }}</strong></div>
        <!-- 无答案问答数（警示色） -->
        <div class="kpi warn"><span>{{ t('views.docRequests.kpi.noAnswer') }}</span><strong>{{ insights.no_answer_count }}</strong></div>
        <!-- 负向评价问答数（警示色） -->
        <div class="kpi warn"><span>{{ t('views.docRequests.kpi.downvotes') }}</span><strong>{{ insights.downvote_count }}</strong></div>
      </section>

      <!-- 知识周报摘要与推送卡片 -->
      <section v-if="digest" class="card">
        <!-- 周报标题与手动推送按钮 -->
        <div class="req-head">
          <strong>{{ t('views.docRequests.digest.title', { start: digest.period_start, end: digest.period_end }) }}</strong>
          <button type="button" class="ghost" :disabled="pushingDigest" @click="pushDigest">
            <Send :size="13" />{{ pushingDigest ? t('views.docRequests.digest.pushing') : t('views.docRequests.digest.pushBtn') }}
          </button>
        </div>
        <!-- 周报统计摘要文本 -->
        <p class="muted">
          {{ t('views.docRequests.digest.summary', { newDocs: digest.new_docs_count, updated: digest.updated_count, stale: digest.stale_count, minutes: digest.checkin_minutes, learners: digest.active_learners }) }}
        </p>
        <!-- 周报推送成功提示 -->
        <p v-if="digestNotice" class="ok-msg">{{ digestNotice }}</p>
        <!-- 活跃学习者时长标签列表 -->
        <div v-if="digest.top_learners.length" class="tags">
          <span v-for="l in digest.top_learners" :key="l.display_name" class="tag">
            {{ t('views.docRequests.digest.learnerMinutes', { name: l.display_name, minutes: l.minutes }) }}
          </span>
        </div>
      </section>

      <!-- 高频标签与问答盲点高频词条卡片 -->
      <section v-if="insights?.top_tags.length || insights?.top_terms?.length" class="card">
        <!-- 高频文档标签区域 -->
        <template v-if="insights?.top_tags.length">
          <strong>{{ t('views.docRequests.tags.topTags') }}</strong>
          <div class="tags">
            <span v-for="t in insights.top_tags" :key="t.tag" class="tag">#{{ t.tag }} ({{ t.count }})</span>
          </div>
        </template>
        <!-- 高频盲点词条区域，点击可一键创建对应 FAQ -->
        <template v-if="insights?.top_terms?.length">
          <strong>{{ t('views.docRequests.tags.topTerms') }}</strong>
          <div class="tags">
            <button v-for="term in insights.top_terms" :key="term.tag" type="button" class="term-btn" @click="createFAQ(`FAQ: ${term.tag}`)">
              <FilePlus2 :size="11" />{{ term.tag }} ({{ term.count }})
            </button>
          </div>
        </template>
      </section>

      <!-- 发起新文档需求表单卡片 -->
      <section class="card">
        <strong>{{ t('views.docRequests.form.title') }}</strong>
        <!-- 新建需求提交表单 -->
        <form class="form" @submit.prevent="createReq">
          <!-- 需求标题输入 -->
          <input v-model="title" required :placeholder="t('views.docRequests.form.titlePlaceholder')" />
          <!-- 需求补充说明与提交按钮行 -->
          <div class="row">
            <input v-model="description" :placeholder="t('views.docRequests.form.descPlaceholder')" />
            <button type="submit" class="primary"><Plus :size="14" />{{ t('views.docRequests.form.submit') }}</button>
          </div>
        </form>
      </section>

      <!-- 文档需求列表与空态切换区域 -->
      <div v-if="!items.length" class="card muted">{{ t('views.docRequests.empty') }}</div>
      <div v-else class="list">
        <!-- 单条文档需求卡片 -->
        <article v-for="it in items" :key="it.id" class="card req">
          <!-- 卡片头部：标题与状态徽章 -->
          <div class="req-head">
            <strong>{{ it.title }}</strong>
            <span class="pill" :class="it.status">{{ statusLabel(it.status) }}</span>
          </div>
          <!-- 可选的需求详细描述 -->
          <p v-if="it.description" class="muted">{{ it.description }}</p>
          <!-- 需求操作按钮组：点赞、认领、解决、生成 FAQ、编辑、删除 -->
          <div class="actions">
            <button type="button" class="ghost" @click="act(it.id, 'upvote')"><ThumbsUp :size="13" />{{ t('views.docRequests.actions.upvote', { count: it.upvote_count }) }}</button>
            <button v-if="it.status === 'open'" type="button" class="ghost" @click="act(it.id, 'claim')"><Hand :size="13" />{{ t('views.docRequests.actions.claim') }}</button>
            <button v-if="it.status !== 'resolved'" type="button" class="ghost" @click="act(it.id, 'resolve')"><CheckCircle2 :size="13" />{{ t('views.docRequests.actions.resolve') }}</button>
            <button type="button" class="ghost" @click="createFAQ(it.title, it.description)"><FilePlus2 :size="13" />{{ t('views.docRequests.actions.createFaq') }}</button>
            <button type="button" class="ghost" :title="t('common.actions.edit')" @click="startEdit(it)"><Pencil :size="13" /></button>
            <button type="button" class="ghost danger" :title="t('common.actions.delete')" @click="removeReq(it)"><Trash2 :size="13" /></button>
          </div>
          <!-- 行内编辑需求表单 -->
          <form v-if="editingId === it.id" class="form" @submit.prevent="saveEdit(it)">
            <input v-model="editTitle" required :placeholder="t('views.docRequests.edit.titlePlaceholder')" />
            <div class="row">
              <input v-model="editDesc" :placeholder="t('views.docRequests.edit.descPlaceholder')" />
              <button type="button" class="ghost" @click="editingId = null">{{ t('common.actions.cancel') }}</button>
              <button type="submit" class="primary">{{ t('common.actions.save') }}</button>
            </div>
          </form>
        </article>
      </div>
    </main>
  </div>
</template>

<style scoped>
/* 页面整体网格骨架：顶部 52px 栏与自适应主区域 */
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
/* 顶部导航栏布局 */
.top { display: flex; align-items: center; gap: 12px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
/* 返回工作区链接样式 */
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
/* 顶栏空间选择器（靠右对齐） */
.sp-sel { margin-left: auto; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; font-size: 13px; }
/* 主内容居中容器 */
.main { padding: 20px; max-width: 980px; width: 100%; margin: 0 auto; display: grid; align-content: start; gap: 14px; }
/* KPI 指标卡片自适应网格 */
.kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; }
/* 单个 KPI 指标卡片 */
.kpi { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 4px; }
/* KPI 标签文字 */
.kpi span { font-size: 11px; color: var(--text-muted); }
/* KPI 数值突出显示 */
.kpi strong { font-size: 22px; }
/* 警示态 KPI 数值颜色 */
.kpi.warn strong { color: var(--accent-warning); }
/* 通用内容卡片样式 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
/* 横向换行弹性容器：标签、表单行、操作组与卡片头 */
.tags, .row, .actions, .req-head { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
/* 卡片头部左右两端对齐 */
.req-head { justify-content: space-between; }
/* 普通标签胶囊样式 */
.tag { background: var(--bg-elevated); color: var(--accent-primary); padding: 2px 8px; border-radius: 999px; font-size: 12px; }
/* 可点击的盲点高频词条按钮样式 */
.term-btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-warning) 45%, transparent); background: color-mix(in srgb, var(--accent-warning) 10%, transparent); color: var(--accent-warning); padding: 2px 8px; border-radius: 999px; font-size: 12px; cursor: pointer; }
/* 表单纵向间距 */
.form { display: grid; gap: 8px; }
/* 表单行内输入框占满剩余宽度 */
.row input { flex: 1; }
/* 表单输入框统一样式 */
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
/* 需求列表纵向间距 */
.list { display: grid; gap: 10px; }
/* 需求状态徽章基础样式 */
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); }
/* 已解决状态徽章文字颜色 */
.pill.resolved { color: var(--accent-success); }
/* 已认领状态徽章文字颜色 */
.pill.claimed { color: var(--accent-warning); }
/* 主次按钮共享尺寸与图标排版 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
/* 主操作按钮样式 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 幽灵次操作按钮样式 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 次要弱化说明文本 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
/* 错误提示文案 */
.err { color: #f87171; font-size: 13px; margin: 0; }
/* 成功提示文案 */
.ok-msg { color: var(--accent-success); font-size: 12px; margin: 0; }
</style>