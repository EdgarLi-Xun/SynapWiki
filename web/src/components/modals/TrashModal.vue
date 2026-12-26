<script setup lang="ts">
/**
 * 空间回收站弹窗组件。
 * 用于展示当前空间下已软删除的文档与文件夹，支持恢复以及经二次确认后的彻底删除。
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Folder, FileText, RotateCcw, Trash2, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { formatDateTime } from '../../i18n'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

/** 回收站条目数据结构 */
type TrashItem = {
  /** 文档或文件夹 ID */
  id: string
  /** 所属空间 ID */
  space_id: string
  /** 父节点 ID，根节点为 null */
  parent_id: string | null
  /** 标题 */
  title: string
  /** 短路径标识 */
  slug: string
  /** 文档类型 */
  doc_type: string
  /** 是否为文件夹节点 */
  is_folder: boolean
  /** 软删除时间 ISO 字符串 */
  deleted_at: string
}

/** 组件入参定义 */
const props = defineProps<{
  /** 控制弹窗是否打开 */
  open: boolean
  /** 当前空间 ID */
  spaceId: string
}>()

/** 组件对外派发事件定义 */
const emit = defineEmits<{
  /** 请求关闭弹窗 */
  close: []
  /** 恢复条目后通知父级刷新文档树 */
  changed: []
}>()

// 国际化翻译函数
const { t } = useI18n()

// 回收站条目列表
const items = ref<TrashItem[]>([])
// 列表加载状态
const loading = ref(false)
// 错误提示文本
const err = ref('')
// 当前正在执行恢复或彻底删除的条目 ID（用于禁用对应行按钮）
const actingId = ref('')

// 注册 Esc 键关闭层级
useEscapeLayer(() => props.open, () => emit('close'))

/** 拉取当前空间的回收站列表 */
async function load() {
  // 弹窗关闭或缺少空间 ID 时跳过请求
  if (!props.open || !props.spaceId) return
  // 进入加载态并清空错误
  loading.value = true
  err.value = ''
  try {
    // 请求空间回收站接口
    items.value = await api<TrashItem[]>(`/api/v1/spaces/${props.spaceId}/trash`)
  } catch (e) {
    // 展示服务端错误或默认加载失败文案
    err.value = e instanceof ApiClientError ? e.message : t('modals.trash.errLoadFailed')
  } finally {
    // 结束加载态
    loading.value = false
  }
}

/**
 * 恢复指定回收站条目。
 * @param item 待恢复的文档或文件夹
 */
async function restoreItem(item: TrashItem) {
  // 标记当前行操作中并清除旧错误
  actingId.value = item.id
  err.value = ''
  try {
    // 调用恢复接口，通知父级变更并刷新回收站列表
    await api(`/api/v1/documents/${item.id}/restore`, { method: 'POST' })
    emit('changed')
    await load()
  } catch (e) {
    // 展示恢复失败提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.trash.errRestoreFailed')
  } finally {
    // 清理操作中标识
    actingId.value = ''
  }
}

/**
 * 经危险操作确认后彻底删除指定条目（不可逆）。
 * @param item 待彻底删除的文档或文件夹
 */
async function purgeItem(item: TrashItem) {
  // 弹出二次确认对话框
  const ok = await confirmDialog({
    title: t('modals.trash.purgeTitle'),
    message: t('modals.trash.purgeMessage', { title: item.title }),
    detail: t('modals.trash.purgeDetail'),
    confirmText: t('modals.trash.purgeConfirm'),
    tone: 'danger',
  })
  // 用户取消时退出
  if (!ok) return
  // 标记当前行操作中并清空错误
  actingId.value = item.id
  err.value = ''
  try {
    // 调用物理清除接口并刷新列表
    await api(`/api/v1/documents/${item.id}/purge`, { method: 'DELETE' })
    await load()
  } catch (e) {
    // 写入清除失败错误信息
    err.value = e instanceof ApiClientError ? e.message : t('modals.trash.errPurgeFailed')
  } finally {
    // 清除操作中标识
    actingId.value = ''
  }
}

// 监听弹窗显隐与空间 ID 变化，首次挂载即触发加载检查
watch(() => [props.open, props.spaceId] as const, () => void load(), { immediate: true })
</script>

<template>
  <!-- 回收站弹窗遮罩与对话框主体 -->
  <div v-if="open" class="mask" @click.self="emit('close')">
    <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.trash.ariaLabel')">
      <!-- 弹窗标题栏与关闭按钮 -->
      <div class="head">
        <div class="title-line">
          <Trash2 :size="16" />
          <strong>{{ t('modals.trash.title') }}</strong>
        </div>
        <button type="button" class="icon-btn" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
      </div>
      <!-- 错误提示信息 -->
      <p v-if="err" class="err">{{ err }}</p>
      <!-- 加载态、空态与已删除条目列表 -->
      <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
      <div v-else-if="!items.length" class="muted empty">{{ t('modals.trash.empty') }}</div>
      <div v-else class="list">
        <div v-for="item in items" :key="item.id" class="row">
          <!-- 条目类型图标、标题、删除时间与 slug 信息 -->
          <div class="info">
            <div class="title-line">
              <Folder v-if="item.is_folder" :size="14" />
              <FileText v-else :size="14" />
              <strong>{{ item.title }}</strong>
            </div>
            <span class="muted">{{ t('modals.trash.deletedAt', { time: formatDateTime(item.deleted_at) }) }} · {{ item.slug }}</span>
          </div>
          <!-- 条目操作按钮组：恢复与彻底删除 -->
          <div class="actions">
            <button type="button" class="btn" :disabled="actingId === item.id" @click="restoreItem(item)">
              <RotateCcw :size="13" />
              {{ t('common.actions.restore') }}
            </button>
            <button type="button" class="btn danger" :disabled="actingId === item.id" @click="purgeItem(item)">
              <Trash2 :size="13" />
              {{ t('modals.trash.purge') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 遮罩层与回收站弹窗容器 */
.mask { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.55); display: grid; place-items: center; z-index: 90; padding: 16px; }
.modal { width: min(620px, 100%); max-height: 82vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 18px; display: grid; gap: 12px; color: var(--text-primary); }
/* 标题行、条目行与操作区弹性布局 */
.head, .title-line, .row, .actions { display: flex; align-items: center; gap: 8px; }
.head, .row { justify-content: space-between; }
/* 回收站列表与单行卡片样式 */
.list { display: grid; gap: 8px; }
.row { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 10px; padding: 10px 12px; flex-wrap: wrap; }
.info { display: grid; gap: 3px; min-width: 0; }
/* 关闭图标按钮与恢复/彻底删除操作按钮 */
.icon-btn { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; display: inline-flex; padding: 4px; border-radius: 6px; }
.btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 7px; padding: 5px 10px; font-size: 12px; cursor: pointer; }
.btn.danger { color: #f87171; }
.btn:disabled { opacity: 0.5; cursor: not-allowed; }
/* 辅助信息、空态居中与错误提示 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.empty { padding: 20px 0; text-align: center; }
.err { color: #f87171; font-size: 12px; margin: 0; }
</style>
