<script setup lang="ts">
/**
 * 视图组件：系统与个人设置中心，承载侧边分组导航及全部子面板切换，
 * 并内置 AI 模型配置管理（能力槽位、增删改查、默认角色切换、连通性探测及任务路由）。
 */
// 引入 Vue 计算属性、生命周期与侦听 API
import { computed, onMounted, ref, watch } from 'vue'
// 引入路由链接、当前路由与路由实例
import { RouterLink, useRoute, useRouter } from 'vue-router'
// 引入国际化翻译与当前语言状态
import { useI18n } from 'vue-i18n'
// 引入设置页导航与操作图标
import { Activity, Archive, ArrowLeft, CheckCircle2, Cpu, FlaskConical, GitBranch, KeyRound, Loader2, Plus, RefreshCw, Rss, ScrollText, ShieldCheck, Star, Trash2, User, UserCog, Users, XCircle, Zap } from 'lucide-vue-next'
// 引入统一 HTTP 请求封装与接口错误类
import { api, ApiClientError } from '../lib/api'
// 引入认证状态仓库用于管理员权限与版本标签判断
import { useAuthStore } from '../stores/auth'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'
// 引入各设置分区子面板组件
import TokensPanel from '../components/settings/TokensPanel.vue'
import BackupsPanel from '../components/settings/BackupsPanel.vue'
import SecurityPanel from '../components/settings/SecurityPanel.vue'
import AppearanceUsagePanel from '../components/settings/AppearanceUsagePanel.vue'
import GitSyncPanel from '../components/settings/GitSyncPanel.vue'
import RagEvalPanel from '../components/settings/RagEvalPanel.vue'
import RssSyncPanel from '../components/settings/RssSyncPanel.vue'
import TeamsPanel from '../components/settings/TeamsPanel.vue'
import UsersPanel from '../components/settings/UsersPanel.vue'
import ProfilePanel from '../components/settings/ProfilePanel.vue'
import AuditLogsPanel from '../components/settings/AuditLogsPanel.vue'
// 引入模型配置表单组件及关联类型
import ModelConfigForm, { type ModelFormInitial, type ModelPreset, type ModelType } from '../components/settings/ModelConfigForm.vue'
// 引入通用确认弹窗工具
import { confirmDialog } from '../components/ui/dialog'

/**
 * 后端返回的公开模型配置信息（不含明文 API Key）。
 */
type PublicModel = {
  /** 模型配置唯一标识 */
  id: string
  /** 模型展示名称 */
  name: string
  /** 该模型支持的能力类型列表 */
  model_types: ModelType[]
  /** 该模型作为默认项的能力类型列表 */
  default_for: ModelType[]
  /** 兼容旧版接口的单能力类型字段 */
  model_type?: ModelType
  /** 模型服务商标识（如 ollama、openai 等） */
  provider: string
  /** 模型服务基础地址 */
  base_url: string
  /** 实际调用的模型标识符 */
  model_identifier: string
  /** 是否已配置 API Key */
  has_api_key: boolean
  /** 嵌入模型向量维度（非嵌入或未探测时为 null） */
  embedding_dim: number | null
  /** 嵌入维度不匹配等警告信息 */
  dim_warning?: string
  /** 是否为本地部署模型 */
  is_local: boolean
  /** 兼容旧版接口的默认标记 */
  is_default?: boolean
  /** 额外协议配置项 */
  extra_config?: Record<string, unknown> | null
}

/**
 * 单个模型协议连通性探测结果。
 */
type ProtocolTestResult = {
  /** 探测是否成功 */
  ok: boolean
  /** 探测耗时（毫秒） */
  latency_ms: number
  /** 自动探测到的向量维度（仅 embedding 协议） */
  detected_dim?: number
  /** 探测发现的维度警告信息 */
  dim_warning?: string
  /** 失败或辅助说明信息 */
  message?: string
}

/**
 * 模型整体探测结果（在基础结果上附带按能力类型拆分的明细）。
 */
type TestResult = ProtocolTestResult & {
  /** 各能力协议对应的独立探测结果映射 */
  results?: Partial<Record<ModelType, ProtocolTestResult>>
}

// 允许的设置分区路由标识白名单
const validSections = ['models', 'tokens', 'rageval', 'teams', 'users', 'backups', 'security', 'audit', 'gitsync', 'rss', 'profile', 'usage'] as const
/** 设置页面分区标识联合类型 */
type SettingsSection = (typeof validSections)[number]

/**
 * 将 URL 查询参数解析为合法的设置分区标识，非法值回退为 models。
 */
function parseSection(raw: unknown): SettingsSection {
  // 校验输入为字符串且在白名单内，否则默认返回模型配置页
  return typeof raw === 'string' && (validSections as readonly string[]).includes(raw)
    ? (raw as SettingsSection)
    : 'models'
}

// 获取当前路由、路由控制器、认证状态与国际化上下文
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { t, locale } = useI18n()
// 当前激活的设置分区
const section = ref<SettingsSection>(parseSection(route.query.section))

/**
 * 切换设置分区并同步更新 URL 查询参数 section。
 */
function selectSection(next: SettingsSection) {
  // 更新本地激活分区状态
  section.value = next
  // 仅在 URL 参数与目标不一致时执行 replace，避免产生冗余历史记录
  if (route.query.section !== next) {
    void router.replace({ query: { ...route.query, section: next } })
  }
}

// 侦听地址栏 section 参数变化以支持前进后退或外部直达链接
watch(
  () => route.query.section,
  (val) => {
    // 同步解析最新查询参数并更新当前分区
    section.value = parseSection(val)
  },
)
// 模型列表按能力类型筛选的当前选中值
const filterType = ref<'all' | ModelType>('all')
// 已加载的模型配置列表
const models = ref<PublicModel[]>([])
// 后端返回的模型预设模板列表
const presets = ref<ModelPreset[]>([])
// 模型配置列表是否正在加载中
const loading = ref(false)
// 页面级错误提示文案
const error = ref('')
// 页面级成功/状态通知文案
const notice = ref('')

// 新增模型表单是否展开
const createOpen = ref(false)
// 新增模型表单初始值
const createInitial = ref<ModelFormInitial>({ model_types: ['chat'], default_for: ['chat'] })
// 当前处于编辑状态的模型 ID（null 表示未展开任何编辑表单）
const editingId = ref<string | null>(null)
// 当前编辑模型表单的初始回填值
const editingInitial = ref<ModelFormInitial>({ model_types: ['chat'], default_for: [] })
// 新增或编辑表单是否正在保存中
const saving = ref(false)
// 正在切换默认角色的复合键（格式：modelId:modelType）
const togglingDefaultKey = ref<string | null>(null)

// 正在执行连通性探测的模型 ID
const testingId = ref<string | null>(null)
// 当前是否正在触发全库向量索引重建
const reindexing = ref(false)
// 是否存在可用于向量化的 Embedding 模型
const hasEmbeddingModel = computed(() => models.value.some((m) => m.model_types.includes('embedding')))
// 按模型 ID 缓存的最近一次探测结果
const testResults = ref<Record<string, TestResult>>({})

// 四类模型能力槽位的国际化元数据（名称、简写、用途描述）
const typeMeta = computed<{ id: ModelType; label: string; short: string; desc: string }[]>(() => [
  { id: 'chat', label: t('settings.models.types.chat.label'), short: 'Chat', desc: t('settings.models.types.chat.desc') },
  { id: 'embedding', label: t('settings.models.types.embedding.label'), short: 'Embedding', desc: t('settings.models.types.embedding.desc') },
  { id: 'rerank', label: t('settings.models.types.rerank.label'), short: 'Rerank', desc: t('settings.models.types.rerank.desc') },
  { id: 'vlm', label: t('settings.models.types.vlm.label'), short: 'VLM', desc: t('settings.models.types.vlm.desc') },
])

// 模型能力固定展示与排序顺序
const typeOrder: ModelType[] = ['chat', 'embedding', 'rerank', 'vlm']
// 能力类型标识到展示简写的映射表
const typeLabelMap: Record<ModelType, string> = {
  chat: 'Chat',
  embedding: 'Embedding',
  rerank: 'Rerank',
  vlm: 'VLM',
}

/**
 * 提取并按标准顺序规范化某模型支持的能力类型列表。
 */
function modelTypesOf(item: PublicModel): ModelType[] {
  // 优先使用新版数组字段并按标准顺序过滤
  if (Array.isArray(item.model_types) && item.model_types.length > 0) {
    return typeOrder.filter((t) => item.model_types.includes(t))
  }
  // 兼容旧版单字段 model_type
  return item.model_type ? [item.model_type] : []
}

/**
 * 提取并按标准顺序规范化某模型被设为默认的能力类型列表。
 */
function defaultForOf(item: PublicModel): ModelType[] {
  // 优先使用新版数组字段 default_for
  if (Array.isArray(item.default_for)) {
    return typeOrder.filter((t) => item.default_for.includes(t))
  }
  // 兼容旧版布尔字段 is_default 与单字段 model_type
  return item.is_default && item.model_type ? [item.model_type] : []
}

/**
 * 判断指定模型在某能力类型下是否为默认模型。
 */
function isDefaultFor(item: PublicModel, modelType: ModelType): boolean {
  // 检查目标能力是否存在于 default_for 列表中
  return defaultForOf(item).includes(modelType)
}

/**
 * 统计支持指定能力类型的模型数量。
 */
function countByType(modelType: ModelType): number {
  // 过滤出能力列表包含目标类型的模型并计数
  return models.value.filter((item) => modelTypesOf(item).includes(modelType)).length
}

// 计算四类能力槽位卡片的汇总信息（候选数、当前生效模型及是否为显式默认）
const slotSummaries = computed(() =>
  typeMeta.value.map((meta) => {
    // 筛出所有支持该能力槽位的候选模型
    const candidates = models.value.filter((m) => modelTypesOf(m).includes(meta.id))
    // 查找显式设为该槽位默认的模型
    const explicit = candidates.find((m) => isDefaultFor(m, meta.id)) ?? null
    // 未指定显式默认时自动回退为第一个候选模型
    const active = explicit ?? candidates[0] ?? null
    return {
      ...meta,
      count: candidates.length,
      active,
      isExplicitDefault: Boolean(explicit),
    }
  }),
)

// 根据筛选条件过滤并按默认优先顺序排列的模型列表
const filteredModels = computed(() => {
  // 全部模式下复制完整数组，否则按能力类型筛选
  const list =
    filterType.value === 'all'
      ? [...models.value]
      : models.value.filter((item) => modelTypesOf(item).includes(filterType.value as ModelType))

  // 将默认模型排在列表前面
  return list.sort((a, b) => {
    // 全部视图下优先展示任一能力为默认的模型
    if (filterType.value === 'all') {
      return Number(defaultForOf(b).length > 0) - Number(defaultForOf(a).length > 0)
    }
    // 单能力视图下优先展示该能力的默认模型
    const target = filterType.value
    return Number(isDefaultFor(b, target)) - Number(isDefaultFor(a, target))
  })
})

/**
 * 将某模型的连通性探测结果转换为按标准顺序排列的明细条目数组。
 */
function probeEntries(item: PublicModel): { type: ModelType; result: ProtocolTestResult }[] {
  // 读取该模型缓存的探测结果，不存在则返回空数组
  const res = testResults.value[item.id]
  if (!res) return []
  // 若存在分协议结果字典，则按标准顺序输出各能力明细
  if (res.results && Object.keys(res.results).length > 0) {
    return typeOrder
      .filter((t) => res.results?.[t])
      .map((t) => ({ type: t, result: res.results![t]! }))
  }
  // 否则使用模型的首个能力类型作为回退条目展示整体结果
  const fallbackType = modelTypesOf(item)[0] ?? 'chat'
  return [{ type: fallbackType, result: res }]
}

/**
 * 任务级模型路由规则。
 */
type ModelRoute = {
  /** 路由规则唯一标识 */
  id: string
  /** 任务类型标识（如 chat、ocr、embedding 等） */
  task_type: string
  /** 可选的空间作用域 ID */
  space_id?: string | null
  /** 首选主模型 ID */
  primary_model_id: string
  /** 可选兜底回退模型 ID */
  fallback_model_id?: string | null
}

// 已配置的模型任务路由列表
const modelRoutes = ref<ModelRoute[]>([])
// 新增/更新路由表单选中的任务类型
const routeTask = ref('chat')
// 新增/更新路由表单选中的主模型 ID
const routePrimary = ref('')
// 新增/更新路由表单选中的兜底模型 ID（空字符串表示不设置）
const routeFallback = ref('')

// 可配置路由的任务类型下拉选项
const routeTaskOptions = computed(() => [
  { id: 'chat', label: t('settings.models.routes.tasks.chat') },
  { id: 'deep_synthesis', label: t('settings.models.routes.tasks.deep_synthesis') },
  { id: 'assist', label: t('settings.models.routes.tasks.assist') },
  { id: 'ocr', label: t('settings.models.routes.tasks.ocr') },
  { id: 'embedding', label: t('settings.models.routes.tasks.embedding') },
  { id: 'rerank', label: t('settings.models.routes.tasks.rerank') },
])

/**
 * 根据任务类型标识返回对应的国际化展示标签。
 */
function routeTaskLabel(taskType: string) {
  // 在选项中查找匹配标签，未命中时直接返回原始标识
  return routeTaskOptions.value.find((opt) => opt.id === taskType)?.label ?? taskType
}

/**
 * 根据模型 ID 解析展示名称，空值返回“无”，未命中返回 ID 前 8 位。
 */
function modelNameById(id?: string | null) {
  // 未绑定模型时显示国际化“无”文案
  if (!id) return t('common.actions.none')
  // 查找模型名称，找不到则截断 ID 显示
  return models.value.find((m) => m.id === id)?.name || id.slice(0, 8)
}

/**
 * 保存或覆盖当前任务类型的模型主备路由规则。
 */
async function saveRoute() {
  // 主模型为必填项，缺失时提示错误并终止
  if (!routePrimary.value) {
    error.value = t('settings.models.routes.selectPrimaryErr')
    return
  }
  // 清空旧的提示文案
  error.value = ''
  notice.value = ''
  try {
    // 调用路由更新接口提交任务类型与主备模型
    await api('/api/v1/model-routes', {
      method: 'PUT',
      body: JSON.stringify({
        task_type: routeTask.value,
        primary_model_id: routePrimary.value,
        fallback_model_id: routeFallback.value || null,
      }),
    })
    // 设置保存成功提示并刷新列表
    notice.value = t('settings.models.routes.savedNotice')
    await loadAll()
  } catch (err) {
    // 展示后端错误信息或默认失败文案
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.routes.saveFailed')
  }
}

/**
 * 删除指定 ID 的模型任务路由规则并刷新数据。
 */
async function deleteRoute(id: string) {
  try {
    // 调用删除路由接口
    await api(`/api/v1/model-routes/${id}`, { method: 'DELETE' })
    // 删除成功后重新加载列表
    await loadAll()
  } catch (err) {
    // 展示后端错误信息或默认删除失败文案
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.routes.deleteFailed')
  }
}

/**
 * 并行拉取模型列表、预设模板及任务路由规则。
 */
async function loadAll() {
  // 开启加载态并清空历史错误
  loading.value = true
  error.value = ''
  try {
    // 并发请求三类配置数据，路由接口失败时容错为空数组
    const [m, p, r] = await Promise.all([
      api<PublicModel[]>('/api/v1/models'),
      api<ModelPreset[]>('/api/v1/models/presets'),
      api<ModelRoute[]>('/api/v1/model-routes').catch(() => [] as ModelRoute[]),
    ])
    // 写入模型、预设和路由状态
    models.value = m
    presets.value = p
    modelRoutes.value = r
    // 若尚未选择主路由模型且已有模型，则默认选中第一项
    if (!routePrimary.value && m.length) routePrimary.value = m[0].id
  } catch (err) {
    // 展示加载失败错误信息
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.loadFailed')
  } finally {
    // 结束加载态
    loading.value = false
  }
}

/**
 * 切换能力槽位筛选：重复点击同一已激活槽位时恢复为全部列表。
 */
function toggleFilter(target: 'all' | ModelType) {
  filterType.value = filterType.value === target && target !== 'all' ? 'all' : target
}

/**
 * 打开新增模型表单，并根据当前筛选槽位预填初始能力与默认项。
 */
function openCreate() {
  // 关闭可能处于展开态的编辑表单
  editingId.value = null
  // 若当前正在筛选某类能力则默认新增该能力，否则默认 chat
  const initType: ModelType = filterType.value === 'all' ? 'chat' : filterType.value
  // 若该能力尚无任何模型，则自动勾选为默认模型
  const hasAny = countByType(initType) > 0
  // 写入新增表单初始默认值（默认指向本地 Ollama）
  createInitial.value = {
    name: '',
    model_types: [initType],
    default_for: hasAny ? [] : [initType],
    provider: 'ollama',
    base_url: 'http://127.0.0.1:11434',
    is_local: true,
  }
  // 展开新增表单并清空提示横幅
  createOpen.value = true
  error.value = ''
  notice.value = ''
}

/**
 * 展开或收起指定模型的内联编辑表单。
 */
function toggleEdit(item: PublicModel) {
  // 清空横幅提示
  error.value = ''
  notice.value = ''
  // 再次点击当前编辑项时直接收起
  if (editingId.value === item.id) {
    editingId.value = null
    return
  }
  // 互斥关闭新增表单
  createOpen.value = false
  // 将选中模型配置映射为表单初始值
  editingInitial.value = {
    name: item.name,
    model_types: modelTypesOf(item),
    default_for: defaultForOf(item),
    provider: item.provider,
    base_url: item.base_url,
    model_identifier: item.model_identifier,
    embedding_dim: item.embedding_dim,
    is_local: item.is_local,
    extra_config: item.extra_config ?? {},
  }
  // 记录当前正在编辑的模型 ID
  editingId.value = item.id
}

/**
 * 提交新增模型请求，并在触发重建索引时展示排队数量。
 */
async function submitCreate(payload: Record<string, unknown>) {
  // 开启保存态并清空旧提示
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    // 发起创建模型请求
    const res = await api<PublicModel & { reindex_queued?: number }>('/api/v1/models', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    // 关闭新增表单
    createOpen.value = false
    // 根据后端是否返回重建索引数量展示对应成功提示
    notice.value = res.reindex_queued
      ? t('settings.models.notices.createdReindex', { count: res.reindex_queued })
      : t('settings.models.notices.created')
    // 重新拉取模型列表与槽位汇总
    await loadAll()
  } catch (err) {
    // 展示保存失败错误信息
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.saveFailed')
  } finally {
    // 复位保存态
    saving.value = false
  }
}

/**
 * 提交编辑后的模型配置更新，并在触发重建索引时给出提示。
 */
async function submitEdit(item: PublicModel, payload: Record<string, unknown>) {
  // 开启保存态并清空旧提示
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    // 发起局部更新模型请求
    const res = await api<PublicModel & { reindex_queued?: number }>(`/api/v1/models/${item.id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    // 关闭编辑表单
    editingId.value = null
    // 根据是否触发向量重建展示对应更新成功提示
    notice.value = res.reindex_queued
      ? t('settings.models.notices.updatedReindex', { count: res.reindex_queued })
      : t('settings.models.notices.updated')
    // 重新拉取列表同步最新状态
    await loadAll()
  } catch (err) {
    // 展示保存失败错误信息
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.saveFailed')
  } finally {
    // 复位保存态
    saving.value = false
  }
}

/**
 * 切换指定模型在某能力类型上的默认角色（仅管理员可执行）。
 */
async function toggleDefaultRole(item: PublicModel, modelType: ModelType) {
  // 非管理员直接忽略操作
  if (!auth.isAdmin) return
  // 记录当前正在变更默认状态的徽章键用于局部禁用
  const key = `${item.id}:${modelType}`
  togglingDefaultKey.value = key
  error.value = ''
  notice.value = ''
  try {
    // 计算目标默认状态（取反）
    const nextState = !isDefaultFor(item, modelType)
    // 调用 PATCH 接口仅更新对应能力类型的默认标记
    const res = await api<PublicModel & { reindex_queued?: number }>(`/api/v1/models/${item.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ default_type: modelType, is_default: nextState }),
    })
    // 组装设为默认或取消默认的基础提示文案
    const baseMsg = nextState
      ? t('settings.models.notices.setDefault', { name: item.name, type: typeLabelMap[modelType] })
      : t('settings.models.notices.unsetDefault', { name: item.name, type: typeLabelMap[modelType] })
    // 若同时触发了向量重建则拼接排队数量说明
    notice.value = res.reindex_queued
      ? t('settings.models.notices.defaultReindex', { base: baseMsg, count: res.reindex_queued })
      : baseMsg
    // 刷新模型列表与槽位状态
    await loadAll()
  } catch (err) {
    // 展示切换默认角色失败原因
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.toggleDefaultFailed')
  } finally {
    // 清除局部禁用键
    togglingDefaultKey.value = null
  }
}

/**
 * 弹窗二次确认后删除指定模型配置。
 */
async function removeModel(item: PublicModel) {
  // 读取模型能力列表并拼接为展示文案
  const types = modelTypesOf(item)
  const typeText = types.map((t) => typeLabelMap[t]).join(' / ')
  // 弹出危险操作确认对话框，多能力模型使用更明确的提醒文案
  const confirmed = await confirmDialog({
    title: t('settings.models.notices.deleteTitle'),
    message:
      types.length > 1
        ? t('settings.models.notices.deleteMsgMulti', { name: item.name, types: typeText })
        : t('settings.models.notices.deleteMsgSingle', { name: item.name }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!confirmed) return
  // 清空旧横幅提示
  error.value = ''
  notice.value = ''
  try {
    // 发起删除模型请求
    await api(`/api/v1/models/${item.id}`, { method: 'DELETE' })
    // 若删除的正好是正在编辑的模型则收起编辑区
    if (editingId.value === item.id) editingId.value = null
    // 重新加载模型列表
    await loadAll()
  } catch (err) {
    // 展示删除失败错误文案
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.deleteFailed')
  }
}

/**
 * 对指定模型发起全协议连通性探测，并在首次探测到嵌入维度后刷新列表。
 */
async function testModel(item: PublicModel) {
  // 标记当前正在探测的模型 ID
  testingId.value = item.id
  error.value = ''
  try {
    // 不传 model_type，后端将逐项探测该模型已启用的全部协议并返回明细。
    const res = await api<TestResult>(`/api/v1/models/${item.id}/test`, { method: 'POST' })
    // 将探测结果合并写入缓存字典
    testResults.value = { ...testResults.value, [item.id]: res }
    // 若本次新探测到嵌入维度且原记录为空，则刷新列表以持久化展示最新维度
    if ((res.detected_dim || res.results?.embedding?.detected_dim) && !item.embedding_dim) {
      await loadAll()
    }
  } catch (err) {
    // 请求异常时写入失败态探测结果用于卡片内展示
    testResults.value = {
      ...testResults.value,
      [item.id]: { ok: false, latency_ms: 0, message: err instanceof ApiClientError ? err.message : t('settings.models.probeFailed') },
    }
  } finally {
    // 清除探测中标记
    testingId.value = null
  }
}

/**
 * 弹窗确认后手动触发全库有效文档向量索引强制重建（仅管理员可执行）。
 */
async function reindexAllDocs() {
  if (!auth.isAdmin || reindexing.value) return
  if (!hasEmbeddingModel.value) {
    error.value = t('settings.models.reindexAllNeedEmbed')
    return
  }
  const confirmed = await confirmDialog({
    title: t('settings.models.reindex.confirmTitle'),
    message: t('settings.models.reindex.confirmMsg'),
    confirmText: t('settings.models.reindex.confirmBtn'),
    tone: 'warning',
  })
  if (!confirmed) return
  reindexing.value = true
  error.value = ''
  notice.value = ''
  try {
    const res = await api<{ reindex_queued: number }>('/api/v1/models/reindex', { method: 'POST' })
    notice.value = res.reindex_queued > 0
      ? t('settings.models.notices.reindexQueued', { count: res.reindex_queued })
      : t('settings.models.notices.reindexEmpty')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('settings.models.notices.reindexFailed')
  } finally {
    reindexing.value = false
  }
}

// 组件挂载时拉取模型、预设与路由初始数据
onMounted(() => void loadAll())
// 语言切换后重新获取对应语言的模型预设说明，忽略静默失败
watch(locale, () => {
  void api<ModelPreset[]>('/api/v1/models/presets').then((p) => { presets.value = p }).catch(() => {})
})
</script>

<template>
  <!-- 设置中心整体两行网格容器（顶栏 + 主体布局） -->
  <div class="settings-page">
    <!-- 顶部返回栏、标题、版本徽章与语言切换器 -->
    <header class="settings-top">
      <RouterLink class="back" to="/app">
        <ArrowLeft :size="16" />
        {{ t('common.actions.backToWorkspace') }}
      </RouterLink>
      <strong>{{ t('settings.title') }}</strong>
      <div class="settings-top-right">
        <span v-if="auth.appVersionLabel" class="settings-version">{{ auth.appVersionLabel }}</span>
        <LocaleToggle />
      </div>
    </header>

    <!-- 设置主体区域：左侧分组导航 + 右侧面板内容 -->
    <div class="settings-layout">
      <!-- 左侧设置分组导航栏 -->
      <aside class="settings-nav">
        <!-- AI 能力分组 -->
        <p class="nav-group">{{ t('settings.nav.groups.ai') }}</p>
        <button type="button" class="nav-item" :class="{ active: section === 'models' }" @click="selectSection('models')">
          <Cpu :size="15" />
          {{ t('settings.nav.items.models') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'tokens' }" @click="selectSection('tokens')">
          <KeyRound :size="15" />
          {{ t('settings.nav.items.tokens') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'rageval' }" @click="selectSection('rageval')">
          <FlaskConical :size="15" />
          {{ t('settings.nav.items.rageval') }}
        </button>
        <!-- 空间与成员分组 -->
        <p class="nav-group">{{ t('settings.nav.groups.spaces') }}</p>
        <button type="button" class="nav-item" :class="{ active: section === 'teams' }" @click="selectSection('teams')">
          <Users :size="15" />
          {{ t('settings.nav.items.teams') }}
        </button>
        <!-- 仅管理员可见的用户管理入口 -->
        <button v-if="auth.isAdmin" type="button" class="nav-item" :class="{ active: section === 'users' }" @click="selectSection('users')">
          <UserCog :size="15" />
          {{ t('settings.nav.items.users') }}
        </button>
        <!-- 治理与同步分组 -->
        <p class="nav-group">{{ t('settings.nav.groups.governance') }}</p>
        <button type="button" class="nav-item" :class="{ active: section === 'backups' }" @click="selectSection('backups')">
          <Archive :size="15" />
          {{ t('settings.nav.items.backups') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'security' }" @click="selectSection('security')">
          <ShieldCheck :size="15" />
          {{ t('settings.nav.items.security') }}
        </button>
        <!-- 仅管理员可见的审计日志入口 -->
        <button v-if="auth.isAdmin" type="button" class="nav-item" :class="{ active: section === 'audit' }" @click="selectSection('audit')">
          <ScrollText :size="15" />
          {{ t('settings.nav.items.audit') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'gitsync' }" @click="selectSection('gitsync')">
          <GitBranch :size="15" />
          {{ t('settings.nav.items.gitsync') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'rss' }" @click="selectSection('rss')">
          <Rss :size="15" />
          {{ t('settings.nav.items.rss') }}
        </button>
        <!-- 个人偏好分组 -->
        <p class="nav-group">{{ t('settings.nav.groups.preferences') }}</p>
        <button type="button" class="nav-item" :class="{ active: section === 'profile' }" @click="selectSection('profile')">
          <User :size="15" />
          {{ t('settings.nav.items.profile') }}
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'usage' }" @click="selectSection('usage')">
          <Activity :size="15" />
          {{ t('settings.nav.items.usage') }}
        </button>
      </aside>

      <!-- 右侧主内容区 -->
      <main class="settings-main">
        <!-- 根据当前激活分区渲染对应子面板组件，默认展示模型配置视图 -->
        <TokensPanel v-if="section === 'tokens'" />
        <TeamsPanel v-else-if="section === 'teams'" />
        <UsersPanel v-else-if="section === 'users'" />
        <BackupsPanel v-else-if="section === 'backups'" />
        <SecurityPanel v-else-if="section === 'security'" />
        <AuditLogsPanel v-else-if="section === 'audit'" />
        <GitSyncPanel v-else-if="section === 'gitsync'" />
        <RagEvalPanel v-else-if="section === 'rageval'" />
        <RssSyncPanel v-else-if="section === 'rss'" />
        <ProfilePanel v-else-if="section === 'profile'" />
        <AppearanceUsagePanel v-else-if="section === 'usage'" />
        <template v-else>
          <!-- 模型配置页标题栏与新增按钮 -->
          <div class="head-row">
            <div>
              <h1>{{ t('settings.models.title') }}</h1>
              <p class="muted">{{ t('settings.models.subtitle') }}</p>
            </div>
            <!-- 仅管理员可手动重建全库索引或添加模型 -->
            <div v-if="auth.isAdmin" class="head-actions">
              <button
                type="button"
                class="ghost"
                :disabled="reindexing || !hasEmbeddingModel"
                :title="hasEmbeddingModel ? t('settings.models.reindexAllTitle') : t('settings.models.reindexAllNeedEmbed')"
                @click="reindexAllDocs"
              >
                <Loader2 v-if="reindexing" :size="15" class="spin" />
                <RefreshCw v-else :size="15" />
                {{ reindexing ? t('settings.models.reindexingAll') : t('settings.models.reindexAll') }}
              </button>
              <button type="button" class="primary" @click="openCreate">
                <Plus :size="15" />
                {{ t('settings.models.addModel') }}
              </button>
            </div>
          </div>

          <!-- 只读提示、错误提示与操作成功通知横幅 -->
          <p v-if="!auth.isAdmin" class="info-banner">{{ t('settings.models.readOnlyHint') }}</p>
          <p v-if="error" class="err-banner">{{ error }}</p>
          <p v-if="notice" class="ok-banner">{{ notice }}</p>

          <!-- 四类模型能力槽位总览卡片区（点击可切换对应筛选） -->
          <section class="slot-section" :aria-label="t('settings.models.slotsAria')">
            <div class="slot-grid">
              <button
                v-for="slot in slotSummaries"
                :key="slot.id"
                type="button"
                class="slot-card"
                :class="{ active: filterType === slot.id, ready: Boolean(slot.active) }"
                @click="toggleFilter(slot.id)"
              >
                <div class="slot-head">
                  <strong>{{ slot.label }}</strong>
                  <span class="slot-count">{{ t('settings.models.slotCount', { count: slot.count }) }}</span>
                </div>
                <p class="slot-current">
                  <!-- 状态指示点：已配置为绿色，空槽位为灰色 -->
                  <span v-if="slot.active" class="dot ok" />
                  <span v-else class="dot empty" />
                  <span class="slot-name">{{ slot.active ? slot.active.name : t('settings.models.slotUnconfigured') }}</span>
                  <span v-if="slot.active && !slot.isExplicitDefault" class="slot-tag">{{ t('settings.models.slotAutoSelected') }}</span>
                </p>
                <span class="slot-desc">{{ slot.desc }}</span>
              </button>
            </div>
          </section>

          <!-- 新增模型配置表单（管理员点击添加后展开） -->
          <ModelConfigForm
            v-if="createOpen && auth.isAdmin"
            :is-edit="false"
            :presets="presets"
            :initial="createInitial"
            :saving="saving"
            @submit="submitCreate"
            @cancel="createOpen = false"
          />

          <!-- 模型列表能力类型筛选药丸栏 -->
          <div class="filter-bar">
            <span class="muted">{{ t('settings.models.listLabel') }}</span>
            <button
              type="button"
              class="filter-pill"
              :class="{ active: filterType === 'all' }"
              @click="filterType = 'all'"
            >
              {{ t('settings.models.allCount', { count: models.length }) }}
            </button>
            <button
              v-for="meta in typeMeta"
              :key="meta.id"
              type="button"
              class="filter-pill"
              :class="{ active: filterType === meta.id }"
              @click="filterType = meta.id"
            >
              {{ meta.short }} ({{ countByType(meta.id) }})
            </button>
          </div>

          <!-- 模型列表加载态、空态与卡片列表分支 -->
          <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
          <div v-else-if="!filteredModels.length" class="empty-card">
            <!-- 区分全部列表为空与当前筛选分类下为空 -->
            <template v-if="filterType === 'all'">{{ t('settings.models.emptyAll') }}</template>
            <template v-else>{{ t('settings.models.emptyFiltered', { type: typeLabelMap[filterType] }) }}</template>
          </div>
          <div v-else class="model-list">
            <div v-for="item in filteredModels" :key="item.id" class="model-item" :class="{ editing: editingId === item.id }">
              <!-- 单个模型信息展示卡片 -->
              <article class="model-card" :class="{ expanded: editingId === item.id }">
                <div class="card-head">
                  <!-- 模型名称与部署方式、服务商标签 -->
                  <div class="card-title-row">
                    <strong>{{ item.name }}</strong>
                    <span class="pill">{{ item.is_local ? t('settings.models.local') : t('settings.models.cloud') }}</span>
                    <span class="pill">{{ item.provider }}</span>
                  </div>
                  <!-- 管理员操作按钮组：连通性探测、展开编辑、删除 -->
                  <div v-if="auth.isAdmin" class="card-actions">
                    <button type="button" class="ghost" :disabled="testingId === item.id" @click="testModel(item)">
                      <!-- 探测状态图标：运行中显示旋转图标，空闲显示闪电图标 -->
                      <Loader2 v-if="testingId === item.id" :size="14" class="spin" />
                      <Zap v-else :size="14" />
                      {{ t('settings.models.testConnection') }}
                    </button>
                    <button type="button" class="ghost" :class="{ active: editingId === item.id }" @click="toggleEdit(item)">
                      {{ editingId === item.id ? t('common.actions.collapse') : t('common.actions.edit') }}
                    </button>
                    <button type="button" class="ghost danger" @click="removeModel(item)">
                      <Trash2 :size="14" />
                    </button>
                  </div>
                </div>

                <!-- 模型标识、请求地址、API Key 配置状态及嵌入维度信息 -->
                <p class="meta-line">
                  <code>{{ item.model_identifier }}</code> · <span>{{ item.base_url }}</span> ·
                  <span>{{ item.has_api_key ? t('settings.models.hasApiKey') : t('settings.models.noApiKey') }}</span>
                  <span v-if="item.embedding_dim && modelTypesOf(item).includes('embedding')"> · {{ t('settings.models.dimension', { dim: item.embedding_dim }) }}</span>
                </p>

                <!-- 能力标签徽章行（管理员点击可切换对应能力的默认模型） -->
                <div class="cap-row">
                  <!-- 遍历模型已启用能力并区分管理员可交互按钮与普通成员只读徽章 -->
                  <template v-for="tKey in modelTypesOf(item)" :key="tKey">
                    <button
                      v-if="auth.isAdmin"
                      type="button"
                      class="cap-badge"
                      :class="{ 'is-default': isDefaultFor(item, tKey) }"
                      :disabled="togglingDefaultKey === `${item.id}:${tKey}`"
                      :title="isDefaultFor(item, tKey) ? t('settings.models.unsetDefaultTitle', { type: typeLabelMap[tKey] }) : t('settings.models.setDefaultTitle', { type: typeLabelMap[tKey] })"
                      @click="toggleDefaultRole(item, tKey)"
                    >
                      <Star :size="12" :fill="isDefaultFor(item, tKey) ? 'currentColor' : 'none'" />
                      {{ typeLabelMap[tKey] }}{{ isDefaultFor(item, tKey) ? ` · ${t('settings.models.defaultTag')}` : '' }}
                    </button>
                    <span v-else class="cap-badge readonly" :class="{ 'is-default': isDefaultFor(item, tKey) }">
                      <Star v-if="isDefaultFor(item, tKey)" :size="12" fill="currentColor" />
                      {{ typeLabelMap[tKey] }}{{ isDefaultFor(item, tKey) ? ` · ${t('settings.models.defaultTag')}` : '' }}
                    </span>
                  </template>
                  <span v-if="auth.isAdmin" class="cap-hint">{{ t('settings.models.badgeHint') }}</span>
                </div>

                <!-- 嵌入模型维度不一致警告 -->
                <p v-if="item.dim_warning" class="warn-line">{{ item.dim_warning }}</p>

                <!-- 协议连通性探测结果明细列表 -->
                <div v-if="probeEntries(item).length" class="probe-list">
                  <div
                    v-for="entry in probeEntries(item)"
                    :key="entry.type"
                    class="probe-line"
                    :class="entry.result.ok ? 'ok' : 'fail'"
                  >
                    <!-- 成功或失败状态图标 -->
                    <CheckCircle2 v-if="entry.result.ok" :size="14" />
                    <XCircle v-else :size="14" />
                    <strong>{{ typeLabelMap[entry.type] }}</strong>
                    <!-- 探测结果耗时、自动检测维度或失败原因文案 -->
                    <span v-if="entry.result.ok">
                      {{ t('settings.models.probeOk', { ms: entry.result.latency_ms }) }}
                      <template v-if="entry.result.detected_dim"> · {{ t('settings.models.probeDetectedDim', { dim: entry.result.detected_dim }) }}</template>
                    </span>
                    <span v-else>{{ entry.result.message || t('settings.models.probeFailed') }}</span>
                    <span v-if="entry.result.dim_warning" class="warn-inline">{{ entry.result.dim_warning }}</span>
                  </div>
                </div>
              </article>

              <!-- 展开态内联编辑模型配置表单（仅管理员可见） -->
              <ModelConfigForm
                v-if="editingId === item.id && auth.isAdmin"
                :key="item.id"
                :is-edit="true"
                :presets="presets"
                :initial="editingInitial"
                :saving="saving"
                @submit="submitEdit(item, $event)"
                @cancel="editingId = null"
              />
            </div>
          </div>

          <!-- 任务级主备模型路由配置区（存在至少一个模型时展示） -->
          <section v-if="models.length" class="route-box" style="margin-top:16px;padding:14px;border:1px solid var(--border-subtle);border-radius:12px;background:var(--bg-surface);display:grid;gap:10px">
            <strong>{{ t('settings.models.routes.title') }}</strong>
            <!-- 管理员路由配置表单栏 -->
            <div v-if="auth.isAdmin" style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">
              <select v-model="routeTask" style="border:1px solid var(--border-subtle);background:var(--bg-canvas);color:var(--text-primary);border-radius:8px;padding:6px 8px;font-size:13px">
                <option v-for="rtOpt in routeTaskOptions" :key="rtOpt.id" :value="rtOpt.id">{{ rtOpt.label }}</option>
              </select>
              <select v-model="routePrimary" style="border:1px solid var(--border-subtle);background:var(--bg-canvas);color:var(--text-primary);border-radius:8px;padding:6px 8px;font-size:13px">
                <option v-for="m in models" :key="m.id" :value="m.id">{{ t('settings.models.routes.primaryPrefix', { name: m.name }) }}</option>
              </select>
              <select v-model="routeFallback" style="border:1px solid var(--border-subtle);background:var(--bg-canvas);color:var(--text-primary);border-radius:8px;padding:6px 8px;font-size:13px">
                <option value="">{{ t('settings.models.routes.fallbackNone') }}</option>
                <option v-for="m in models" :key="m.id" :value="m.id">{{ t('settings.models.routes.fallbackPrefix', { name: m.name }) }}</option>
              </select>
              <button type="button" class="ghost" @click="saveRoute">{{ t('settings.models.routes.saveBtn') }}</button>
            </div>
            <!-- 已保存的路由规则列表与空态提示 -->
            <div v-if="modelRoutes.length" style="display:grid;gap:6px">
              <div v-for="rt in modelRoutes" :key="rt.id" style="display:flex;justify-content:space-between;align-items:center;gap:8px;font-size:12.5px;padding:6px 8px;border-radius:8px;background:var(--bg-canvas);border:1px solid var(--border-subtle)">
                <span><strong>{{ routeTaskLabel(rt.task_type) }}</strong>: {{ t('settings.models.routes.summary', { primary: modelNameById(rt.primary_model_id), fallback: modelNameById(rt.fallback_model_id) }) }}</span>
                <button v-if="auth.isAdmin" type="button" class="ghost danger" @click="deleteRoute(rt.id)">{{ t('common.actions.delete') }}</button>
              </div>
            </div>
            <p v-else class="muted" style="margin:0">{{ t('settings.models.routes.empty') }}</p>
          </section>
        </template>
      </main>
    </div>
  </div>
</template>

<style scoped>
/* 页面整体上下两行网格布局 */
.settings-page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
/* 顶部导航栏与右侧版本、语言切换区 */
.settings-top { display: flex; align-items: center; gap: 16px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.settings-top-right { margin-left: auto; display: inline-flex; align-items: center; gap: 10px; }
.settings-version { font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--text-primary); text-decoration: none; font-size: 13px; }
.back:hover { color: var(--accent-primary); }
/* 主体双栏布局：左侧导航 + 右侧面板 */
.settings-layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); }
.settings-nav { background: var(--bg-surface); border-right: 1px solid var(--border-subtle); padding: 16px; display: grid; align-content: start; gap: 6px; }
/* 左侧导航分组标题与菜单项 */
.nav-group { margin: 10px 4px 2px; font-size: 11px; color: var(--text-muted); letter-spacing: 0.04em; text-transform: uppercase; }
.nav-group:first-child { margin-top: 0; }
.nav-item { display: flex; align-items: center; gap: 8px; border: 1px solid transparent; border-radius: 8px; padding: 8px 10px; background: transparent; color: var(--text-primary); cursor: pointer; font-size: 13px; text-align: left; }
.nav-item.active { background: var(--accent-soft); border-color: var(--border-strong); font-weight: 500; }
/* 右侧设置主内容区与头部标题行 */
.settings-main { padding: 24px 32px; max-width: 1000px; display: grid; align-content: start; gap: 16px; }
.head-row { display: flex; justify-content: space-between; gap: 16px; align-items: flex-start; flex-wrap: wrap; }
.head-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 四列能力槽位总览卡片网格 */
.slot-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.slot-card { display: grid; gap: 6px; text-align: left; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 10px; padding: 12px; cursor: pointer; }
.slot-card:hover { border-color: var(--border-strong); }
.slot-card.active { border-color: var(--accent-primary); box-shadow: inset 0 0 0 1px var(--accent-primary); background: var(--accent-soft); }
.slot-head { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.slot-head strong { font-size: 13px; }
.slot-count { font-size: 11px; color: var(--text-muted); background: var(--bg-elevated); border-radius: 999px; padding: 1px 7px; white-space: nowrap; }
.slot-current { margin: 0; display: flex; align-items: center; gap: 6px; font-size: 12px; min-width: 0; }
.slot-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-primary); }
.slot-tag { font-size: 10px; color: var(--text-muted); border: 1px solid var(--border-subtle); border-radius: 4px; padding: 0 4px; white-space: nowrap; }
.slot-desc { color: var(--text-muted); font-size: 11px; line-height: 1.4; }
/* 槽位可用状态圆点 */
.dot { width: 7px; height: 7px; border-radius: 999px; flex: none; }
.dot.ok { background: var(--accent-success); }
.dot.empty { background: var(--border-strong); }
/* 能力筛选药丸栏 */
.filter-bar { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.filter-pill { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-secondary); border-radius: 999px; padding: 4px 12px; font-size: 12px; cursor: pointer; white-space: nowrap; }
.filter-pill:hover { border-color: var(--border-strong); color: var(--text-primary); }
.filter-pill.active { border-color: var(--border-strong); background: var(--bg-elevated); color: var(--text-primary); font-weight: 600; }
/* 模型卡片列表与展开编辑态样式 */
.model-list { display: grid; gap: 10px; }
.model-item { border-radius: 12px; }
.model-item.editing { box-shadow: 0 0 0 1px var(--border-strong); }
.model-card, .empty-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; }
.model-card.expanded { border-bottom-left-radius: 0; border-bottom-right-radius: 0; border-color: var(--border-strong); }
.card-head { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
.card-title-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.card-actions { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); }
/* 模型元信息与能力徽章样式 */
.meta-line { margin: 8px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.meta-line code { color: var(--text-primary); background: var(--bg-canvas); border: 1px solid var(--border-subtle); padding: 1px 6px; border-radius: 4px; }
.cap-row { margin-top: 10px; display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.cap-badge { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-secondary); border-radius: 999px; padding: 3px 10px; font-size: 11px; cursor: pointer; }
.cap-badge:hover:not(:disabled) { border-color: var(--border-strong); color: var(--text-primary); }
.cap-badge.is-default { border-color: color-mix(in srgb, var(--accent-success) 55%, transparent); background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.cap-badge.readonly { cursor: default; }
.cap-hint { font-size: 11px; color: var(--text-muted); margin-left: 4px; }
/* 维度警告与探测结果行样式 */
.warn-line { margin: 8px 0 0; color: var(--accent-warning); font-size: 12px; background: var(--accent-warning-soft); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); border-radius: 6px; padding: 6px 8px; }
.probe-list { margin-top: 10px; display: grid; gap: 6px; }
.probe-line { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 12px; border-radius: 8px; padding: 6px 10px; }
.probe-line.ok { background: var(--accent-success-soft); color: var(--accent-success); }
.probe-line.fail { background: var(--accent-danger-soft); color: var(--accent-danger); }
.warn-inline { color: var(--accent-warning); margin-left: 4px; }
/* 全局提示横幅样式 */
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 主按钮与幽灵按钮通用样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.active { border-color: var(--border-strong); background: var(--bg-elevated); }
.ghost.danger { color: var(--accent-danger); }
/* 加载旋转动画 */
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
/* 中小屏响应式断点：折叠侧栏为顶部栏并收缩槽位列数 */
@media (max-width: 900px) {
  .settings-layout { grid-template-columns: 1fr; }
  .settings-nav { border-right: 0; border-bottom: 1px solid var(--border-subtle); }
  .slot-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .settings-main { padding: 16px; }
}
/* 超窄屏响应式断点：能力槽位改为单列 */
@media (max-width: 520px) {
  .slot-grid { grid-template-columns: 1fr; }
}
</style>
