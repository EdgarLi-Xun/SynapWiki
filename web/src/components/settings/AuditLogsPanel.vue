<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ChevronDown, ChevronRight, Copy, Download, RefreshCw, ScrollText, Search } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'

type CategoryOption = {
  key: string
  label: string
}

type AuditRecord = {
  id: string
  actor_id: string | null
  actor_name: string
  actor_role: string
  action: string
  category: string
  resource_type: string
  resource_id: string
  resource_name: string
  outcome: 'success' | 'failure' | 'denied'
  ip_address: string
  user_agent: string
  request_id: string
  summary: string
  details: Record<string, unknown>
  created_at: string
}

type AuditListResult = {
  items: AuditRecord[]
  total: number
  page: number
  page_size: number
}

type AuditMeta = {
  categories: CategoryOption[]
  actions: string[]
  stats: {
    total: number
    last_24h: number
    last_7d: number
    failures_24h: number
  }
}

const auth = useAuthStore()

const items = ref<AuditRecord[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 30
const meta = ref<AuditMeta>({
  categories: [
    { key: 'auth', label: '认证与账号' },
    { key: 'security', label: '安全与令牌' },
    { key: 'model', label: '模型配置' },
    { key: 'space', label: '空间与成员' },
    { key: 'document', label: '文档操作' },
    { key: 'backup', label: '备份与恢复' },
    { key: 'integration', label: '集成与分享' },
    { key: 'audit', label: '审计管理' },
  ],
  actions: [],
  stats: {
    total: 0,
    last_24h: 0,
    last_7d: 0,
    failures_24h: 0,
  },
})

const category = ref('')
const outcome = ref('')
const dateFrom = ref('')
const dateTo = ref('')
const keyword = ref('')
const expandedId = ref<string | null>(null)

const loading = ref(false)
const exporting = ref(false)
const err = ref('')
const notice = ref('')

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

const categoryLabelMap = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {}
  for (const c of meta.value.categories) {
    map[c.key] = c.label
  }
  return map
})

const outcomeLabelMap: Record<AuditRecord['outcome'], string> = {
  success: '成功',
  failure: '失败',
  denied: '已拒绝',
}

const roleLabelMap: Record<string, string> = {
  admin: '管理员',
  member: '成员',
  viewer: '访客',
}

function buildFilterParams(includePagination: boolean): URLSearchParams {
  const params = new URLSearchParams()
  if (includePagination) {
    params.set('page', String(page.value))
    params.set('page_size', String(pageSize))
  }
  if (category.value) params.set('category', category.value)
  if (outcome.value) params.set('outcome', outcome.value)
  if (dateFrom.value) params.set('from', dateFrom.value)
  if (dateTo.value) params.set('to', dateTo.value)
  if (keyword.value.trim()) params.set('q', keyword.value.trim())
  return params
}

async function loadMeta() {
  if (!auth.isAdmin) return
  try {
    meta.value = await api<AuditMeta>('/api/v1/audit-logs/meta')
  } catch {
    // 元数据失败时保持主列表报错提示。
  }
}

async function loadLogs() {
  if (!auth.isAdmin) return
  loading.value = true
  err.value = ''
  try {
    const query = buildFilterParams(true).toString()
    const res = await api<AuditListResult>(`/api/v1/audit-logs?${query}`)
    items.value = res.items
    total.value = res.total
    page.value = res.page
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载操作日志失败'
  } finally {
    loading.value = false
  }
}

async function refreshAll() {
  notice.value = ''
  await Promise.all([loadMeta(), loadLogs()])
}

function applyFilters() {
  page.value = 1
  expandedId.value = null
  void loadLogs()
}

function resetFilters() {
  category.value = ''
  outcome.value = ''
  dateFrom.value = ''
  dateTo.value = ''
  keyword.value = ''
  page.value = 1
  expandedId.value = null
  void loadLogs()
}

function changePage(next: number) {
  if (next < 1 || next > totalPages.value || next === page.value) return
  page.value = next
  expandedId.value = null
  void loadLogs()
}

function toggleExpand(id: string) {
  expandedId.value = expandedId.value === id ? null : id
}

function formatTime(iso: string) {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { hour12: false })
}

function formatDetails(details: Record<string, unknown>) {
  try {
    return JSON.stringify(details ?? {}, null, 2)
  } catch {
    return '{}'
  }
}

async function copyRequestId(requestId: string) {
  if (!requestId) return
  notice.value = ''
  err.value = ''
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(requestId)
    } else {
      const ta = document.createElement('textarea')
      ta.value = requestId
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    notice.value = '已复制 Request ID'
  } catch {
    err.value = '复制失败，请手动选中复制 Request ID'
  }
}

async function exportCSV() {
  exporting.value = true
  err.value = ''
  notice.value = ''
  try {
    const query = buildFilterParams(false).toString()
    const url = query ? `/api/v1/audit-logs/export?${query}` : '/api/v1/audit-logs/export'
    let resp = await fetch(url, { credentials: 'include' })
    if (resp.status === 401) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        resp = await fetch(url, { credentials: 'include' })
      }
    }
    if (!resp.ok) {
      let message = resp.statusText || '导出失败'
      try {
        const body = await resp.json()
        if (body?.error?.message) message = body.error.message
      } catch {
        // 保留默认状态文本。
      }
      throw new Error(message)
    }
    const blob = await resp.blob()
    const downloadUrl = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = downloadUrl
    const disposition = resp.headers.get('Content-Disposition') ?? ''
    const match = disposition.match(/filename="([^"]+)"/)
    link.download = match?.[1] ?? 'synapwiki-audit.csv'
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(downloadUrl)
    notice.value = '已导出 CSV 文件'
    await Promise.all([loadMeta(), loadLogs()])
  } catch (e) {
    err.value = e instanceof Error ? e.message : '导出操作日志失败'
  } finally {
    exporting.value = false
  }
}

onMounted(() => void refreshAll())
</script>

<template>
  <div class="audit-panel">
    <div class="head-row">
      <div>
        <h1>操作日志</h1>
        <p class="muted">仅管理员可见的只追加安全审计记录，覆盖认证、权限、模型、空间、文档发布/删除、敏感扫描放行、备份与集成操作（敏感凭证已脱敏）。</p>
      </div>
      <div class="head-actions">
        <button type="button" class="ghost" :disabled="exporting" @click="exportCSV">
          <Download :size="14" />
          {{ exporting ? '导出中…' : '导出 CSV' }}
        </button>
        <button type="button" class="ghost" :disabled="loading" @click="refreshAll">
          <RefreshCw :size="14" :class="{ spin: loading }" />
          刷新
        </button>
      </div>
    </div>

    <p v-if="!auth.isAdmin" class="info-banner">仅系统管理员可查看与导出操作日志。</p>
    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <template v-if="auth.isAdmin">
      <section class="stats-grid" aria-label="审计日志概览">
        <div class="stat-card">
          <span class="stat-label">累计日志</span>
          <strong class="stat-value">{{ meta.stats.total }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">近 24 小时</span>
          <strong class="stat-value">{{ meta.stats.last_24h }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">近 7 天</span>
          <strong class="stat-value">{{ meta.stats.last_7d }}</strong>
        </div>
        <div class="stat-card" :class="{ alert: meta.stats.failures_24h > 0 }">
          <span class="stat-label">24h 失败 / 拒绝</span>
          <strong class="stat-value">{{ meta.stats.failures_24h }}</strong>
        </div>
      </section>

      <form class="filter-card" @submit.prevent="applyFilters">
        <div class="filter-grid">
          <label class="field">
            <span>分类</span>
            <select v-model="category" @change="applyFilters">
              <option value="">全部分类</option>
              <option v-for="opt in meta.categories" :key="opt.key" :value="opt.key">
                {{ opt.label }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>结果</span>
            <select v-model="outcome" @change="applyFilters">
              <option value="">全部结果</option>
              <option value="success">成功</option>
              <option value="failure">失败</option>
              <option value="denied">已拒绝</option>
            </select>
          </label>
          <label class="field">
            <span>开始日期</span>
            <input v-model="dateFrom" type="date" />
          </label>
          <label class="field">
            <span>结束日期</span>
            <input v-model="dateTo" type="date" />
          </label>
        </div>
        <div class="search-row">
          <div class="search-box">
            <Search :size="14" class="search-icon" />
            <input
              v-model="keyword"
              type="text"
              placeholder="搜索操作人、动作、摘要、资源名或 Request ID"
            />
          </div>
          <div class="filter-actions">
            <button type="submit" class="primary">筛选</button>
            <button type="button" class="ghost" @click="resetFilters">重置</button>
          </div>
        </div>
      </form>

      <section class="table-card">
        <div v-if="loading && !items.length" class="state-box muted">加载中…</div>
        <div v-else-if="!items.length" class="state-box empty">
          <ScrollText :size="20" />
          <p>暂无符合条件的操作日志</p>
        </div>
        <div v-else class="table-wrap">
          <table class="audit-table">
            <thead>
              <tr>
                <th class="col-expand" aria-label="展开详情" />
                <th>时间</th>
                <th>操作人</th>
                <th>分类 / 动作</th>
                <th>结果</th>
                <th>摘要与资源</th>
                <th>来源 IP</th>
              </tr>
            </thead>
            <tbody>
              <template v-for="item in items" :key="item.id">
                <tr class="row-main" :class="{ expanded: expandedId === item.id }" @click="toggleExpand(item.id)">
                  <td class="col-expand">
                    <ChevronDown v-if="expandedId === item.id" :size="14" />
                    <ChevronRight v-else :size="14" />
                  </td>
                  <td class="cell-time">{{ formatTime(item.created_at) }}</td>
                  <td>
                    <div class="actor-cell">
                      <strong>{{ item.actor_name || '系统 / 匿名' }}</strong>
                      <span v-if="item.actor_role" class="role-tag">{{ roleLabelMap[item.actor_role] || item.actor_role }}</span>
                    </div>
                  </td>
                  <td>
                    <div class="action-cell">
                      <span class="cat-pill">{{ categoryLabelMap[item.category] || item.category }}</span>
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
                <tr v-if="expandedId === item.id" class="row-detail">
                  <td colspan="7">
                    <div class="detail-grid">
                      <div>
                        <span class="detail-label">Request ID</span>
                        <div class="detail-inline">
                          <code>{{ item.request_id || '-' }}</code>
                          <button v-if="item.request_id" type="button" class="icon-btn" title="复制 Request ID" @click.stop="copyRequestId(item.request_id)">
                            <Copy :size="13" />
                          </button>
                        </div>
                      </div>
                      <div>
                        <span class="detail-label">资源标识</span>
                        <code>{{ item.resource_type || '-' }} / {{ item.resource_id || '-' }}</code>
                      </div>
                      <div class="detail-wide">
                        <span class="detail-label">User-Agent</span>
                        <span class="detail-text">{{ item.user_agent || '-' }}</span>
                      </div>
                      <div class="detail-wide">
                        <span class="detail-label">附加详情（已脱敏）</span>
                        <pre class="detail-json">{{ formatDetails(item.details) }}</pre>
                      </div>
                    </div>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>

        <footer v-if="total > 0" class="pager">
          <span class="muted">共 {{ total }} 条 · 第 {{ page }} / {{ totalPages }} 页</span>
          <div class="pager-actions">
            <button type="button" class="ghost" :disabled="page <= 1 || loading" @click="changePage(page - 1)">上一页</button>
            <button type="button" class="ghost" :disabled="page >= totalPages || loading" @click="changePage(page + 1)">下一页</button>
          </div>
        </footer>
      </section>
    </template>
  </div>
</template>

<style scoped>
.audit-panel { display: grid; gap: 16px; }
.head-row { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.head-actions { display: flex; gap: 8px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.stats-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.stat-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px 14px; display: grid; gap: 4px; }
.stat-card.alert { border-color: color-mix(in srgb, var(--accent-warning) 50%, transparent); background: var(--accent-warning-soft); }
.stat-label { font-size: 12px; color: var(--text-muted); }
.stat-value { font-size: 22px; font-variant-numeric: tabular-nums; color: var(--text-primary); }
.filter-card, .table-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; }
.filter-card { display: grid; gap: 10px; }
.filter-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.field { display: grid; gap: 4px; font-size: 12px; color: var(--text-secondary); }
.field select, .field input, .search-box input { border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 7px 10px; font-size: 13px; }
.search-row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.search-box { position: relative; flex: 1; min-width: 220px; display: flex; align-items: center; }
.search-icon { position: absolute; left: 10px; color: var(--text-muted); pointer-events: none; }
.search-box input { width: 100%; padding-left: 30px; }
.filter-actions { display: flex; gap: 8px; }
.table-card { padding: 0; overflow: hidden; }
.table-wrap { overflow-x: auto; }
.audit-table { width: 100%; border-collapse: collapse; font-size: 12px; min-width: 720px; }
.audit-table th, .audit-table td { text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border-subtle); vertical-align: top; }
.audit-table th { background: var(--bg-elevated); color: var(--text-muted); font-weight: 600; white-space: nowrap; }
.col-expand { width: 28px; color: var(--text-muted); }
.row-main { cursor: pointer; }
.row-main:hover { background: var(--bg-elevated); }
.row-main.expanded { background: var(--accent-soft); }
.cell-time { white-space: nowrap; font-variant-numeric: tabular-nums; color: var(--text-secondary); }
.cell-ip code { font-size: 11px; color: var(--text-secondary); }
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
.row-detail td { background: var(--bg-canvas); padding: 12px 16px; }
.detail-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 16px; }
.detail-wide { grid-column: 1 / -1; }
.detail-label { display: block; font-size: 11px; color: var(--text-muted); margin-bottom: 4px; }
.detail-inline { display: flex; align-items: center; gap: 6px; }
.detail-text { font-size: 12px; color: var(--text-secondary); word-break: break-all; }
.detail-json { margin: 0; padding: 10px; border-radius: 8px; background: var(--bg-surface); border: 1px solid var(--border-subtle); color: var(--text-primary); font-size: 11px; overflow-x: auto; max-height: 220px; }
.icon-btn { display: inline-flex; align-items: center; justify-content: center; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 6px; padding: 3px 6px; cursor: pointer; }
.state-box { padding: 36px 16px; text-align: center; }
.state-box.empty { display: grid; justify-items: center; gap: 8px; color: var(--text-muted); }
.state-box.empty p { margin: 0; font-size: 13px; }
.pager { display: flex; justify-content: space-between; align-items: center; padding: 10px 14px; border-top: 1px solid var(--border-subtle); gap: 12px; flex-wrap: wrap; }
.pager-actions { display: flex; gap: 8px; }
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:disabled, .primary:disabled { opacity: 0.55; cursor: not-allowed; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 900px) {
  .stats-grid, .filter-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .detail-grid { grid-template-columns: 1fr; }
}
@media (max-width: 520px) {
  .stats-grid, .filter-grid { grid-template-columns: 1fr; }
}
</style>
