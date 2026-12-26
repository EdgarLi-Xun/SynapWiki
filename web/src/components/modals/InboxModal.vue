<script setup lang="ts">
/**
 * 碎片收件箱弹窗组件。
 * 支持快速记录文本片段、快捷标签切换、上传图片并执行 OCR 提取、按标签筛选、单条或批量同步至团队空间，以及多选聚类归档为 FAQ 文档。
 */
// Vue 响应式引用与侦听器工具。
import { ref, watch } from 'vue'
// 国际化文案钩子。
import { useI18n } from 'vue-i18n'
// 收件箱弹窗涉及的操作图标组件。
import { FolderOutput, ImagePlus, Inbox, Plus, Trash2, Users, X } from 'lucide-vue-next'
// 统一 API 请求封装与业务错误类。
import { api, ApiClientError } from '../../lib/api'
// 本地化日期时间格式化函数。
import { formatDateTime } from '../../i18n'
// 空间状态仓库，用于判断是否存在可写的团队空间。
import { useSpaceStore } from '../../stores/space'
// 团队同步子弹窗组件。
import TeamSyncModal from './TeamSyncModal.vue'
// 弹窗 Esc 键层级管理钩子。
import { useEscapeLayer } from '../ui/dialog'

/**
 * 收件箱条目数据结构。
 */
type InboxItem = {
  /** 条目唯一标识。 */
  id: string
  /** Markdown 格式的条目正文内容。 */
  content_md: string
  /** 关联的标签名称列表。 */
  tags: string[]
  /** 图片 OCR 识别出的文本，未包含识别结果时为 null。 */
  ocr_text: string | null
  /** 条目创建时间（ISO 字符串）。 */
  created_at: string
}

/**
 * 组件入参定义。
 * - open: 控制弹窗显隐状态。
 * - spaceId: 当前关联空间 ID（可选）；影响 OCR 上传与聚类归档按钮可用性。
 */
const props = defineProps<{ open: boolean; spaceId?: string }>()
/**
 * 组件事件定义。
 * - close: 请求关闭弹窗。
 * - archivedDoc: 聚类归档生成文档或同步后打开文档时回传新文档 ID。
 */
const emit = defineEmits<{ close: []; archivedDoc: [docId: string] }>()

// 获取空间状态 store 实例。
const spaces = useSpaceStore()
// 解构国际化翻译函数。
const { t } = useI18n()
// 当前展示的收件箱条目列表。
const items = ref<InboxItem[]>([])
// 标签筛选输入关键字。
const tagFilter = ref('')
// 新建条目表单的正文内容。
const content = ref('')
// 新建条目表单的标签文本（逗号、中文逗号或空格分隔）。
const tagsInput = ref('')
// 已勾选用于批量同步或聚类归档的条目 ID 列表。
const selectedIds = ref<string[]>([])
// 聚类归档或批量同步时的自定义标题。
const clusterTitle = ref('')
// 聚类归档时是否调用 AI 整理内容，默认启用。
const useAI = ref(true)
// 错误提示文本。
const err = ref('')
// 操作成功提示文本。
const msg = ref('')
// 聚类归档等批量提交进行中状态。
const busy = ref(false)
// 图片上传与 OCR 识别请求进行中状态。
const ocrBusy = ref(false)
// 隐藏文件输入控件引用，用于通过按钮触发选图。
const ocrInputRef = ref<HTMLInputElement | null>(null)
// 预设快捷标签列表。
const quickTags = ['oom', 'k8s', 'bug', 'sql', 'idea', 'todo']
// 团队同步子弹窗显隐状态。
const syncOpen = ref(false)
// 团队同步来源类型：inbox（单条）或 inbox_batch（批量）。
const syncKind = ref<'inbox' | 'inbox_batch'>('inbox')
// 单条同步时的收件箱条目 ID。
const syncSourceId = ref<string | undefined>(undefined)
// 批量同步时的收件箱条目 ID 数组。
const syncSourceIds = ref<string[]>([])
// 传入团队同步弹窗的默认文档标题。
const syncDefaultTitle = ref('')

/**
 * 打开单条收件箱记录的团队同步弹窗，并从正文首行提取默认标题。
 * @param it 待同步的收件箱条目。
 */
function openItemTeamSync(it: InboxItem) {
  // 提取正文第一行、去除 Markdown 标题井号并截断至 48 字符，为空时回退默认标题。
  const first = it.content_md.trim().split('\n')[0]?.replace(/^#+\s*/, '').slice(0, 48) || t('modals.inbox.defaultSyncTitle')
  // 设置同步模式为单条条目。
  syncKind.value = 'inbox'
  // 指定目标条目 ID。
  syncSourceId.value = it.id
  // 清空批量条目集合。
  syncSourceIds.value = []
  // 填入推导出的默认标题。
  syncDefaultTitle.value = first
  // 打开团队同步子弹窗。
  syncOpen.value = true
}

/**
 * 打开已勾选条目的批量团队同步弹窗。
 */
function openBatchTeamSync() {
  // 未勾选任何条目时直接返回。
  if (!selectedIds.value.length) return
  // 设置同步模式为批量条目。
  syncKind.value = 'inbox_batch'
  // 批量模式下清空单条 ID。
  syncSourceId.value = undefined
  // 浅拷贝当前勾选 ID 列表，防止外部后续变更影响弹窗数据。
  syncSourceIds.value = [...selectedIds.value]
  // 优先使用输入框中的标题，否则生成包含当前 UTC 日期的默认批量标题。
  syncDefaultTitle.value = clusterTitle.value.trim() || t('modals.inbox.defaultBatchSyncTitle', { date: new Date().toISOString().slice(0, 10) })
  // 打开团队同步子弹窗。
  syncOpen.value = true
}

/**
 * 团队同步成功回调，展示成功提示信息。
 */
function onInboxSynced() {
  // 写入同步完成的反馈文案。
  msg.value = t('modals.inbox.msgSynced')
}

/**
 * 切换指定快捷标签在标签输入框中的选中状态。
 * @param tag 快捷标签名（不含井号）。
 */
function toggleQuickTag(tag: string) {
  // 按英文逗号、中文逗号或空白拆分现有输入，去除前导 # 与空项。
  const tokens = tagsInput.value
    .split(/[,，\s]+/)
    .map((t) => t.replace(/^#/, '').trim())
    .filter(Boolean)
  // 已包含时移除该标签，未包含时追加到末尾，并以空格重新拼接。
  if (tokens.includes(tag)) {
    tagsInput.value = tokens.filter((t) => t !== tag).join(' ')
  } else {
    tagsInput.value = [...tokens, tag].join(' ')
  }
}

/**
 * 上传图片资源并调用 OCR 接口，将识别出的文本追加到收件箱正文输入框。
 * @param event 原生文件输入 change 事件。
 */
async function onOCRUpload(event: Event) {
  // 断言事件目标为文件输入元素。
  const input = event.target as HTMLInputElement
  // 获取首个选中图片文件。
  const file = input.files?.[0]
  // 立即清空 input 值，确保用户重复选择同一张图片时仍能触发 change 事件。
  input.value = ''
  // 缺少文件、缺少目标空间 ID 或正在执行 OCR 时直接跳过。
  if (!file || !props.spaceId || ocrBusy.value) return
  // 标记 OCR 处理中状态。
  ocrBusy.value = true
  // 清空旧错误提示。
  err.value = ''
  // 清空旧成功提示。
  msg.value = ''
  try {
    // 构造资源上传表单数据。
    const form = new FormData()
    // 写入图片文件字段。
    form.set('file', file)
    // 绑定上传资源所属空间 ID。
    form.set('space_id', props.spaceId)
    // 第一步：上传图片到资源服务获取资源 ID。
    const up = await api<{ id: string; url: string }>('/api/v1/assets', { method: 'POST', body: form })
    // 第二步：针对已上传资源触发 OCR 文本提取。
    const ocr = await api<{ extracted_text: string }>(`/api/v1/assets/${up.id}/ocr`, { method: 'POST' })
    // 已有正文内容时先加空行分隔，避免直接粘连。
    const prefix = content.value.trim() ? `${content.value.trim()}\n\n` : ''
    // 将 OCR 提取文本追加进正文输入框。
    content.value = `${prefix}${ocr.extracted_text}`
    // 标签输入框中未出现 ocr 字样时自动补上 ocr 标签。
    if (!tagsInput.value.includes('ocr')) {
      tagsInput.value = `${tagsInput.value.trim()} ocr`.trim()
    }
    // 写入 OCR 识别完成提示。
    msg.value = t('modals.inbox.msgOcrDone')
  } catch (e) {
    // 优先展示业务错误信息，否则回退通用 OCR 失败文案。
    err.value = e instanceof ApiClientError ? e.message : t('modals.inbox.errOcrFailed')
  } finally {
    // 无论成功或失败均重置 OCR 忙碌状态。
    ocrBusy.value = false
  }
}

/**
 * 加载收件箱条目列表，按当前标签筛选关键字过滤。
 */
async function load() {
  // 清空旧错误提示。
  err.value = ''
  try {
    // 筛选关键字非空时拼接 URL 编码后的 tag 查询参数。
    const qs = tagFilter.value.trim() ? `?tag=${encodeURIComponent(tagFilter.value.trim())}` : ''
    // 请求收件箱列表接口并更新本地列表状态。
    items.value = await api<InboxItem[]>(`/api/v1/inbox${qs}`)
  } catch (e) {
    // 捕获异常并更新错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.inbox.errLoadFailed')
  }
}

/**
 * 提交新建一条收件箱记录，成功后清空输入并刷新列表。
 */
async function addItem() {
  // 正文为空或仅含空白时忽略提交。
  if (!content.value.trim()) return
  // 清空旧错误提示。
  err.value = ''
  // 清空旧成功提示。
  msg.value = ''
  // 解析标签输入文本：按英文/中文逗号或空白切分、去除前导 # 并过滤空项。
  const tags = tagsInput.value
    .split(/[,，\s]+/)
    .map((t) => t.replace(/^#/, '').trim())
    .filter(Boolean)
  try {
    // 发送创建收件箱条目请求。
    await api('/api/v1/inbox', {
      method: 'POST',
      body: JSON.stringify({ content_md: content.value.trim(), tags }),
    })
    // 清空正文输入框。
    content.value = ''
    // 清空标签输入框。
    tagsInput.value = ''
    // 重新加载列表以展示新增记录。
    await load()
  } catch (e) {
    // 捕获保存异常并展示错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.inbox.errSaveFailed')
  }
}

/**
 * 删除指定 ID 的收件箱条目，并同步移除其勾选状态。
 * @param id 待删除条目 ID。
 */
async function removeItem(id: string) {
  try {
    // 调用删除接口移除条目。
    await api(`/api/v1/inbox/${id}`, { method: 'DELETE' })
    // 若该条目此前处于勾选态，从 selectedIds 中剔除。
    selectedIds.value = selectedIds.value.filter((x) => x !== id)
    // 重新拉取最新列表。
    await load()
  } catch (e) {
    // 捕获删除异常并展示错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.inbox.errDeleteFailed')
  }
}

/**
 * 切换单条收件箱记录的多选勾选状态。
 * @param id 目标条目 ID。
 */
function toggleSelect(id: string) {
  // 已选中时过滤移除，未选中时追加到新数组。
  if (selectedIds.value.includes(id)) selectedIds.value = selectedIds.value.filter((x) => x !== id)
  else selectedIds.value = [...selectedIds.value, id]
}

/**
 * 将已勾选的收件箱条目聚类归档为目标空间下的一篇 FAQ 文档。
 */
async function clusterArchive() {
  // 缺少空间 ID 或未勾选条目时直接返回。
  if (!props.spaceId || !selectedIds.value.length) return
  // 进入提交忙碌状态。
  busy.value = true
  // 清空旧错误提示。
  err.value = ''
  // 清空旧成功提示。
  msg.value = ''
  try {
    // 调用聚类归档接口，固定生成 faq 类型文档并按开关决定是否启用 AI 整理。
    const doc = await api<{ id: string }>('/api/v1/inbox/cluster', {
      method: 'POST',
      body: JSON.stringify({
        space_id: props.spaceId,
        item_ids: selectedIds.value,
        title: clusterTitle.value.trim(),
        doc_type: 'faq',
        use_ai: useAI.value,
      }),
    })
    // 清空已选条目集合。
    selectedIds.value = []
    // 清空归档标题输入框。
    clusterTitle.value = ''
    // 写入归档成功提示。
    msg.value = t('modals.inbox.msgArchived')
    // 刷新收件箱列表以反映归档结果。
    await load()
    // 通知父组件打开或定位新生成的归档文档。
    emit('archivedDoc', doc.id)
  } catch (e) {
    // 捕获归档异常并展示错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.inbox.errArchiveFailed')
  } finally {
    // 无论成功或失败均解除忙碌状态。
    busy.value = false
  }
}

// 仅在团队同步子弹窗未打开时允许 Esc 关闭收件箱弹窗，层级 100 与遮罩 z-index 一致。
useEscapeLayer(() => props.open && !syncOpen.value, () => emit('close'), 100)
// 侦听弹窗打开状态：打开时按需拉取空间列表（忽略异常）并加载收件箱条目。
watch(() => props.open, (v) => {
  if (v) {
    if (!spaces.team.length) void spaces.load().catch(() => {})
    void load()
  }
})
// 侦听标签筛选变化：弹窗处于打开状态时实时重新查询列表。
watch(tagFilter, () => { if (props.open) void load() })
</script>

<template>
  <!-- 将收件箱弹窗挂载到 body 下 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <!-- 收件箱弹窗主体对话框 -->
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.inbox.ariaLabel')">
          <!-- 弹窗头部：图标、标题与关闭按钮 -->
          <header>
            <div class="h-title"><Inbox :size="17" /><strong>{{ t('modals.inbox.title') }}</strong></div>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>

          <!-- 快速记录表单：正文输入、快捷标签、标签输入、OCR 与提交按钮 -->
          <form class="capture" @submit.prevent="addItem">
            <textarea v-model="content" rows="2" :placeholder="t('modals.inbox.contentPlaceholder')" @keydown.ctrl.enter.prevent="addItem" />
            <!-- 预设快捷标签选择栏 -->
            <div class="quick-tags">
              <button
                v-for="qt in quickTags"
                :key="qt"
                type="button"
                class="qt-chip"
                :class="{ active: tagsInput.split(/[,，\s]+/).map((x) => x.replace(/^#/, '')).includes(qt) }"
                @click="toggleQuickTag(qt)"
              >
                #{{ qt }}
              </button>
            </div>
            <!-- 标签输入与 OCR、记录按钮行 -->
            <div class="capture-row">
              <input v-model="tagsInput" :placeholder="t('modals.inbox.tagsPlaceholder')" />
              <input ref="ocrInputRef" type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden @change="onOCRUpload" />
              <button type="button" class="ghost-btn" :disabled="!spaceId || ocrBusy" :title="t('modals.inbox.ocrTitle')" @click="ocrInputRef?.click()">
                <ImagePlus :size="14" />
                {{ ocrBusy ? t('modals.inbox.ocrBusy') : t('modals.inbox.ocrButton') }}
              </button>
              <button type="submit" class="primary"><Plus :size="14" />{{ t('modals.inbox.record') }}</button>
            </div>
          </form>

          <!-- 筛选与批量操作工具栏 -->
          <div class="toolbar">
            <input v-model="tagFilter" :placeholder="t('modals.inbox.filterPlaceholder')" />
            <template v-if="selectedIds.length && (spaceId || spaces.hasWritableTeam)">
              <!-- 批量归档或同步的标题输入与 AI 开关 -->
              <input v-model="clusterTitle" :placeholder="t('modals.inbox.clusterTitlePlaceholder')" />
              <label v-if="spaceId" class="chk"><input v-model="useAI" type="checkbox" />{{ t('modals.inbox.useAI') }}</label>
              <!-- 批量同步至团队空间按钮 -->
              <button v-if="spaces.hasWritableTeam" type="button" class="ghost-btn" :disabled="busy" @click="openBatchTeamSync">
                <Users :size="14" />
                {{ t('modals.inbox.syncSelected', { count: selectedIds.length }) }}
              </button>
              <!-- 批量聚类归档为 FAQ 文档按钮 -->
              <button v-if="spaceId" type="button" class="primary" :disabled="busy" @click="clusterArchive">
                <FolderOutput :size="14" />
                {{ t('modals.inbox.archiveSelected', { count: selectedIds.length }) }}
              </button>
            </template>
          </div>

          <!-- 错误态提示 -->
          <p v-if="err" class="err">{{ err }}</p>
          <!-- 成功态提示 -->
          <p v-if="msg" class="ok">{{ msg }}</p>

          <!-- 收件箱条目列表区域 -->
          <div class="list">
            <!-- 无条目空态提示 -->
            <p v-if="!items.length" class="muted">{{ t('modals.inbox.empty') }}</p>
            <!-- 单条收件箱记录卡片 -->
            <article v-for="it in items" :key="it.id" class="item">
              <input type="checkbox" :checked="selectedIds.includes(it.id)" @change="toggleSelect(it.id)" />
              <!-- 条目正文、标签与时间戳 -->
              <div class="body">
                <p class="content">{{ it.content_md }}</p>
                <div class="meta">
                  <span v-for="t in it.tags" :key="t" class="tag">#{{ t }}</span>
                  <span class="time">{{ formatDateTime(it.created_at) }}</span>
                </div>
              </div>
              <!-- 单条同步至团队空间按钮 -->
              <button
                v-if="spaces.hasWritableTeam"
                type="button"
                class="icon"
                :title="t('modals.inbox.syncItemTitle')"
                :aria-label="t('modals.inbox.syncItemAria')"
                @click="openItemTeamSync(it)"
              >
                <Users :size="14" />
              </button>
              <!-- 删除单条记录按钮 -->
              <button type="button" class="icon danger" :aria-label="t('modals.inbox.deleteItemAria')" @click="removeItem(it.id)"><Trash2 :size="14" /></button>
            </article>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
  <!-- 团队同步子弹窗：支持单条或批量将收件箱条目同步至团队空间 -->
  <TeamSyncModal
    :open="syncOpen"
    :source-kind="syncKind"
    :source-id="syncSourceId"
    :source-ids="syncSourceIds"
    :default-title="syncDefaultTitle"
    default-doc-type="faq"
    @close="syncOpen = false"
    @synced="onInboxSynced"
    @open-doc="syncOpen = false; emit('archivedDoc', $event)"
  />
</template>

<style scoped>
/* 弹窗遮罩与居中容器 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: center; padding: 16px; }
/* 弹窗主体：最后一行列表区域弹性占满剩余高度并内部滚动 */
.modal { width: min(640px, 100%); max-height: 82vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; grid-template-rows: auto auto auto auto minmax(0, 1fr); gap: 10px; overflow: hidden; box-shadow: var(--shadow-lg); }
/* 通用水平对齐容器 */
header, .h-title, .capture-row, .toolbar, .meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
header { justify-content: space-between; }
/* 快速记录表单与通用输入控件 */
.capture { display: grid; gap: 8px; }
textarea, input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; }
.capture-row input, .toolbar input { flex: 1; min-width: 140px; }
/* 启用 AI 复选框标签 */
.chk { display: inline-flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
/* 条目滚动列表与单条卡片 */
.list { overflow: auto; display: grid; gap: 8px; align-content: start; }
.item { display: flex; gap: 10px; align-items: flex-start; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; }
.body { flex: 1; min-width: 0; display: grid; gap: 4px; }
.content { margin: 0; font-size: 13px; white-space: pre-wrap; word-break: break-word; }
/* 条目标签徽章与右对齐时间戳 */
.tag { font-size: 11px; color: var(--accent-primary); background: var(--bg-elevated); padding: 1px 6px; border-radius: 6px; }
.time { font-size: 11px; color: var(--text-muted); margin-left: auto; }
/* 图标按钮及危险删除态样式 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.icon.danger { color: var(--accent-danger); }
.icon.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
/* 主操作按钮与次级描边按钮 */
.primary { display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.ghost-btn { display: inline-flex; align-items: center; gap: 5px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 6px 10px; cursor: pointer; font-size: 12px; }
.ghost-btn:hover { background: var(--bg-elevated); }
.ghost-btn:disabled { opacity: 0.45; cursor: not-allowed; }
/* 快捷标签列表与激活态徽章 */
.quick-tags { display: flex; gap: 6px; flex-wrap: wrap; }
.qt-chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-muted); border-radius: 999px; padding: 2px 8px; font-size: 11px; cursor: pointer; }
.qt-chip.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
/* 空态、错误态与成功态提示文本 */
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
</style>