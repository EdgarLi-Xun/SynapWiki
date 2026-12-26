<script setup lang="ts">
/**
 * 组件职责：设置页「审计日志」管理面板（仅管理员可见完整内容），
 * 提供统计概览卡片、多条件筛选查询、分页列表、行内详情展开、
 * Request ID 复制以及带鉴权刷新的 CSV 导出能力。
 */
// 引入 Vue 计算属性、挂载钩子与响应式引用。
import { computed, onMounted, ref } from 'vue'
// 引入国际化翻译 Hook。
import { useI18n } from 'vue-i18n'
// 引入面板操作与状态所需的 lucide 图标组件。
import { ChevronDown, ChevronRight, Copy, Download, RefreshCw, ScrollText, Search } from 'lucide-vue-next'
// 引入统一 API 请求封装与自定义错误类。
import { api, ApiClientError } from '../../lib/api'
// 引入统一日期时间格式化工具。
import { formatDateTime } from '../../i18n'
// 引入用户认证与角色状态 Store。
import { useAuthStore } from '../../stores/auth'

/**
 * 审计日志分类筛选选项结构。
 */
type CategoryOption = {
  /** 分类唯一键名。 */
  key: string
  /** 服务端返回的默认展示名称。 */
  label: string
}

/**
 * 单条审计日志记录结构。
 */
type AuditRecord = {
  /** 审计记录唯一标识。 */
  id: string
  /** 操作者用户 ID（系统操作时为 null）。 */
  actor_id: string | null
  /** 操作者显示名称。 */
  actor_name: string
  /** 操作者角色标识。 */
  actor_role: string
  /** 具体操作动作代码。 */
  action: string
  /** 所属业务分类键名。 */
  category: string
  /** 目标资源类型。 */
  resource_type: string
  /** 目标资源 ID。 */
  resource_id: string
  /** 目标资源显示名称。 */
  resource_name: string
  /** 执行结果：success 成功、failure 失败、denied 拒绝。 */
  outcome: 'success' | 'failure' | 'denied'
  /** 客户端来源 IP 地址。 */
  ip_address: string
  /** 客户端 User-Agent 字符串。 */
  user_agent: string
  /** 链路追踪 Request ID。 */
  request_id: string
  /** 操作摘要说明。 */
  summary: string
  /** 结构化扩展详情对象。 */
  details: Record<string, unknown>
  /** 记录创建时间（ISO 字符串）。 */
  created_at: string
}

/**
 * 审计日志分页查询接口返回结构。
 */
type AuditListResult = {
  /** 当前页审计记录数组。 */
  items: AuditRecord[]
  /** 符合筛选条件的记录总数。 */
  total: number
  /** 当前页码（从 1 开始）。 */
  page: number
  /** 每页条数。 */
  page_size: number
}

/**
 * 审计日志元数据与统计接口返回结构。
 */
type AuditMeta = {
  /** 可选分类列表。 */
  categories: CategoryOption[]
  /** 已注册的操作动作列表。 */
  actions: string[]
  /** 审计统计概览。 */
  stats: {
    /** 历史累计总数。 */
    total: number
    /** 最近 24 小时记录数。 */
    last_24h: number
    /** 最近 7 天记录数。 */
    last_7d: number
    /** 最近 24 小时失败/拒绝记录数。 */
    failures_24h: number
  }
}

// 获取国际化翻译函数。
const { t } = useI18n()
// 获取认证状态 Store 实例（用于校验管理员权限）。
const auth = useAuthStore()

// 前端已内置 i18n 文案的已知审计分类键集合。
const knownCategoryKeys = new Set([
  'auth',
  'security',
  'model',
  'space',
  'document',
  'backup',
  'integration',
  'audit',
])

// 当前页审计日志列表数据。
const items = ref<AuditRecord[]>([])
// 当前筛选条件下审计日志总条数。
const total = ref(0)
// 当前所在页码（默认第 1 页）。
const page = ref(1)
// 固定每页查询条数。
const pageSize = 30
// 审计元数据与顶部统计概览状态，预置默认分类防止初次渲染为空。
const meta = ref<AuditMeta>({
  categories: [
    { key: 'auth', label: 'auth' },
    { key: 'security', label: 'security' },
    { key: 'model', label: 'model' },
    { key: 'space', label: 'space' },
    { key: 'document', label: 'document' },
    { key: 'backup', label: 'backup' },
    { key: 'integration', label: 'integration' },
    { key: 'audit', label: 'audit' },
  ],
  actions: [],
  stats: {
    total: 0,
    last_24h: 0,
    last_7d: 0,
    failures_24h: 0,
  },
})

// 筛选条件：业务分类。
const category = ref('')
// 筛选条件：执行结果。
const outcome = ref('')
// 筛选条件：起始日期（YYYY-MM-DD）。
const dateFrom = ref('')
// 筛选条件：结束日期（YYYY-MM-DD）。
const dateTo = ref('')
// 筛选条件：搜索关键词。
const keyword = ref('')
// 当前展开详情行的记录 ID（null 表示全部折叠）。
const expandedId = ref<string | null>(null)

// 列表加载中状态标记。
const loading = ref(false)
// CSV 导出进行中状态标记。
const exporting = ref(false)
// 当前面板错误提示文案。
const err = ref('')
// 当前面板成功/状态提示文案。
const notice = ref('')

// 计算总页数，至少为 1 页。
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

/**
 * 解析审计分类的本地化展示名称。
 * @param key 分类键名
 * @param fallback 服务端回退显示名
 */
function categoryLabel(key: string, fallback?: string): string {
  // 已配置的已知分类优先走前端国际化文案。
  if (knownCategoryKeys.has(key)) return t(`settings.audit.categories.${key}`)
  // 未知扩展分类回退使用服务端标签或原始键名。
  return fallback || key
}

// 预计算分类键名到本地化文案的映射表，供表格行快速查表。
const categoryLabelMap = computed<Record<string, string>>(() => {
  // 初始化空映射对象。
  const map: Record<string, string> = {}
  // 遍历元数据分类填充显示文案。
  for (const c of meta.value.categories) {
    // 写入单个分类对应的本地化名称。
    map[c.key] = categoryLabel(c.key, c.label)
  }
  return map
})

// 执行结果枚举值到本地化文案的映射表。
const outcomeLabelMap = computed<Record<AuditRecord['outcome'], string>>(() => ({
  success: t('settings.audit.outcomes.success'),
  failure: t('settings.audit.outcomes.failure'),
  denied: t('settings.audit.outcomes.denied'),
}))

// 操作者角色标识到本地化文案的映射表。
const roleLabelMap = computed<Record<string, string>>(() => ({
  admin: t('settings.roles.admin'),
  member: t('settings.roles.member'),
  viewer: t('settings.roles.viewer'),
}))

/**
 * 组装查询或导出共用的 URL 筛选参数对象。
 * @param includePagination 是否附加分页参数 page 与 page_size
 */
function buildFilterParams(includePagination: boolean): URLSearchParams {
  // 创建空的 URL 查询参数容器。
  const params = new URLSearchParams()
  // 列表查询时附带当前页码与每页条数。
  if (includePagination) {
    params.set('page', String(page.value))
    params.set('page_size', String(pageSize))
  }
  // 附加业务分类筛选条件。
  if (category.value) params.set('category', category.value)
  // 附加执行结果筛选条件。
  if (outcome.value) params.set('outcome', outcome.value)
  // 附加起始日期筛选条件。
  if (dateFrom.value) params.set('from', dateFrom.value)
  // 附加结束日期筛选条件。
  if (dateTo.value) params.set('to', dateTo.value)
  // 附加去除首尾空白后的关键词搜索条件。
  if (keyword.value.trim()) params.set('q', keyword.value.trim())
  return params
}

/**
 * 加载审计日志元数据与统计卡片数据。
 */
async function loadMeta() {
  // 非管理员不请求审计管理接口。
  if (!auth.isAdmin) return
  try {
    // 拉取元数据与统计信息并覆盖本地状态。
    meta.value = await api<AuditMeta>('/api/v1/audit-logs/meta')
  } catch {
    // 元数据失败时保持主列表报错提示。
  }
}

/**
 * 按当前筛选条件与页码拉取审计日志列表。
 */
async function loadLogs() {
  // 非管理员直接跳过请求。
  if (!auth.isAdmin) return
  // 开启加载态并清空旧错误提示。
  loading.value = true
  err.value = ''
  try {
    // 序列化包含分页参数的查询字符串。
    const query = buildFilterParams(true).toString()
    // 请求审计日志分页列表接口。
    const res = await api<AuditListResult>(`/api/v1/audit-logs?${query}`)
    // 更新列表数据、总条数与服务端确认页码。
    items.value = res.items
    total.value = res.total
    page.value = res.page
  } catch (e) {
    // 区分 API 业务错误与其他异常并写入错误横幅。
    err.value = e instanceof ApiClientError ? e.message : t('settings.audit.notices.loadFailed')
  } finally {
    // 无论成败均复位加载状态。
    loading.value = false
  }
}

/**
 * 并行刷新审计元数据统计与当前页日志列表。
 */
async function refreshAll() {
  // 清除旧状态通知。
  notice.value = ''
  // 并发拉取元数据与日志列表。
  await Promise.all([loadMeta(), loadLogs()])
}

/**
 * 应用当前筛选条件，回到第 1 页并收起已展开详情。
 */
function applyFilters() {
  // 重置页码为首页。
  page.value = 1
  // 折叠此前展开的详情行。
  expandedId.value = null
  // 异步重新加载日志列表。
  void loadLogs()
}

/**
 * 清空全部筛选条件并重新查询第 1 页日志。
 */
function resetFilters() {
  // 重置分类、结果、日期与关键词输入。
  category.value = ''
  outcome.value = ''
  dateFrom.value = ''
  dateTo.value = ''
  keyword.value = ''
  // 回到首页并折叠详情行。
  page.value = 1
  expandedId.value = null
  // 异步重新拉取全量列表。
  void loadLogs()
}

/**
 * 切换至指定页码并重新查询。
 * @param next 目标页码
 */
function changePage(next: number) {
  // 拦截越界页码或与当前页相同的无效点击。
  if (next < 1 || next > totalPages.value || next === page.value) return
  // 更新页码并收起展开行。
  page.value = next
  expandedId.value = null
  // 异步拉取目标页数据。
  void loadLogs()
}

/**
 * 切换指定记录的详情展开/折叠状态。
 * @param id 审计记录 ID
 */
function toggleExpand(id: string) {
  // 若点击的是已展开行则收起，否则切换为该行 ID。
  expandedId.value = expandedId.value === id ? null : id
}

/**
 * 按 24 小时制格式化日志时间戳。
 * @param iso ISO 时间字符串
 */
function formatTime(iso: string) {
  // 缺少时间字段时显示占位短横线。
  if (!iso) return '-'
  // 调用国际化日期时间格式化函数。
  return formatDateTime(iso, { hour12: false })
}

/**
 * 将扩展详情对象格式化为带缩进的 JSON 文本。
 * @param details 详情对象
 */
function formatDetails(details: Record<string, unknown>) {
  try {
    // 使用 2 空格缩进序列化，空值兜底为空对象。
    return JSON.stringify(details ?? {}, null, 2)
  } catch {
    // 异常或循环引用时返回空 JSON 对象字符串。
    return '{}'
  }
}

/**
 * 复制指定行的 Request ID 到系统剪贴板。
 * @param requestId 链路追踪 Request ID
 */
async function copyRequestId(requestId: string) {
  // 空值不执行复制操作。
  if (!requestId) return
  // 清除旧的通知与错误提示。
  notice.value = ''
  err.value = ''
  try {
    // 优先使用现代 Clipboard API 写入剪贴板。
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(requestId)
    } else {
      // 降级方案：创建隐藏 textarea 执行 execCommand 复制。
      const ta = document.createElement('textarea')
      ta.value = requestId
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    // 提示复制成功。
    notice.value = t('settings.audit.notices.copiedRequestId')
  } catch {
    // 复制失败时写入错误提示。
    err.value = t('settings.audit.notices.copyRequestIdFailed')
  }
}

/**
 * 按当前筛选条件导出 CSV 文件，并在完成后刷新审计统计与列表。
 */
async function exportCSV() {
  // 锁定导出按钮并清空提示。
  exporting.value = true
  err.value = ''
  notice.value = ''
  try {
    // 构造不含分页参数的筛选查询串。
    const query = buildFilterParams(false).toString()
    // 拼接导出接口请求地址。
    const url = query ? `/api/v1/audit-logs/export?${query}` : '/api/v1/audit-logs/export'
    // 发起携带凭证的导出请求。
    let resp = await fetch(url, { credentials: 'include' })
    // 遇到 401 时尝试刷新登录态并重试一次导出请求。
    if (resp.status === 401) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        resp = await fetch(url, { credentials: 'include' })
      }
    }
    // 响应非成功状态时提取错误信息并抛出异常。
    if (!resp.ok) {
      let message = resp.statusText || t('settings.audit.notices.exportFailed')
      try {
        const body = await resp.json()
        if (body?.error?.message) message = body.error.message
      } catch {
        // 保留默认状态文本。
      }
      throw new Error(message)
    }
    // 读取导出文件二进制内容并创建临时下载 URL。
    const blob = await resp.blob()
    const downloadUrl = URL.createObjectURL(blob)
    // 创建临时链接节点并解析服务端推荐文件名。
    const link = document.createElement('a')
    link.href = downloadUrl
    const disposition = resp.headers.get('Content-Disposition') ?? ''
    const match = disposition.match(/filename="([^"]+)"/)
    link.download = match?.[1] ?? 'synapwiki-audit.csv'
    // 触发文件下载并清理临时节点与 URL。
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(downloadUrl)
    // 导出本身可能写入审计记录，提示成功并刷新统计与列表。
    notice.value = t('settings.audit.notices.exported')
    await Promise.all([loadMeta(), loadLogs()])
  } catch (e) {
    // 写入导出失败提示文案。
    err.value = e instanceof Error ? e.message : t('settings.audit.notices.exportErr')
  } finally {
    // 复位导出按钮状态。
    exporting.value = false
  }
}

// 组件挂载后立即拉取元数据统计与首屏日志。
onMounted(() => void refreshAll())
</script>

<template>
  <!-- 审计日志设置面板根容器 -->
  <div class="audit-panel">
    <!-- 顶部标题说明与导出/刷新按钮组 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.audit.title') }}</h1>
        <p class="muted">{{ t('settings.audit.subtitle') }}</p>
      </div>
      <div class="head-actions">
        <button type="button" class="ghost" :disabled="exporting" @click="exportCSV">
          <Download :size="14" />
          {{ exporting ? t('settings.audit.exporting') : t('settings.audit.exportCsv') }}
        </button>
        <button type="button" class="ghost" :disabled="loading" @click="refreshAll">
          <RefreshCw :size="14" :class="{ spin: loading }" />
          {{ t('common.actions.refresh') }}
        </button>
      </div>
    </div>

    <!-- 权限提示、错误与成功状态横幅 -->
    <p v-if="!auth.isAdmin" class="info-banner">{{ t('settings.audit.adminOnly') }}</p>
    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 管理员专属审计工作区 -->
    <template v-if="auth.isAdmin">
      <!-- 审计统计指标概览网格 -->
      <section class="stats-grid" :aria-label="t('settings.audit.statsAria')">
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.audit.statTotal') }}</span>
          <strong class="stat-value">{{ meta.stats.total }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.audit.stat24h') }}</span>
          <strong class="stat-value">{{ meta.stats.last_24h }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.audit.stat7d') }}</span>
          <strong class="stat-value">{{ meta.stats.last_7d }}</strong>
        </div>
        <div class="stat-card" :class="{ alert: meta.stats.failures_24h > 0 }">
          <span class="stat-label">{{ t('settings.audit.statFailures24h') }}</span>
          <strong class="stat-value">{{ meta.stats.failures_24h }}</strong>
        </div>
      </section>

      <!-- 多条件筛选表单 -->
      <form class="filter-card" @submit.prevent="applyFilters">
        <!-- 分类、结果与日期范围下拉/输入框网格 -->
        <div class="filter-grid">
          <label class="field">
            <span>{{ t('settings.audit.categoryLabel') }}</span>
            <select v-model="category" @change="applyFilters">
              <option value="">{{ t('settings.audit.allCategories') }}</option>
              <option v-for="opt in meta.categories" :key="opt.key" :value="opt.key">
                {{ categoryLabel(opt.key, opt.label) }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>{{ t('settings.audit.outcomeLabel') }}</span>
            <select v-model="outcome" @change="applyFilters">
              <option value="">{{ t('settings.audit.allOutcomes') }}</option>
              <option value="success">{{ t('settings.audit.outcomes.success') }}</option>
              <option value="failure">{{ t('settings.audit.outcomes.failure') }}</option>
              <option value="denied">{{ t('settings.audit.outcomes.denied') }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t('settings.audit.dateFromLabel') }}</span>
            <input v-model="dateFrom" type="date" />
          </label>
          <label class="field">
            <span>{{ t('settings.audit.dateToLabel') }}</span>
            <input v-model="dateTo" type="date" />
          </label>
        </div>
        <!-- 关键词搜索框与筛选/重置按钮组 -->
        <div class="search-row">
          <div class="search-box">
            <Search :size="14" class="search-icon" />
            <input
              v-model="keyword"
              type="text"
              :placeholder="t('settings.audit.searchPlaceholder')"
            />
          </div>
          <div class="filter-actions">
            <button type="submit" class="primary">{{ t('settings.audit.filterBtn') }}</button>
            <button type="button" class="ghost" @click="resetFilters">{{ t('common.actions.reset') }}</button>
          </div>
        </div>
      </form>

      <!-- 审计日志数据表卡片（包含加载态、空态、表格及分页栏） -->
      <section class="table-card">
        <!-- 加载态、空态与横向滚动数据表容器 -->
        <div v-if="loading && !items.length" class="state-box muted">{{ t('common.actions.loading') }}</div>
        <div v-else-if="!items.length" class="state-box empty">
          <ScrollText :size="20" />
          <p>{{ t('settings.audit.empty') }}</p>
        </div>
        <div v-else class="table-wrap">
          <table class="audit-table">
            <thead>
              <tr>
                <th class="col-expand" :aria-label="t('settings.audit.expandAria')" />
                <th>{{ t('settings.audit.colTime') }}</th>
                <th>{{ t('settings.audit.colActor') }}</th>
                <th>{{ t('settings.audit.colAction') }}</th>
                <th>{{ t('settings.audit.colOutcome') }}</th>
                <th>{{ t('settings.audit.colSummary') }}</th>
                <th>{{ t('settings.audit.colIp') }}</th>
              </tr>
            </thead>
            <tbody>
              <!-- 逐条渲染主数据行及其可折叠详情行 -->
              <template v-for="item in items" :key="item.id">
                <tr class="row-main" :class="{ expanded: expandedId === item.id }" @click="toggleExpand(item.id)">
                  <td class="col-expand">
                    <ChevronDown v-if="expandedId === item.id" :size="14" />
                    <ChevronRight v-else :size="14" />
                  </td>
                  <td class="cell-time">{{ formatTime(item.created_at) }}</td>
                  <td>
                    <div class="actor-cell">
                      <strong>{{ item.actor_name || t('settings.audit.systemActor') }}</strong>
                      <span v-if="item.actor_role" class="role-tag">{{ roleLabelMap[item.actor_role] || item.actor_role }}</span>
                    </div>
                  </td>
                  <td>
                    <div class="action-cell">
                      <span class="cat-pill">{{ categoryLabelMap[item.category] || categoryLabel(item.category) }}</span>
                      <code>{{ item.action }}</code>
                    </div>
                  </td>
                  <td>
                    <span class="outcome-pill" :class="item.outcome">{{ outcomeLabelMap[item.outcome] || item.outcome }}</span>
                  </td>
                  <td>
                    <div class="summary-cell">
                      <span>{{ item.summary || '-' }}</span>
                      <span v-if="item.resource_name" class="resource-sub">{{ item.resource_name }}</span>
                    </div>
                  </td>
                  <td class="cell-ip"><code>{{ item.ip_address || '-' }}</code></td>
                </tr>
                <!-- 展开后的审计上下文详情行 -->
                <tr v-if="expandedId === item.id" class="row-detail">
                  <td colspan="7">
                    <div class="detail-grid">
                      <!-- Request ID 及复制按钮 -->
                      <div>
                        <span class="detail-label">Request ID</span>
                        <div class="detail-inline">
                          <code>{{ item.request_id || '-' }}</code>
                          <button v-if="item.request_id" type="button" class="icon-btn" :title="t('settings.audit.copyRequestId')" @click.stop="copyRequestId(item.request_id)">
                            <Copy :size="13" />
                          </button>
                        </div>
                      </div>
                      <!-- 资源类型与资源标识 -->
                      <div>
                        <span class="detail-label">{{ t('settings.audit.resourceIdLabel') }}</span>
                        <code>{{ item.resource_type || '-' }} / {{ item.resource_id || '-' }}</code>
                      </div>
                      <!-- 客户端 User-Agent -->
                      <div class="detail-wide">
                        <span class="detail-label">User-Agent</span>
                        <span class="detail-text">{{ item.user_agent || '-' }}</span>
                      </div>
                      <!-- 格式化后的 JSON 详情 -->
                      <div class="detail-wide">
                        <span class="detail-label">{{ t('settings.audit.detailsLabel') }}</span>
                        <pre class="detail-json">{{ formatDetails(item.details) }}</pre>
                      </div>
                    </div>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>

        <!-- 底部分页统计信息与翻页按钮组 -->
        <footer v-if="total > 0" class="pager">
          <span class="muted">{{ t('settings.audit.pagerTotal', { total, page, totalPages }) }}</span>
          <div class="pager-actions">
            <button type="button" class="ghost" :disabled="page <= 1 || loading" @click="changePage(page - 1)">{{ t('settings.audit.prevPage') }}</button>
            <button type="button" class="ghost" :disabled="page >= totalPages || loading" @click="changePage(page + 1)">{{ t('settings.audit.nextPage') }}</button>
          </div>
        </footer>
      </section>
    </template>
  </div>
</template>

<style scoped>
/* 面板根布局：模块间纵向均匀间距 */
.audit-panel { display: grid; gap: 16px; }
/* 顶部标题区与操作按钮组布局 */
.head-row { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.head-actions { display: flex; gap: 8px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 顶部 4 列统计卡片网格 */
.stats-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.stat-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px 14px; display: grid; gap: 4px; }
/* 24 小时失败数大于 0 时的高亮警告卡片 */
.stat-card.alert { border-color: color-mix(in srgb, var(--accent-warning) 50%, transparent); background: var(--accent-warning-soft); }
.stat-label { font-size: 12px; color: var(--text-muted); }
/* 统计数值启用等宽数字避免刷新抖动 */
.stat-value { font-size: 22px; font-variant-numeric: tabular-nums; color: var(--text-primary); }
/* 筛选表单卡片与表格卡片共用表面容器 */
.filter-card, .table-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; }
.filter-card { display: grid; gap: 10px; }
.filter-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.field { display: grid; gap: 4px; font-size: 12px; color: var(--text-secondary); }
.field select, .field input, .search-box input { border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 7px 10px; font-size: 13px; }
/* 搜索框与按钮行布局 */
.search-row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.search-box { position: relative; flex: 1; min-width: 220px; display: flex; align-items: center; }
.search-icon { position: absolute; left: 10px; color: var(--text-muted); pointer-events: none; }
.search-box input { width: 100%; padding-left: 30px; }
.filter-actions { display: flex; gap: 8px; }
/* 表格卡片去除内边距以让表头贴边，并开启横向溢出滚动 */
.table-card { padding: 0; overflow: hidden; }
.table-wrap { overflow-x: auto; }
.audit-table { width: 100%; border-collapse: collapse; font-size: 12px; min-width: 720px; }
.audit-table th, .audit-table td { text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border-subtle); vertical-align: top; }
.audit-table th { background: var(--bg-elevated); color: var(--text-muted); font-weight: 600; white-space: nowrap; }
.col-expand { width: 28px; color: var(--text-muted); }
/* 主数据行可点击展开及悬停/展开高亮态 */
.row-main { cursor: pointer; }
.row-main:hover { background: var(--bg-elevated); }
.row-main.expanded { background: var(--accent-soft); }
.cell-time { white-space: nowrap; font-variant-numeric: tabular-nums; color: var(--text-secondary); }
.cell-ip code { font-size: 11px; color: var(--text-secondary); }
/* 操作者、动作、结果徽章与摘要单元格排版 */
.actor-cell { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.role-tag { font-size: 10px; padding: 1px 6px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); border: 1px solid var(--border-subtle); }
.action-cell { display: grid; gap: 3px; }
.action-cell code { font-size: 11px; color: var(--text-secondary); }
.cat-pill { display: inline-flex; width: fit-content; font-size: 10px; padding: 1px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-primary); }
.outcome-pill { display: inline-flex; align-items: center; border-radius: 999px; padding: 2px 8px; font-size: 11px; font-weight: 600; white-space: nowrap; }
.outcome-pill.success { background: var(--accent-success-soft); color: var(--accent-success); }
.outcome-pill.failure { background: var(--accent-danger-soft); color: var(--accent-danger); }
.outcome-pill.denied { background: var(--accent-warning-soft); color: var(--accent-warning); }
.summary-cell { display: grid; gap: 2px; max-width: 280px; word-break: break-word; }
.resource-sub { font-size: 11px; color: var(--text-muted); }
/* 展开详情子行及双列网格布局 */
.row-detail td { background: var(--bg-canvas); padding: 12px 16px; }
.detail-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 16px; }
.detail-wide { grid-column: 1 / -1; }
.detail-label { display: block; font-size: 11px; color: var(--text-muted); margin-bottom: 4px; }
.detail-inline { display: flex; align-items: center; gap: 6px; }
.detail-text { font-size: 12px; color: var(--text-secondary); word-break: break-all; }
.detail-json { margin: 0; padding: 10px; border-radius: 8px; background: var(--bg-surface); border: 1px solid var(--border-subtle); color: var(--text-primary); font-size: 11px; overflow-x: auto; max-height: 220px; }
.icon-btn { display: inline-flex; align-items: center; justify-content: center; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 6px; padding: 3px 6px; cursor: pointer; }
/* 加载态与空态占位容器 */
.state-box { padding: 36px 16px; text-align: center; }
.state-box.empty { display: grid; justify-items: center; gap: 8px; color: var(--text-muted); }
.state-box.empty p { margin: 0; font-size: 13px; }
/* 底部分页栏布局 */
.pager { display: flex; justify-content: space-between; align-items: center; padding: 10px 14px; border-top: 1px solid var(--border-subtle); gap: 12px; flex-wrap: wrap; }
.pager-actions { display: flex; gap: 8px; }
/* 权限、错误与成功提示横幅 */
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 按钮基础与禁用态样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:disabled, .primary:disabled { opacity: 0.55; cursor: not-allowed; }
/* 刷新图标加载旋转动画 */
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
/* 响应式断点：平板与窄屏降列 */
@media (max-width: 900px) {
  .stats-grid, .filter-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .detail-grid { grid-template-columns: 1fr; }
}
@media (max-width: 520px) {
  .stats-grid, .filter-grid { grid-template-columns: 1fr; }
}
</style>
