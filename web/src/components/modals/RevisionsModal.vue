<script setup lang="ts">
/**
 * 文档历史版本弹窗组件。
 * 支持查看文档版本列表、手动保存版本快照、对比指定版本行级差异以及二次确认后回滚版本。
 */
// Vue 响应式引用与侦听器工具。
import { ref, watch } from 'vue'
// 国际化文案钩子。
import { useI18n } from 'vue-i18n'
// 历史版本弹窗图标组件。
import { History, RotateCcw, Save, X } from 'lucide-vue-next'
// 统一 API 请求封装与错误类。
import { api, ApiClientError } from '../../lib/api'
// 本地化日期时间格式化函数。
import { formatDateTime } from '../../i18n'
// 确认对话框与 Esc 键层级管理钩子。
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

/**
 * 文档历史版本条目数据结构。
 */
type Revision = {
  /** 版本记录唯一标识。 */
  id: string
  /** 递增的版本编号。 */
  version_no: number
  /** 保存快照时的文档标题。 */
  title: string
  /** 版本变更说明备注，未填写时为 null。 */
  change_note: string | null
  /** 快照创建时间（ISO 字符串）。 */
  created_at: string
}

/**
 * 差异对比单行数据结构。
 * - type: same（未变化）、add（新增行）、del（删除行）。
 * - text: 对应的文本行内容。
 */
type DiffLine = { type: 'same' | 'add' | 'del'; text: string }

/**
 * 组件入参定义。
 * - open: 控制弹窗显隐状态。
 * - docId: 目标文档 ID；未传入时不发起版本接口请求。
 */
const props = defineProps<{ open: boolean; docId?: string }>()
/**
 * 组件事件定义。
 * - close: 请求关闭弹窗。
 * - rolledBack: 回滚成功后通知父级刷新当前文档内容。
 */
const emit = defineEmits<{ close: []; rolledBack: [] }>()
// 解构国际化翻译函数。
const { t } = useI18n()

// 当前文档的历史版本列表。
const revs = ref<Revision[]>([])
// 当前正在查看差异的版本 ID。
const activeRevId = ref('')
// 当前选中版本的行级差异结果。
const diffLines = ref<DiffLine[]>([])
// 新建快照时填写的备注内容。
const note = ref('')
// 接口调用失败时的错误提示文本。
const err = ref('')

/**
 * 加载当前文档的历史版本列表。
 */
async function load() {
  // 缺少文档 ID 时直接跳过请求。
  if (!props.docId) return
  // 清空旧错误提示。
  err.value = ''
  try {
    // 请求历史版本列表并更新状态。
    revs.value = await api<Revision[]>(`/api/v1/documents/${props.docId}/revisions`)
  } catch (e) {
    // 优先展示业务错误信息，否则回退通用加载失败文案。
    err.value = e instanceof ApiClientError ? e.message : t('modals.revisions.errLoadFailed')
  }
}

/**
 * 为当前文档手动创建一条新的版本快照。
 */
async function saveSnapshot() {
  // 缺少文档 ID 时直接返回。
  if (!props.docId) return
  // 清空旧错误提示。
  err.value = ''
  try {
    // 提交去除首尾空格后的快照备注创建新版本。
    await api(`/api/v1/documents/${props.docId}/revisions`, {
      method: 'POST',
      body: JSON.stringify({ note: note.value.trim() }),
    })
    // 保存成功后清空备注输入框。
    note.value = ''
    // 重新加载版本列表以展示新建快照。
    await load()
  } catch (e) {
    // 捕获保存异常并更新错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.revisions.errSaveFailed')
  }
}

/**
 * 查询并展示指定历史版本的行级差异。
 * @param revId 目标版本记录 ID。
 */
async function viewDiff(revId: string) {
  // 缺少文档 ID 时直接返回。
  if (!props.docId) return
  // 高亮当前查看差异的版本卡片。
  activeRevId.value = revId
  try {
    // 调用差异接口并保存结果行数组。
    diffLines.value = await api<DiffLine[]>(`/api/v1/documents/${props.docId}/revisions/${revId}/diff`)
  } catch (e) {
    // 捕获差异查询异常并展示错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.revisions.errDiffFailed')
  }
}

/**
 * 经用户二次确认后将文档回滚到指定历史版本。
 * @param revId 目标回滚版本 ID。
 */
async function rollback(revId: string) {
  // 缺少文档 ID 时直接返回。
  if (!props.docId) return
  // 在当前列表中查找目标版本以拼接更明确的确认文案。
  const target = revs.value.find((r) => r.id === revId)
  // 弹出警告样式确认对话框，避免误操作覆盖当前内容。
  const confirmed = await confirmDialog({
    title: t('modals.revisions.rollbackTitle'),
    message: target
      ? t('modals.revisions.rollbackMessageTarget', { version: target.version_no, title: target.title })
      : t('modals.revisions.rollbackMessageGeneric'),
    detail: t('modals.revisions.rollbackDetail'),
    confirmText: t('modals.revisions.rollbackConfirm'),
    tone: 'warning',
  })
  // 用户取消确认时终止回滚。
  if (!confirmed) return
  try {
    // 调用回滚接口恢复文档至目标版本。
    await api(`/api/v1/documents/${props.docId}/revisions/${revId}/rollback`, { method: 'POST' })
    // 通知父组件重新加载文档内容。
    emit('rolledBack')
    // 回滚完成后关闭历史版本弹窗。
    emit('close')
  } catch (e) {
    // 捕获回滚异常并展示错误提示。
    err.value = e instanceof ApiClientError ? e.message : t('modals.revisions.errRollbackFailed')
  }
}

// 注册 Esc 键关闭弹窗监听，层级 105 与遮罩 z-index 一致。
useEscapeLayer(() => props.open, () => emit('close'), 105)
// 侦听弹窗打开状态：每次打开时清空差异视图与选中项并重新拉取版本列表。
watch(() => props.open, (v) => { if (v) { diffLines.value = []; activeRevId.value = ''; void load() } })
</script>

<template>
  <!-- 将历史版本弹窗挂载到 body 下 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <!-- 历史版本弹窗主体对话框 -->
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.revisions.title')">
          <!-- 弹窗头部：图标、标题与关闭按钮 -->
          <header>
            <div class="h-title"><History :size="17" /><strong>{{ t('modals.revisions.title') }}</strong></div>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>
          <!-- 保存新快照工具栏：备注输入与保存按钮 -->
          <div class="row">
            <input v-model="note" :placeholder="t('modals.revisions.notePlaceholder')" />
            <button type="button" class="primary" @click="saveSnapshot"><Save :size="13" />{{ t('modals.revisions.saveSnapshot') }}</button>
          </div>
          <!-- 错误态提示 -->
          <p v-if="err" class="err">{{ err }}</p>
          <!-- 双栏主体：左侧版本列表，右侧差异对比面板 -->
          <div class="split">
            <!-- 历史版本列表区 -->
            <div class="list">
              <!-- 无版本记录空态提示 -->
              <p v-if="!revs.length" class="muted">{{ t('modals.revisions.empty') }}</p>
              <!-- 单条历史版本卡片 -->
              <article v-for="r in revs" :key="r.id" class="rev" :class="{ active: r.id === activeRevId }">
                <div>
                  <strong>v{{ r.version_no }} · {{ r.title }}</strong>
                  <div class="muted">{{ formatDateTime(r.created_at) }} {{ r.change_note || '' }}</div>
                </div>
                <!-- 版本操作按钮组：查看差异与回滚 -->
                <div class="btns">
                  <button type="button" class="mini" @click="viewDiff(r.id)">{{ t('modals.revisions.diff') }}</button>
                  <button type="button" class="mini" @click="rollback(r.id)"><RotateCcw :size="12" />{{ t('modals.revisions.rollback') }}</button>
                </div>
              </article>
            </div>
            <!-- 右侧差异面板：有差异行时显示逐行对比，否则显示空态引导文案 -->
            <pre v-if="diffLines.length" class="diff"><div v-for="(l, i) in diffLines" :key="i" :class="l.type">{{ l.type === 'add' ? '+ ' : l.type === 'del' ? '- ' : '  ' }}{{ l.text }}</div></pre>
            <div v-else class="diff empty muted">{{ t('modals.revisions.diffEmptyHint') }}</div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 弹窗遮罩与居中容器 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 105; display: grid; place-items: center; padding: 16px; }
/* 弹窗主体：双栏区域弹性占满剩余高度 */
.modal { width: min(860px, 100%); max-height: 84vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; grid-template-rows: auto auto auto minmax(0, 1fr); gap: 10px; overflow: hidden; box-shadow: var(--shadow-lg); }
/* 通用水平对齐容器 */
header, .h-title, .row, .btns { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
/* 快照备注输入框 */
.row input { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
/* 左右分栏布局：固定版本列表宽度，差异面板自适应 */
.split { display: grid; grid-template-columns: 280px minmax(0, 1fr); gap: 12px; min-height: 0; }
/* 左侧版本滚动列表与卡片高亮态 */
.list { overflow: auto; display: grid; gap: 6px; align-content: start; }
.rev { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; display: grid; gap: 6px; font-size: 12px; }
.rev.active { border-color: var(--accent-primary); }
/* 右侧差异对比面板与新增/删除行着色 */
.diff { margin: 0; overflow: auto; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; font-size: 12px; line-height: 1.5; }
.diff.empty { display: grid; place-items: center; }
.diff .add { background: var(--accent-success-soft); color: var(--accent-success); }
.diff .del { background: var(--accent-danger-soft); color: var(--accent-danger); }
/* 图标按钮及悬停态 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 保存快照主按钮与版本卡片小按钮 */
.primary, .mini { display: inline-flex; align-items: center; gap: 4px; border-radius: 7px; cursor: pointer; font-size: 12px; padding: 5px 10px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.mini { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); }
.mini:hover { background: var(--bg-elevated); }
/* 辅助说明文本与错误提示文本 */
.muted { color: var(--text-muted); font-size: 11px; margin: 0; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
/* 窄屏断点：改为单列堆叠布局 */
@media (max-width: 720px) { .split { grid-template-columns: 1fr; } }
</style>