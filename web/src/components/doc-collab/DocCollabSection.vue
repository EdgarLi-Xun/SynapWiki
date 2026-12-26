<script setup lang="ts">
/**
 * @component DocCollabSection
 * @description 文档协作区块组件，负责展示与刷新当前文档的反向链接，并提供文档评论的列表展示、新增、编辑、解决、重开与删除能力。
 */
// 导入 Vue 响应式引用与监听器 API
import { ref, watch } from 'vue'
// 导入 vue-i18n 国际化组合式函数
import { useI18n } from 'vue-i18n'
// 导入协作操作与标题所需图标组件
import { CheckCircle2, Link2, MessageSquare, Pencil, RefreshCw, RotateCcw, Trash2 } from 'lucide-vue-next'
// 导入统一的日期时间格式化工具
import { formatDateTime } from '../../i18n'
// 导入接口请求函数与客户端异常类型
import { api, ApiClientError } from '../../lib/api'
// 导入统一确认弹窗工具
import { confirmDialog } from '../ui/dialog'

/** 反向链接条目数据结构 */
type Backlink = {
  /** 来源文档唯一标识 */
  source_doc_id: string
  /** 来源文档标题 */
  title: string
  /** 来源文档别名 slug */
  slug: string
  /** 引用处的锚点文本 */
  anchor_text: string
}

/** 文档评论条目数据结构 */
type Comment = {
  /** 评论唯一标识 */
  id: string
  /** 引用的正文片段，可为空 */
  quote_text: string | null
  /** 评论正文（Markdown 文本） */
  body_md: string
  /** 解决时间戳，未解决时为 null */
  resolved_at: string | null
  /** 评论创建时间戳 */
  created_at: string
}

/** 组件入参定义 */
const props = defineProps<{
  /** 当前展示协作信息的目标文档标识 */
  docId: string
}>()

/** 组件对外派发的事件定义 */
const emit = defineEmits<{
  /** 点击反向链接后请求父级打开对应来源文档 */
  openDoc: [docId: string]
}>()

// 获取国际化翻译函数
const { t } = useI18n()
// 反向链接列表状态
const backlinks = ref<Backlink[]>([])
// 文档评论列表状态
const comments = ref<Comment[]>([])
// 新建评论时的可选引用文本
const quote = ref('')
// 新建评论的正文输入内容
const body = ref('')
// 当前区块操作失败时的错误提示文本
const err = ref('')
// 正在编辑中的评论 ID，null 表示无编辑态
const editingCommentId = ref<string | null>(null)
// 行内编辑评论时的输入正文内容
const editBody = ref('')

/**
 * 并行加载当前文档的反向链接与评论列表
 */
async function load() {
  // 缺少文档标识时直接跳过请求
  if (!props.docId) return
  // 清空上一次的错误提示
  err.value = ''
  try {
    // 并行请求反向链接和评论列表以减少等待耗时
    const [bl, cm] = await Promise.all([
      api<Backlink[]>(`/api/v1/documents/${props.docId}/backlinks`),
      api<Comment[]>(`/api/v1/documents/${props.docId}/comments`),
    ])
    // 更新反向链接响应式列表
    backlinks.value = bl
    // 更新评论响应式列表
    comments.value = cm
  } catch (e) {
    // 优先透出后端业务错误，否则回退到通用加载失败文案
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.loadFailed')
  }
}

/**
 * 手动触发当前文档双链索引同步，并在完成后重新加载协作数据
 */
async function syncLinks() {
  try {
    // 调用双链同步接口重新解析文档内引用关系
    await api(`/api/v1/documents/${props.docId}/links/sync`, { method: 'POST' })
    // 同步完成后重新拉取最新的反向链接与评论
    await load()
  } catch (e) {
    // 记录同步失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.syncLinksFailed')
  }
}

/**
 * 提交新增文档评论，并在成功后清空表单与刷新列表
 */
async function submitComment() {
  // 正文为空白时阻止提交
  if (!body.value.trim()) return
  try {
    // 发送创建评论请求，携带去首尾空格的引用与正文
    await api(`/api/v1/documents/${props.docId}/comments`, {
      method: 'POST',
      body: JSON.stringify({ quote_text: quote.value.trim(), body_md: body.value.trim() }),
    })
    // 清空引用输入框
    quote.value = ''
    // 清空评论正文输入框
    body.value = ''
    // 重新加载评论列表以显示新增项
    await load()
  } catch (e) {
    // 记录发表评论失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.postCommentFailed')
  }
}

/**
 * 将指定评论标记为已解决并刷新列表
 * @param id 评论唯一标识
 */
async function resolve(id: string) {
  try {
    // 调用评论解决接口
    await api(`/api/v1/comments/${id}/resolve`, { method: 'POST' })
    // 重新加载协作列表以反映已解决状态
    await load()
  } catch (e) {
    // 记录标记已解决失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.resolveFailed')
  }
}

/**
 * 将已解决的评论重新打开为待处理状态并刷新列表
 * @param id 评论唯一标识
 */
async function reopen(id: string) {
  try {
    // 调用评论重开接口
    await api(`/api/v1/comments/${id}/reopen`, { method: 'POST' })
    // 重新加载协作列表以恢复待处理状态
    await load()
  } catch (e) {
    // 记录重开评论失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.reopenFailed')
  }
}

/**
 * 切换指定评论的行内编辑态并回填正文内容
 * @param c 目标评论对象
 */
function startEditComment(c: Comment) {
  // 再次点击当前编辑中的评论时关闭编辑态，否则切换到目标评论
  editingCommentId.value = editingCommentId.value === c.id ? null : c.id
  // 将目标评论当前正文填入编辑输入框
  editBody.value = c.body_md
}

/**
 * 保存对指定评论的正文修改并退出编辑态
 * @param id 评论唯一标识
 */
async function saveEditComment(id: string) {
  // 编辑内容为空白时忽略保存
  if (!editBody.value.trim()) return
  try {
    // 调用更新评论接口提交修改后的正文
    await api(`/api/v1/comments/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ body_md: editBody.value.trim() }),
    })
    // 保存成功后退出编辑态
    editingCommentId.value = null
    // 重新加载列表同步最新评论内容
    await load()
  } catch (e) {
    // 记录编辑失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.editCommentFailed')
  }
}

/**
 * 弹窗确认后删除指定评论并刷新列表
 * @param id 评论唯一标识
 */
async function removeComment(id: string) {
  // 弹出危险操作确认对话框等待用户确认
  const confirmed = await confirmDialog({
    title: t('workspace.collab.deleteConfirmTitle'),
    message: t('workspace.collab.deleteConfirmMessage'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消确认时终止删除流程
  if (!confirmed) return
  try {
    // 调用删除评论接口
    await api(`/api/v1/comments/${id}`, { method: 'DELETE' })
    // 删除成功后重新加载评论列表
    await load()
  } catch (e) {
    // 记录删除失败提示信息
    err.value = e instanceof ApiClientError ? e.message : t('workspace.collab.deleteCommentFailed')
  }
}

// 监听文档标识变化并立即触发首次数据加载
watch(() => props.docId, () => void load(), { immediate: true })
</script>

<template>
  <!-- 文档协作主容器：包含错误提示、反向链接卡片与评论卡片 -->
  <section class="collab-wrap">
    <!-- 接口异常错态提示 -->
    <p v-if="err" class="err">{{ err }}</p>
    <!-- 反向链接卡片区域 -->
    <div class="box">
      <!-- 卡片头部：标题与同步刷新按钮 -->
      <div class="head">
        <span class="title"><Link2 :size="14" />{{ t('workspace.collab.backlinksTitle') }}</span>
        <button type="button" class="mini" @click="syncLinks"><RefreshCw :size="12" />{{ t('workspace.collab.refreshLinks') }}</button>
      </div>
      <!-- 反向链接列表：有数据时渲染可点击芯片，无数据时渲染语法空态提示 -->
      <div v-if="backlinks.length" class="chips">
        <!-- 来源文档跳转按钮列表 -->
        <button v-for="b in backlinks" :key="b.source_doc_id" type="button" class="chip" @click="emit('openDoc', b.source_doc_id)">
          {{ b.title }}
        </button>
      </div>
      <i18n-t v-else keypath="workspace.collab.noBacklinks" tag="p" class="muted">
        <template #syntax><code>[[slug]]</code></template>
      </i18n-t>
    </div>

    <!-- 文档评论卡片区域 -->
    <div class="box">
      <!-- 评论区标题栏 -->
      <div class="head"><span class="title"><MessageSquare :size="14" />{{ t('workspace.collab.commentsTitle') }}</span></div>
      <!-- 评论条目列表 -->
      <div v-for="c in comments" :key="c.id" class="comment" :class="{ resolved: Boolean(c.resolved_at) }">
        <!-- 可选引用原文块 -->
        <blockquote v-if="c.quote_text">{{ c.quote_text }}</blockquote>
        <!-- 评论正文区域：编辑态显示行内保存表单，浏览态显示正文文本 -->
        <form v-if="editingCommentId === c.id" class="row" @submit.prevent="saveEditComment(c.id)">
          <input v-model="editBody" required />
          <!-- 行内编辑取消与保存按钮组 -->
          <button type="button" class="mini" @click="editingCommentId = null">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary">{{ t('common.actions.save') }}</button>
        </form>
        <p v-else>{{ c.body_md }}</p>
        <!-- 评论元信息栏：创建时间与操作按钮组 -->
        <div class="meta">
          <span>{{ formatDateTime(c.created_at) }}</span>
          <div class="row">
            <!-- 解决状态操作：已解决时展示状态与重开按钮，未解决时展示解决按钮 -->
            <template v-if="c.resolved_at">
              <!-- 已解决标签与重新打开按钮 -->
              <span class="done">{{ t('workspace.collab.resolved') }}</span>
              <button type="button" class="mini" @click="reopen(c.id)"><RotateCcw :size="12" />{{ t('workspace.collab.reopen') }}</button>
            </template>
            <button v-else type="button" class="mini" @click="resolve(c.id)"><CheckCircle2 :size="12" />{{ t('workspace.collab.resolve') }}</button>
            <!-- 编辑与删除评论图标按钮 -->
            <button type="button" class="mini" :title="t('common.actions.edit')" @click="startEditComment(c)"><Pencil :size="11" /></button>
            <button type="button" class="mini" :title="t('common.actions.delete')" @click="removeComment(c.id)"><Trash2 :size="11" /></button>
          </div>
        </div>
      </div>
      <!-- 新增评论提交表单 -->
      <form class="form" @submit.prevent="submitComment">
        <input v-model="quote" :placeholder="t('workspace.collab.quotePlaceholder')" />
        <div class="row">
          <input v-model="body" required :placeholder="t('workspace.collab.bodyPlaceholder')" />
          <button type="submit" class="primary">{{ t('workspace.collab.send') }}</button>
        </div>
      </form>
    </div>
  </section>
</template>

<style scoped>
/* 协作区块外层容器与顶部分隔线 */
.collab-wrap { margin-top: 24px; padding-top: 16px; border-top: 1px solid var(--border-subtle); display: grid; gap: 14px; }
/* 反向链接与评论卡片通用容器 */
.box { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
/* 卡片头部、标题、元信息、按钮行与芯片列表共用弹性换行布局 */
.head, .title, .meta, .row, .chips { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 卡片头部左右两端对齐与字重 */
.head { justify-content: space-between; font-size: 13px; font-weight: 600; }
/* 反向链接来源文档胶囊按钮 */
.chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--accent-primary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
/* 单条评论卡片样式 */
.comment { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; display: grid; gap: 4px; font-size: 13px; }
/* 已解决评论降透明度弱化展示 */
.comment.resolved { opacity: 0.6; }
/* 评论引用原文左侧强调竖条 */
.comment blockquote { margin: 0; padding-left: 8px; border-left: 2px solid var(--accent-primary); color: var(--text-muted); font-size: 12px; }
/* 评论正文保留换行符与空白 */
.comment p { margin: 0; white-space: pre-wrap; }
/* 评论时间与操作栏两端对齐样式 */
.meta { font-size: 11px; color: var(--text-muted); justify-content: space-between; }
/* 已解决状态强调色 */
.done { color: var(--accent-success); }
/* 新建评论表单纵向网格布局 */
.form { display: grid; gap: 6px; }
/* 行内输入框占满剩余宽度 */
.row input { flex: 1; }
/* 通用文本输入框样式 */
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 12px; }
/* 次级小型操作按钮 */
.mini { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 8px; font-size: 11px; cursor: pointer; }
/* 主提交按钮样式 */
.primary { border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 6px 12px; cursor: pointer; font-size: 12px; }
/* 空态与辅助提示文字 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
/* 错误提示文字 */
.err { color: #f87171; font-size: 12px; margin: 0; }
</style>