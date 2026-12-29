<script setup lang="ts">
/**
 * 知识库多维数据库视图组件
 * 支持表格视图（含批量选择与导出、密钥扫描确认）、状态看板视图（支持拖拽变更文档状态）、
 * 以及模板库视图（含模板新建、编辑、删除、预览变量套用与团队空间同步）。
 */
// 引入 Vue 计算属性、挂载钩子、响应式引用与侦听器
import { computed, onMounted, ref, watch } from 'vue'
// 引入路由链接与编程式路由导航钩子
import { RouterLink, useRouter } from 'vue-router'
// 引入国际化文案翻译钩子
import { useI18n } from 'vue-i18n'
// 引入界面所需的 Lucide 图标组件
import { ArrowLeft, Columns3, Download, FileText, Pencil, Plus, Table2, Trash2, Users } from 'lucide-vue-next'
// 引入统一 HTTP 请求封装与业务错误类型
import { api, ApiClientError } from '../lib/api'
// 引入日期时间格式化工具函数
import { formatDateTime } from '../i18n'
// 引入认证状态仓库
import { useAuthStore } from '../stores/auth'
// 引入空间状态仓库
import { useSpaceStore } from '../stores/space'
// 引入敏感信息扫描弹窗组件及其结果类型
import SecretScanModal, { type SecretScanResult } from '../components/modals/SecretScanModal.vue'
// 引入团队同步弹窗组件
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
// 引入统一确认对话框工具函数
import { confirmDialog } from '../components/ui/dialog'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

/**
 * 数据库视图中的单行文档记录结构
 */
type DatabaseRow = {
  /** 文档唯一标识 */
  id: string
  /** 文档标题 */
  title: string
  /** 文档 URL 别名 slug */
  slug: string
  /** 文档类型（如 rfc、tech_doc、faq、blog） */
  doc_type: string
  /** 文档生命周期状态（draft/in_review/approved/published/deprecated） */
  status: string
  /** 文档标签列表 */
  tags: string[]
  /** 文档 Frontmatter 元数据字典 */
  frontmatter: Record<string, unknown>
  /** 最后更新时间 ISO 字符串 */
  updated_at: string
}

/**
 * 文档模板条目结构
 */
type TemplateItem = {
  /** 模板唯一标识 */
  id: string
  /** 所属空间 ID（null 表示全局私有模板） */
  space_id: string | null
  /** 模板创建者用户 ID（可选或为 null） */
  owner_id?: string | null
  /** 模板名称 */
  name: string
  /** 关联的默认文档类型 */
  doc_type: string
  /** Markdown 模板正文内容 */
  content_md: string
  /** 是否为系统内置模板 */
  built_in: boolean
}

// 国际化翻译函数
const { t } = useI18n()
// 认证状态仓库实例
const auth = useAuthStore()
// 空间状态仓库实例
const spaces = useSpaceStore()
// 路由跳转实例
const router = useRouter()
// 当前筛选条件下的数据库文档行列表
const rows = ref<DatabaseRow[]>([])
// 当前空间可用模板列表
const templates = ref<TemplateItem[]>([])
// 当前展示模式：table 表格 / kanban 看板 / templates 模板库
const mode = ref<'table' | 'kanban' | 'templates'>('table')
// 文档状态筛选值（空字符串表示全部）
const statusFilter = ref('')
// 文档类型筛选值（空字符串表示全部）
const docTypeFilter = ref('')
// 标签关键词筛选输入值
const tagFilter = ref('')
// 页面级错误提示文案
const err = ref('')
// 看板拖拽中的文档 ID
const draggingId = ref('')
// 看板当前悬停的目标状态列名
const dragOverCol = ref('')
// 模板新建/编辑表单展开状态
const tplFormOpen = ref(false)
// 正在编辑的模板 ID（null 表示新建模板）
const editingTplId = ref<string | null>(null)
// 模板表单名称输入值
const tplName = ref('')
// 模板表单文档类型选择值
const tplDocType = ref('tech_doc')
// 模板表单 Markdown 正文输入值
const tplContent = ref('')
// 模板表单作用范围：space 当前空间 / global 全局私有
const tplScope = ref<'space' | 'global'>('space')
// 表格视图中已勾选的文档 ID 集合
const selectedIds = ref<string[]>([])
// 批量导出执行中状态
const batchBusy = ref(false)
// 敏感信息扫描结果弹窗开关
const scanOpen = ref(false)
// 敏感信息扫描返回明细
const scanResult = ref<SecretScanResult | null>(null)
// 待在跳过扫描确认后继续执行的批量导出格式
const pendingBatchFormat = ref<'md' | 'docx' | 'html'>('md')
// 模板团队同步弹窗开关
const tplSyncOpen = ref(false)
// 待同步到团队空间的模板对象
const tplSyncItem = ref<TemplateItem | null>(null)

/**
 * 判断模板是否允许同步至团队空间
 * @param tpl 目标模板对象
 * @returns 非内置、存在可写团队空间、本人拥有且属于个人/全局范围时返回 true
 */
function canSyncTemplate(tpl: TemplateItem) {
  // 内置模板或无任何可写团队空间时不可同步
  if (tpl.built_in || !spaces.hasWritableTeam) return false
  // 校验模板归属权（无 owner_id 或与当前登录用户一致）
  const owned = !tpl.owner_id || tpl.owner_id === auth.user?.id
  // 校验模板处于全局私有或个人空间范围内
  const personalScope = !tpl.space_id || spaces.isPersonalSpace(tpl.space_id)
  // 同时满足归属权与作用范围时允许同步
  return owned && personalScope
}

/**
 * 打开指定模板的团队同步弹窗
 * @param tpl 待同步的模板对象
 * @returns void
 */
function openTemplateSync(tpl: TemplateItem) {
  // 记录待同步模板
  tplSyncItem.value = tpl
  // 打开团队同步弹窗
  tplSyncOpen.value = true
}

// 计算当前表格是否已全选所有可见文档行
const allSelected = computed(() => rows.value.length > 0 && selectedIds.value.length === rows.value.length)

/**
 * 切换表格全选与清空选中状态
 * @returns void
 */
function toggleSelectAll() {
  // 若已全选则清空选择集合
  if (allSelected.value) selectedIds.value = []
  // 否则勾选当前所有可见文档 ID
  else selectedIds.value = rows.value.map((r) => r.id)
}

/**
 * 切换单个文档行的勾选状态
 * @param id 目标文档 ID
 * @returns void
 */
function toggleSelect(id: string) {
  // 已选中时从数组中移除
  if (selectedIds.value.includes(id)) selectedIds.value = selectedIds.value.filter((x) => x !== id)
  // 未选中时追加至数组末尾
  else selectedIds.value = [...selectedIds.value, id]
}

/**
 * 批量导出已勾选文档为 zip 压缩包，并处理敏感信息扫描拦截
 * @param format 导出格式：md / docx / html
 * @param bypassSecretScan 是否跳过敏感信息扫描强制导出
 * @returns Promise<void>
 */
async function batchExport(format: 'md' | 'docx' | 'html', bypassSecretScan = false) {
  // 未选中空间或无勾选文档时直接返回
  if (!spaces.currentId || !selectedIds.value.length) return
  // 标记批量导出进行中
  batchBusy.value = true
  // 清空旧错误提示
  err.value = ''
  // 调用批量导出接口并触发浏览器下载
  try {
    // 使用 fetch 直接发送 POST 请求以获取二进制压缩包流和 409 状态
    const res = await fetch(`/api/v1/spaces/${spaces.currentId}/export/batch`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        document_ids: selectedIds.value,
        format,
        include_frontmatter: true,
        bypass_secret_scan: bypassSecretScan,
      }),
    })
    // 命中 409 冲突时检查是否由敏感信息扫描触发
    if (res.status === 409) {
      // 安全解析响应体 JSON，解析失败时降级为 null
      const payload = (await res.json().catch(() => null)) as { error?: { code?: string; details?: SecretScanResult } } | null
      // 若错误码为 SECRET_DETECTED 且包含扫描详情则弹出确认框
      if (payload?.error?.code === 'SECRET_DETECTED' && payload.error.details) {
        // 保存扫描结果详情
        scanResult.value = payload.error.details
        // 暂存本次目标导出格式供确认绕过后复用
        pendingBatchFormat.value = format
        // 打开敏感信息扫描弹窗
        scanOpen.value = true
        // 终止当前导出等待用户决策
        return
      }
    }
    // 非 2xx 响应时写入状态码错误提示
    if (!res.ok) {
      // 记录批量导出失败状态码提示
      err.value = t('views.database.errors.batchExportFailedStatus', { status: res.status })
      // 终止后续下载步骤
      return
    }
    // 读取 zip 压缩包二进制对象
    const blob = await res.blob()
    // 创建临时对象 URL
    const href = URL.createObjectURL(blob)
    // 动态创建隐藏下载链接元素
    const a = document.createElement('a')
    // 绑定下载地址
    a.href = href
    // 设置下载文件名
    a.download = `synapwiki-batch-${format}.zip`
    // 挂载至文档节点以兼容浏览器点击下载
    document.body.appendChild(a)
    // 触发文件下载
    a.click()
    // 下载触发后移除临时节点
    a.remove()
    // 释放对象 URL 避免内存泄漏
    URL.revokeObjectURL(href)
  } catch (e) {
    // 记录网络异常或运行时错误文案
    err.value = e instanceof Error ? e.message : t('views.database.errors.batchExportFailed')
  } finally {
    // 无论结果如何均复位批量导出忙碌状态
    batchBusy.value = false
  }
}

/**
 * 用户在敏感信息扫描弹窗确认忽略风险后，携带绕过标记重试批量导出
 * @returns Promise<void>
 */
async function onBatchBypass() {
  // 关闭扫描提示弹窗
  scanOpen.value = false
  // 使用暂存格式强制跳过扫描再次导出
  await batchExport(pendingBatchFormat.value, true)
}

// 看板状态列固定顺序定义
const columns = ['draft', 'in_review', 'approved', 'published', 'deprecated']
// 合并个人空间与团队空间列表，供筛选下拉框展示
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

// 文档类型枚举值到本地化展示文案的映射表
const docTypeLabels = computed<Record<string, string>>(() => ({
  rfc: t('views.database.docTypes.rfc'),
  tech_doc: t('views.database.docTypes.tech_doc'),
  faq: t('views.database.docTypes.faq'),
  blog: t('views.database.docTypes.blog'),
  mindmap: t('views.database.docTypes.mindmap'),
  flowchart: t('views.database.docTypes.flowchart'),
}))

// 文档状态枚举值到本地化展示文案的映射表
const statusLabels = computed<Record<string, string>>(() => ({
  draft: t('views.database.statuses.draft'),
  in_review: t('views.database.statuses.in_review'),
  approved: t('views.database.statuses.approved'),
  published: t('views.database.statuses.published'),
  deprecated: t('views.database.statuses.deprecated'),
}))

/**
 * 获取文档类型本地化标签
 * @param value 文档类型标识
 * @returns 本地化文案，未知类型原样返回
 */
function docTypeLabel(value: string) {
  // 查表返回文案，缺失时回退原始值
  return docTypeLabels.value[value] || value
}

/**
 * 获取文档状态本地化标签
 * @param value 文档状态标识
 * @returns 本地化文案，未知状态原样返回
 */
function statusLabel(value: string) {
  // 查表返回文案，缺失时回退原始值
  return statusLabels.value[value] || value
}

/**
 * 记录看板卡片开始拖拽的文档 ID
 * @param id 被拖拽文档 ID
 * @returns Promise<void>
 */
async function onDragStart(id: string) {
  // 保存当前拖拽文档标识
  draggingId.value = id
}

/**
 * 处理看板卡片拖放至目标状态列（乐观更新并在失败时回滚）
 * @param targetStatus 目标状态列名
 * @returns Promise<void>
 */
async function onDropColumn(targetStatus: string) {
  // 读取当前拖拽文档 ID
  const id = draggingId.value
  // 清空拖拽态 ID
  draggingId.value = ''
  // 清除目标列高亮状态
  dragOverCol.value = ''
  // 无有效拖拽对象时直接返回
  if (!id) return
  // 查找被拖拽文档行对象
  const target = rows.value.find((r) => r.id === id)
  // 未找到目标文档或状态未变化时跳过接口请求
  if (!target || target.status === targetStatus) return
  // 备份原状态以便失败回滚
  const prevStatus = target.status
  // 浅拷贝备份原 Frontmatter 以便失败回滚
  const prevFM = { ...(target.frontmatter || {}) }
  // 乐观更新本地行状态
  target.status = targetStatus
  // 同步更新本地 Frontmatter 中的 status 字段
  target.frontmatter = { ...prevFM, status: targetStatus }
  // 清空旧错误提示
  err.value = ''
  // 调用后端 PATCH 接口持久化状态变更
  try {
    // 提交最新状态及同步后的 Frontmatter
    await api(`/api/v1/documents/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({
        status: targetStatus,
        frontmatter: target.frontmatter,
      }),
    })
  } catch (e) {
    // 接口失败时回滚文档状态
    target.status = prevStatus
    // 接口失败时回滚 Frontmatter
    target.frontmatter = prevFM
    // 记录状态更新失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.database.errors.statusUpdateFailed')
  }
}

/**
 * 按当前空间与筛选条件并发加载数据库行记录与模板列表
 * @returns Promise<void>
 */
async function load() {
  // 未选中空间时直接跳过加载
  if (!spaces.currentId) return
  // 清空旧错误提示
  err.value = ''
  // 组装查询参数并发起并发请求
  try {
    // 创建 URL 查询参数构建器
    const qs = new URLSearchParams()
    // 有状态筛选时写入 status 参数
    if (statusFilter.value) qs.set('status', statusFilter.value)
    // 有类型筛选时写入 doc_type 参数
    if (docTypeFilter.value) qs.set('doc_type', docTypeFilter.value)
    // 有标签输入时去首尾空白后写入 tag 参数
    if (tagFilter.value.trim()) qs.set('tag', tagFilter.value.trim())
    // 并发请求数据库记录与模板列表，模板请求失败时降级为空数组
    const [dbRows, tpls] = await Promise.all([
      api<DatabaseRow[]>(`/api/v1/spaces/${spaces.currentId}/database${qs.toString() ? `?${qs}` : ''}`),
      api<TemplateItem[]>(`/api/v1/templates?space_id=${spaces.currentId}`).catch(() => []),
    ])
    // 更新表格与看板数据源
    rows.value = dbRows
    // 更新模板库列表
    templates.value = tpls
  } catch (e) {
    // 记录数据加载失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.database.errors.loadFailed')
  }
}

/**
 * 套用指定模板并渲染占位变量，在当前空间创建新文档后打开
 * @param tpl 目标模板对象
 * @returns Promise<void>
 */
async function applyTemplate(tpl: TemplateItem) {
  // 未选中空间时直接返回
  if (!spaces.currentId) return
  // 清空旧错误提示
  err.value = ''
  // 先预览渲染变量，再创建文档并跳转工作区
  try {
    // 调用模板变量预览接口替换作者、空间、日期与分支占位符
    const rendered = await api<{ content_md: string }>('/api/v1/templates/preview', {
      method: 'POST',
      body: JSON.stringify({
        content_md: tpl.content_md,
        author: auth.user?.display_name || auth.user?.username || 'author',
        space: spaces.current?.name || '',
        branch: 'main',
      }),
    })
    // 使用渲染后的正文创建非文件夹新文档，标题附带当天日期
    const created = await api<{ id: string }>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: `${tpl.name} ${new Date().toISOString().slice(0, 10)}`,
        doc_type: tpl.doc_type || 'tech_doc',
        content_md: rendered.content_md,
      }),
    })
    // 在工作区打开新建文档
    openDoc(created.id)
  } catch (e) {
    // 记录套用模板失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.database.errors.applyTemplateFailed')
  }
}

/**
 * 切换打开或关闭新建模板表单，并重置表单默认字段
 * @returns void
 */
function openNewTemplate() {
  // 若当前已处于新建表单展开状态，则直接收起
  if (tplFormOpen.value && !editingTplId.value) {
    // 收起模板表单
    tplFormOpen.value = false
    // 结束切换
    return
  }
  // 清空编辑 ID 以进入新建模式
  editingTplId.value = null
  // 重置模板名称
  tplName.value = ''
  // 重置模板正文
  tplContent.value = ''
  // 默认文档类型为 tech_doc
  tplDocType.value = 'tech_doc'
  // 默认作用域为当前空间
  tplScope.value = 'space'
  // 展开模板表单
  tplFormOpen.value = true
}

/**
 * 进入指定自定义模板的编辑模式并回填表单内容
 * @param tpl 待编辑的模板对象
 * @returns void
 */
function startEditTemplate(tpl: TemplateItem) {
  // 内置模板禁止编辑
  if (tpl.built_in) return
  // 记录当前编辑模板 ID
  editingTplId.value = tpl.id
  // 回填模板名称
  tplName.value = tpl.name
  // 回填模板文档类型（缺省回退 tech_doc）
  tplDocType.value = tpl.doc_type || 'tech_doc'
  // 按 space_id 是否存在映射模板作用域
  tplScope.value = tpl.space_id ? 'space' : 'global'
  // 回填模板 Markdown 正文
  tplContent.value = tpl.content_md
  // 展开模板表单
  tplFormOpen.value = true
}

/**
 * 保存新建或编辑后的自定义模板并刷新列表
 * @returns Promise<void>
 */
async function createTemplate() {
  // 名称或正文去空格后为空时阻止提交
  if (!tplName.value.trim() || !tplContent.value.trim()) return
  // 清空旧错误提示
  err.value = ''
  // 按是否存在 editingTplId 区分更新与新建接口
  try {
    // 编辑态调用 PATCH 更新模板
    if (editingTplId.value) {
      // 提交更新后的名称、文档类型与正文
      await api(`/api/v1/templates/${editingTplId.value}`, {
        method: 'PATCH',
        body: JSON.stringify({
          name: tplName.value.trim(),
          doc_type: tplDocType.value,
          content_md: tplContent.value,
        }),
      })
    } else {
      // 新建态调用 POST 创建模板，全局范围传 null
      await api('/api/v1/templates', {
        method: 'POST',
        body: JSON.stringify({
          space_id: tplScope.value === 'space' ? spaces.currentId || null : null,
          name: tplName.value.trim(),
          doc_type: tplDocType.value,
          content_md: tplContent.value,
        }),
      })
    }
    // 复位编辑态模板 ID
    editingTplId.value = null
    // 清空模板名称
    tplName.value = ''
    // 清空模板正文
    tplContent.value = ''
    // 收起模板表单
    tplFormOpen.value = false
    // 刷新模板与数据库列表
    await load()
  } catch (e) {
    // 按编辑态或新建态展示对应的失败提示文案
    err.value = e instanceof ApiClientError ? e.message : (editingTplId.value ? t('views.database.errors.updateTemplateFailed') : t('views.database.errors.createTemplateFailed'))
  }
}

/**
 * 弹窗确认后删除指定自定义模板
 * @param tpl 待删除模板对象
 * @returns Promise<void>
 */
async function deleteTemplate(tpl: TemplateItem) {
  // 内置模板禁止删除
  if (tpl.built_in) return
  // 弹出危险样式删除确认对话框
  const confirmed = await confirmDialog({
    title: t('views.database.templates.deleteConfirmTitle'),
    message: t('views.database.templates.deleteConfirmMessage', { name: tpl.name }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消时放弃删除
  if (!confirmed) return
  // 清空旧错误提示
  err.value = ''
  // 调用删除模板接口
  try {
    // 按模板 ID 发起 DELETE 请求
    await api(`/api/v1/templates/${tpl.id}`, { method: 'DELETE' })
    // 删除成功后重新加载列表
    await load()
  } catch (e) {
    // 记录删除失败错误文案
    err.value = e instanceof ApiClientError ? e.message : t('views.database.errors.deleteTemplateFailed')
  }
}

/**
 * 按文档状态过滤看板列对应的文档记录
 * @param status 目标状态列名
 * @returns 属于该状态的文档行数组
 */
function grouped(status: string) {
  // 筛选与列状态一致的文档记录
  return rows.value.filter((r) => r.status === status)
}

/**
 * 在工作区编辑器中打开指定文档
 * @param id 目标文档 ID
 * @returns void
 */
function openDoc(id: string) {
  // 跳转至 /app 并将文档 ID 写入 query.doc
  void router.push({ path: '/app', query: { doc: id } })
}

// 组件挂载后加载空间列表与初始数据
onMounted(async () => {
  // 初始化空间数据
  await spaces.load()
  // 加载当前空间数据库记录与模板
  await load()
})
// 当前空间切换时重新拉取数据
watch(() => spaces.currentId, () => void load())
// 状态或文档类型筛选项变化时重新查询
watch([statusFilter, docTypeFilter], () => void load())
</script>

<template>
  <!-- 多维数据库页面主容器 -->
  <div class="page">
    <!-- 顶部工具栏：返回链接、标题、视图切换与语言开关 -->
    <header class="top">
      <!-- 返回工作区链接 -->
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />{{ t('common.actions.backToWorkspace') }}</RouterLink>
      <!-- 页面标题 -->
      <strong>{{ t('views.database.title') }}</strong>
      <!-- 表格/看板/模板库三种视图模式切换按钮组 -->
      <div class="toggle">
        <button type="button" :class="{ active: mode === 'table' }" @click="mode = 'table'"><Table2 :size="14" />{{ t('views.database.modes.table') }}</button>
        <button type="button" :class="{ active: mode === 'kanban' }" @click="mode = 'kanban'"><Columns3 :size="14" />{{ t('views.database.modes.kanban') }}</button>
        <button type="button" :class="{ active: mode === 'templates' }" @click="mode = 'templates'"><FileText :size="14" />{{ t('views.database.modes.templates') }}</button>
      </div>
      <!-- 界面语言切换控件 -->
      <LocaleToggle />
    </header>

    <!-- 页面主内容区域 -->
    <main class="main">
      <!-- 顶部筛选条件栏：空间、文档类型、状态、标签回车筛选 -->
      <div class="filters">
        <!-- 空间选择下拉框 -->
        <select :value="spaces.currentId" @change="spaces.select(($event.target as HTMLSelectElement).value)">
          <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
        </select>
        <!-- 文档类型筛选下拉框 -->
        <select v-model="docTypeFilter">
          <option value="">{{ t('views.database.filters.allTypes') }}</option>
          <option value="rfc">{{ t('views.database.docTypes.rfc') }}</option>
          <option value="tech_doc">{{ t('views.database.docTypes.tech_doc') }}</option>
          <option value="faq">{{ t('views.database.docTypes.faq') }}</option>
          <option value="blog">{{ t('views.database.docTypes.blog') }}</option>
          <option value="mindmap">{{ t('views.database.docTypes.mindmap') }}</option>
          <option value="flowchart">{{ t('views.database.docTypes.flowchart') }}</option>
        </select>
        <!-- 文档状态筛选下拉框 -->
        <select v-model="statusFilter">
          <option value="">{{ t('views.database.filters.allStatuses') }}</option>
          <option v-for="c in columns" :key="c" :value="c">{{ statusLabel(c) }}</option>
        </select>
        <!-- 标签关键词输入框，按回车触发查询 -->
        <input v-model="tagFilter" :placeholder="t('views.database.filters.tagPlaceholder')" @keydown.enter="load" />
      </div>

      <!-- 页面级错误提示 -->
      <p v-if="err" class="err">{{ err }}</p>

      <!-- 表格视图批量操作栏：显示已选数量及多格式导出按钮 -->
      <div v-if="mode === 'table' && selectedIds.length" class="batch-bar">
        <i18n-t keypath="views.database.batch.selected" tag="span">
          <template #count><strong>{{ selectedIds.length }}</strong></template>
        </i18n-t>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('md')"><Download :size="13" />{{ t('views.database.batch.exportMd') }}</button>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('docx')"><Download :size="13" />{{ t('views.database.batch.exportDocx') }}</button>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('html')"><Download :size="13" />{{ t('views.database.batch.exportHtml') }}</button>
        <button type="button" class="tpl-btn-ghost" @click="selectedIds = []">{{ t('common.actions.clear') }}</button>
      </div>

      <!-- 三种视图模式分支容器（表格 / 模板库 / 看板） -->
      <table v-if="mode === 'table'" class="tbl">
        <!-- 表格列头：全选框及标题、类型、状态、标签、更新时间列 -->
        <thead>
          <tr>
            <th style="width:36px"><input type="checkbox" :checked="allSelected" :aria-label="t('views.database.table.selectAll')" @change="toggleSelectAll" /></th>
            <th>{{ t('views.database.table.colTitle') }}</th><th>{{ t('views.database.table.colType') }}</th><th>{{ t('views.database.table.colStatus') }}</th><th>{{ t('views.database.table.colTags') }}</th><th>{{ t('views.database.table.colUpdatedAt') }}</th>
          </tr>
        </thead>
        <!-- 表格数据体 -->
        <tbody>
          <!-- 无匹配文档时的空态提示行 -->
          <tr v-if="!rows.length"><td colspan="6" class="muted">{{ t('views.database.table.empty') }}</td></tr>
          <!-- 单行文档记录 -->
          <tr v-for="r in rows" :key="r.id">
            <td><input type="checkbox" :checked="selectedIds.includes(r.id)" :aria-label="t('views.database.table.selectRow', { title: r.title })" @change="toggleSelect(r.id)" /></td>
            <td><button type="button" class="link" @click="openDoc(r.id)">{{ r.title }}</button></td>
            <td>{{ docTypeLabel(r.doc_type) }}</td>
            <td><span class="pill">{{ statusLabel(r.status) }}</span></td>
            <td><span v-for="t in r.tags" :key="t" class="tag">#{{ t }}</span></td>
            <td class="muted">{{ formatDateTime(r.updated_at) }}</td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="mode === 'templates'" class="tpl-wrap">
        <!-- 模板库顶部说明与新建模板按钮栏 -->
        <div class="tpl-bar">
          <i18n-t keypath="views.database.templates.varsHint" tag="span" class="muted">
            <template #date><code>&#123;&#123;date&#125;&#125;</code></template>
            <template #author><code>&#123;&#123;author&#125;&#125;</code></template>
            <template #space><code>&#123;&#123;space&#125;&#125;</code></template>
            <template #branch><code>&#123;&#123;branch&#125;&#125;</code></template>
          </i18n-t>
          <button type="button" class="tpl-btn-primary" @click="openNewTemplate">
            <Plus :size="13" />
            {{ t('views.database.templates.newBtn') }}
          </button>
        </div>
        <!-- 新建/编辑模板表单 -->
        <form v-if="tplFormOpen" class="tpl-form" @submit.prevent="createTemplate">
          <!-- 模板名称、文档类型与新建作用域行 -->
          <div class="tpl-form-row">
            <input v-model="tplName" required :placeholder="t('views.database.templates.namePlaceholder')" />
            <select v-model="tplDocType">
              <option value="tech_doc">{{ t('views.database.docTypes.tech_doc') }}</option>
              <option value="rfc">{{ t('views.database.docTypes.rfc') }}</option>
              <option value="faq">{{ t('views.database.docTypes.faq') }}</option>
              <option value="blog">{{ t('views.database.docTypes.blog') }}</option>
            </select>
            <!-- 仅新建时允许选择当前空间或全局私有范围 -->
            <select v-if="!editingTplId" v-model="tplScope">
              <option value="space">{{ t('views.database.templates.scopeSpace') }}</option>
              <option value="global">{{ t('views.database.templates.scopeGlobal') }}</option>
            </select>
          </div>
          <!-- 模板 Markdown 正文编辑框 -->
          <textarea v-model="tplContent" rows="5" required :placeholder="t('views.database.templates.contentPlaceholder', { date: '{{date}}', author: '{{author}}', space: '{{space}}', branch: '{{branch}}' })" />
          <!-- 表单取消与保存按钮组 -->
          <div class="tpl-form-actions">
            <button type="button" class="tpl-btn-ghost" @click="tplFormOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="submit" class="tpl-btn-primary">{{ t('views.database.templates.saveBtn') }}</button>
          </div>
        </form>
        <!-- 模板卡片自适应网格 -->
        <div class="tpl-grid">
          <!-- 单个模板卡片 -->
          <article v-for="tpl in templates" :key="tpl.id" class="tpl-card">
            <!-- 模板名称与来源/类型徽章 -->
            <div class="tpl-head">
              <strong>{{ tpl.name }}</strong>
              <span class="pill">{{ tpl.built_in ? t('views.database.templates.badgeBuiltIn') : !tpl.space_id ? t('views.database.templates.badgePrivate') : docTypeLabel(tpl.doc_type) }}</span>
            </div>
            <!-- 模板正文摘要预览（前 110 字符） -->
            <p class="muted">{{ tpl.content_md.slice(0, 110) }}…</p>
            <!-- 模板卡片操作组：套用、同步到团队、编辑、删除 -->
            <div class="tpl-card-actions">
              <button type="button" class="link" @click="applyTemplate(tpl)">{{ t('views.database.templates.applyBtn') }}</button>
              <button
                v-if="canSyncTemplate(tpl)"
                type="button"
                class="tpl-btn-ghost"
                :title="t('views.database.templates.syncTitle')"
                @click="openTemplateSync(tpl)"
              >
                <Users :size="12" />
                {{ t('views.database.templates.syncBtn') }}
              </button>
              <button v-if="!tpl.built_in" type="button" class="tpl-btn-ghost" :title="t('views.database.templates.editTitle')" @click="startEditTemplate(tpl)">
                <Pencil :size="12" />
              </button>
              <button v-if="!tpl.built_in" type="button" class="tpl-del" :title="t('views.database.templates.deleteTitle')" @click="deleteTemplate(tpl)">
                <Trash2 :size="13" />
              </button>
            </div>
          </article>
          <!-- 模板列表空态提示 -->
          <p v-if="!templates.length" class="muted">{{ t('views.database.templates.empty') }}</p>
        </div>
      </div>
      <div v-else class="kanban">
        <!-- 按状态划分的看板列，支持卡片拖入变更状态 -->
        <section
          v-for="col in columns"
          :key="col"
          class="col"
          :class="{ 'drop-active': dragOverCol === col }"
          @dragover.prevent="dragOverCol = col"
          @dragleave="dragOverCol === col && (dragOverCol = '')"
          @drop.prevent="onDropColumn(col)"
        >
          <!-- 列标题与当前状态文档计数 -->
          <h3>{{ statusLabel(col) }} ({{ grouped(col).length }})</h3>
          <!-- 可拖拽看板文档卡片，点击跳转编辑 -->
          <button
            v-for="r in grouped(col)"
            :key="r.id"
            type="button"
            class="kcard"
            draggable="true"
            @dragstart="onDragStart(r.id)"
            @dragend="draggingId = ''; dragOverCol = ''"
            @click="openDoc(r.id)"
          >
            <strong>{{ r.title }}</strong>
            <span class="muted">{{ docTypeLabel(r.doc_type) }}</span>
          </button>
        </section>
      </div>
    </main>
    <!-- 批量导出敏感信息扫描拦截确认弹窗 -->
    <SecretScanModal
      :open="scanOpen"
      :title="t('views.database.batch.secretScanTitle')"
      :result="scanResult"
      :allow-bypass="true"
      @close="scanOpen = false"
      @bypass="onBatchBypass"
    />
    <!-- 个人/私有模板同步到团队空间弹窗 -->
    <TeamSyncModal
      :open="tplSyncOpen"
      source-kind="template"
      :source-id="tplSyncItem?.id"
      :default-title="tplSyncItem?.name"
      @close="tplSyncOpen = false"
      @synced="load"
    />
  </div>
</template>

<style scoped>
/* 页面整体骨架：顶部 52px 栏与自适应主区域 */
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
/* 顶部工具栏布局 */
.top { display: flex; align-items: center; gap: 14px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
/* 返回工作区链接样式 */
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
/* 视图模式切换按钮组（靠右） */
.toggle { margin-left: auto; display: flex; gap: 6px; }
/* 模式切换按钮基础样式 */
.toggle button { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; font-size: 12px; cursor: pointer; }
/* 模式切换按钮激活态高亮 */
.toggle button.active { border-color: var(--accent-primary); color: var(--accent-primary); }
/* 主内容区域网格容器 */
.main { padding: 20px; display: grid; align-content: start; gap: 14px; }
/* 筛选条件工具栏 */
.filters { display: flex; gap: 8px; flex-wrap: wrap; }
/* 筛选下拉框与输入框统一样式 */
select, input { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
/* 数据库表格容器样式 */
.tbl { width: 100%; border-collapse: collapse; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; }
/* 表格表头与单元格统一样式 */
th, td { padding: 10px 12px; border-bottom: 1px solid var(--border-subtle); text-align: left; font-size: 13px; }
/* 文字链接按钮样式 */
.link { border: 0; background: transparent; color: var(--accent-primary); cursor: pointer; font-weight: 600; padding: 0; }
/* 状态与类型胶囊徽章样式 */
.pill { background: var(--bg-elevated); padding: 2px 8px; border-radius: 999px; font-size: 11px; }
/* 文档标签文字样式 */
.tag { margin-right: 4px; font-size: 11px; color: var(--accent-primary); }
/* 五列横向滚动看板网格 */
.kanban { display: grid; grid-template-columns: repeat(5, minmax(180px, 1fr)); gap: 10px; overflow: auto; }
/* 单个看板状态列样式 */
.col { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 10px; display: grid; align-content: start; gap: 8px; min-height: 180px; }
/* 拖拽悬停激活态目标列高亮 */
.col.drop-active { border-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 8%, var(--bg-surface)); }
/* 看板列标题样式 */
.col h3 { margin: 0; font-size: 13px; text-transform: uppercase; color: var(--text-muted); }
/* 看板可拖拽文档卡片样式 */
.kcard { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; text-align: left; display: grid; gap: 4px; cursor: grab; font-size: 13px; }
/* 模板库外层布局 */
.tpl-wrap { display: grid; gap: 12px; }
/* 模板库顶部提示与按钮栏 */
.tpl-bar { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 模板新建/编辑表单卡片 */
.tpl-form { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 10px; }
/* 模板表单顶部输入行 */
.tpl-form-row { display: flex; gap: 8px; flex-wrap: wrap; }
/* 模板名称输入框自适应伸展 */
.tpl-form-row input { flex: 1; min-width: 180px; }
/* 模板正文多行文本域样式 */
.tpl-form textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; font-family: inherit; }
/* 表单与卡片操作按钮栏 */
.tpl-form-actions, .tpl-card-actions { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
/* 表单操作按钮靠右对齐 */
.tpl-form-actions { justify-content: flex-end; }
/* 模板区域主次按钮共用样式 */
.tpl-btn-primary, .tpl-btn-ghost { display: inline-flex; align-items: center; gap: 4px; border-radius: 8px; padding: 6px 12px; font-size: 12px; cursor: pointer; }
/* 模板主按钮样式 */
.tpl-btn-primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 模板幽灵按钮样式 */
.tpl-btn-ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 模板删除图标按钮样式 */
.tpl-del { border: 0; background: transparent; color: #f87171; cursor: pointer; padding: 2px; }
/* 批量导出浮动操作条 */
.batch-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; background: color-mix(in srgb, var(--accent-primary) 10%, var(--bg-surface)); border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); border-radius: 10px; padding: 8px 12px; font-size: 13px; }
/* 模板卡片自适应网格 */
.tpl-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px; }
/* 单个模板卡片容器 */
.tpl-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 8px; align-content: start; }
/* 模板卡片头部布局 */
.tpl-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
/* 次要弱化说明文本 */
.muted { color: var(--text-muted); font-size: 12px; }
/* 错误提示文案 */
.err { color: #f87171; font-size: 13px; margin: 0; }
</style>