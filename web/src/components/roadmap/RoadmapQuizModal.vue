<script setup lang="ts">
/**
 * 路线图节点随堂自测弹窗组件：
 * 展示 AI 流式生成的题目草稿与历史测验记录，支持安全渲染 Markdown、
 * 切换/删除历史版本、复制原文、重新生成/停止、最小化收起以及团队可见性与同步操作。
 */
// 引入 Vue 响应式计算属性与状态引用 API
import { computed, ref } from 'vue'
// 引入国际化钩子函数
import { useI18n } from 'vue-i18n'
// 引入弹窗界面所需的图标组件
import { Check, Copy, History, Lock, Minimize2, RotateCw, Sparkles, Square, Trash2, Users, X } from 'lucide-vue-next'
// 引入 Markdown 解析器
import { marked } from 'marked'
// 引入国际化日期时间格式化工具
import { formatDateTime } from '../../i18n'
// 引入 HTML 净化工具，防止 Markdown 渲染引入 XSS 风险
import { sanitizeHtml } from '../../lib/sanitize'
// 引入弹窗 Esc 键分层关闭控制器
import { useEscapeLayer } from '../ui/dialog'

/**
 * 单条随堂自测历史记录数据结构
 */
export type QuizRecordItem = {
  /** 测验记录唯一标识 */
  id: string
  /** 所属路线图标识 */
  roadmap_id: string
  /** 所属路线图节点标识 */
  node_id: string
  /** 创建者用户标识 */
  user_id: string
  /** 创建者显示名称（团队共享记录展示用） */
  author_name?: string
  /** 当前用户是否具备编辑或删除权限 */
  can_edit?: boolean
  /** 可见性范围：private 仅自己可见，roadmap 路线图团队可见 */
  visibility?: 'private' | 'roadmap'
  /** 测验正文 Markdown 原文 */
  content_md: string
  /** 生成该记录使用的模型名称 */
  model_name: string
  /** 输入提示词消耗的 token 数 */
  prompt_tokens: number
  /** 模型输出消耗的 token 数 */
  completion_tokens: number
  /** 记录创建时间字符串 */
  created_at: string
}

/**
 * 组件入参定义
 */
const props = defineProps<{
  /** 控制弹窗是否打开 */
  open: boolean
  /** 当前测验对应的路线图节点标题 */
  nodeTitle: string
  /** 当前节点的附加元信息（如阶段或分组描述） */
  nodeMeta: string
  /** 当前节点的历史测验记录列表 */
  records: QuizRecordItem[]
  /** 当前选中的记录 ID；为 'draft' 时表示正在查看流式草稿 */
  selectedId: string | null
  /** 流式生成中或尚未保存的草稿 Markdown 内容 */
  draftText: string
  /** 是否正在调用 AI 生成测验 */
  busy: boolean
  /** 是否正在加载历史记录列表 */
  loadingList: boolean
  /** 错误提示文案，为空表示无错误 */
  error: string
  /** 当前是否处于团队空间 */
  isTeamSpace?: boolean
  /** 是否允许将个人测验记录同步到团队空间 */
  canSyncToTeam?: boolean
}>()

/**
 * 组件对外派发的事件定义
 */
const emit = defineEmits<{
  /** 关闭弹窗 */
  close: []
  /** 收起/最小化弹窗回到原界面入口 */
  restore: []
  /** 切换选中的记录 ID 或 'draft' 草稿 */
  select: [id: string]
  /** 触发重新生成或立即生成自测题 */
  generate: []
  /** 中止当前正在进行的生成任务 */
  stop: []
  /** 删除指定 ID 的历史测验记录 */
  delete: [id: string]
  /** 切换指定记录的可见性（仅自己 / 团队可见） */
  toggleVisibility: [rec: QuizRecordItem]
  /** 将指定个人记录同步至团队空间 */
  syncToTeam: [rec: QuizRecordItem]
}>()

// 解构国际化翻译函数
const { t } = useI18n()
// 标记当前 Markdown 内容是否刚完成复制（用于切换按钮图标与文案）
const copied = ref(false)
// 保存重置复制提示状态的定时器句柄
let copyTimer: number | null = null

// 注册 Esc 键关闭层：仅在弹窗打开时响应 Esc 并触发关闭事件
useEscapeLayer(() => props.open, () => emit('close'))

/**
 * 当前选中的已落库历史记录；选中草稿或未选中时返回 null
 */
const activeRecord = computed(() =>
  // 排除空值与草稿标识后，在记录列表中查找匹配项
  props.selectedId && props.selectedId !== 'draft'
    ? props.records.find((r) => r.id === props.selectedId) ?? null
    : null,
)

/**
 * 当前阅读区应展示的 Markdown 原文
 */
const activeContent = computed(() => {
  // 选中草稿时优先返回流式草稿文本
  if (props.selectedId === 'draft') return props.draftText
  // 否则返回当前历史记录正文，为空时兜底为空字符串
  return activeRecord.value?.content_md ?? ''
})

/**
 * 将当前 Markdown 原文同步解析并净化为可安全渲染的 HTML
 */
const renderedHtml = computed(() => {
  // 去除首尾空白，避免仅含空白字符时触发解析
  const src = activeContent.value.trim()
  // 无有效正文时直接返回空串，让视图切换到等待态或空态
  if (!src) return ''
  // 启用换行转 <br> 与 GFM 语法，按同步模式解析 Markdown
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  // 仅在结果为字符串时执行 HTML 安全净化，否则返回空串
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

/**
 * 将原始时间字符串格式化为简洁的「月/日 时:分」24 小时制显示
 * @param raw 原始时间字符串
 * @returns 格式化后的日期时间文本
 */
function formatTime(raw: string): string {
  // 调用项目统一的本地化时间格式化函数
  return formatDateTime(raw, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

/**
 * 根据列表下标生成倒序版本号文案（最新一条带最新标记）
 * @param idx 记录在列表中的索引（假设列表按时间倒序排列）
 * @returns 国际化后的版本标签文本
 */
function versionLabel(idx: number): string {
  // 以总条数减去当前索引计算展示用版本号
  const num = props.records.length - idx
  // 首项使用最新版本文案，其余使用普通版本文案
  return idx === 0
    ? t('roadmap.quiz.versionLatest', { num })
    : t('roadmap.quiz.version', { num })
}

/**
 * 复制当前阅读区的 Markdown 原文到剪贴板，并在 1.5 秒后复位复制成功状态
 */
async function copyContent() {
  // 提取去空白后的待复制文本
  const text = activeContent.value.trim()
  // 文本为空时不执行剪贴板写入
  if (!text) return
  try {
    // 调用浏览器剪贴板 API 写入 Markdown 原文
    await navigator.clipboard.writeText(text)
    // 切换复制成功状态以反馈给用户
    copied.value = true
    // 若已有未触发的复位定时器，先清理避免状态闪烁
    if (copyTimer) window.clearTimeout(copyTimer)
    // 1.5 秒后自动还原按钮图标与文字
    copyTimer = window.setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    // 剪贴板权限受限或写入失败时保持未复制状态
    copied.value = false
  }
}
</script>

<template>
  <!-- 通过 Teleport 将随堂自测弹窗挂载到 body，避免受父容器层级或裁剪限制 -->
  <Teleport to="body">
    <!-- 弹窗遮罩层：点击遮罩空白处关闭弹窗 -->
    <div v-if="open" class="qz-mask" role="dialog" aria-modal="true" :aria-label="t('roadmap.quiz.dialogAria')" @click.self="emit('close')">
      <!-- 弹窗主容器 -->
      <section class="qz-dialog">
        <!-- 弹窗头部：展示功能标题、当前节点信息与顶部操作按钮组 -->
        <header class="qz-head">
          <!-- 左侧标题与目标节点信息区 -->
          <div class="qz-title-wrap">
            <h3>
              <Sparkles :size="15" class="qz-spark" />
              <span>{{ t('roadmap.quiz.title') }}</span>
            </h3>
            <!-- 当前自测节点名称与可选元信息 -->
            <div class="qz-target-row">
              <strong class="qz-target">{{ nodeTitle }}</strong>
              <span v-if="nodeMeta" class="qz-meta">{{ nodeMeta }}</span>
            </div>
          </div>
          <!-- 右侧顶部操作按钮组：生成/停止、收起与关闭 -->
          <div class="qz-head-actions">
            <!-- 生成中显示停止按钮，空闲时显示重新生成按钮 -->
            <button
              v-if="busy"
              type="button"
              class="qz-btn danger"
              :title="t('roadmap.quiz.stopTitle')"
              @click="emit('stop')"
            >
              <Square :size="12" />
              <span>{{ t('roadmap.quiz.stop') }}</span>
            </button>
            <button
              v-else
              type="button"
              class="qz-btn primary"
              :title="t('roadmap.quiz.regenerateTitle')"
              @click="emit('generate')"
            >
              <RotateCw :size="13" />
              <span>{{ t('roadmap.quiz.regenerate') }}</span>
            </button>
            <!-- 最小化/收起弹窗按钮 -->
            <button type="button" class="qz-btn" :title="t('roadmap.quiz.restoreTitle')" @click="emit('restore')">
              <Minimize2 :size="13" />
              <span>{{ t('roadmap.quiz.restore') }}</span>
            </button>
            <!-- 关闭弹窗图标按钮 -->
            <button type="button" class="qz-icon-btn" :aria-label="t('roadmap.quiz.closeModalAria')" @click="emit('close')">
              <X :size="16" />
            </button>
          </div>
        </header>

        <!-- 弹窗主体：左侧历史版本侧栏 + 右侧题目与解析阅读区 -->
        <div class="qz-body">
          <!-- 左侧历史记录侧栏 -->
          <aside class="qz-sidebar">
            <!-- 侧栏标题与历史记录总数 -->
            <div class="qz-side-head">
              <History :size="13" />
              <span>{{ t('roadmap.quiz.historyTitle', { count: records.length }) }}</span>
            </div>

            <!-- 历史记录滚动列表 -->
            <div class="qz-history-list">
              <!-- 流式草稿入口：生成中或当前选中且存在草稿内容时展示 -->
              <button
                v-if="busy || (selectedId === 'draft' && draftText)"
                type="button"
                class="qz-hist-item draft"
                :class="{ active: selectedId === 'draft' }"
                @click="emit('select', 'draft')"
              >
                <div class="qz-hist-top">
                  <strong>{{ busy ? t('roadmap.quiz.generating') : t('roadmap.quiz.unsavedDraft') }}</strong>
                  <span v-if="busy" class="qz-pill live">{{ t('roadmap.quiz.generatingPill') }}</span>
                </div>
                <span class="qz-hist-sub">{{ t('roadmap.quiz.draftHint') }}</span>
              </button>

              <!-- 列表加载中与空列表提示态 -->
              <p v-if="loadingList && !records.length" class="qz-hist-empty">{{ t('roadmap.quiz.loadingHistory') }}</p>
              <p v-else-if="!records.length && !busy" class="qz-hist-empty">{{ t('roadmap.quiz.emptyHistory') }}</p>

              <!-- 历史测验记录卡片列表（支持鼠标点击及回车/空格键盘选择） -->
              <div
                v-for="(rec, idx) in records"
                :key="rec.id"
                class="qz-hist-item"
                :class="{ active: selectedId === rec.id }"
                role="button"
                tabindex="0"
                @click="emit('select', rec.id)"
                @keydown.enter.prevent="emit('select', rec.id)"
                @keydown.space.prevent="emit('select', rec.id)"
              >
                <!-- 卡片首行：版本号与可编辑记录的快捷删除按钮 -->
                <div class="qz-hist-top">
                  <strong>{{ versionLabel(idx) }}</strong>
                  <button
                    v-if="rec.can_edit !== false"
                    type="button"
                    class="qz-del-btn"
                    :title="t('roadmap.quiz.deleteRecordTitle')"
                    :aria-label="t('roadmap.quiz.deleteRecordTitle')"
                    @click.stop="emit('delete', rec.id)"
                  >
                    <Trash2 :size="12" />
                  </button>
                </div>
                <!-- 卡片副行：创建时间以及作者名或团队共享标记 -->
                <span class="qz-hist-sub">
                  {{ formatTime(rec.created_at) }}
                  <template v-if="rec.author_name && rec.can_edit === false"> · {{ rec.author_name }}</template>
                  <template v-else-if="rec.visibility === 'roadmap'">{{ t('roadmap.quiz.teamSharedSuffix') }}</template>
                </span>
                <!-- 生成该版本所使用的模型名称 -->
                <span v-if="rec.model_name" class="qz-hist-model" :title="rec.model_name">{{ rec.model_name }}</span>
              </div>
            </div>
          </aside>

          <!-- 右侧题目与解析阅读主区域 -->
          <main class="qz-reader">
            <!-- 阅读区顶部工具栏：有选中记录或草稿内容时展示 -->
            <div v-if="activeRecord || activeContent" class="qz-reader-bar">
              <!-- 记录元信息：时间、模型、token 用量或生成中提示 -->
              <div class="qz-reader-meta">
                <template v-if="activeRecord">
                  <span>{{ formatTime(activeRecord.created_at) }}</span>
                  <span v-if="activeRecord.model_name" class="qz-dot">·</span>
                  <span v-if="activeRecord.model_name">{{ activeRecord.model_name }}</span>
                  <span v-if="activeRecord.completion_tokens" class="qz-dot">·</span>
                  <span v-if="activeRecord.completion_tokens">
                    Tokens: {{ activeRecord.prompt_tokens }} / {{ activeRecord.completion_tokens }}
                  </span>
                </template>
                <span v-else-if="busy">{{ t('roadmap.quiz.aiGeneratingMeta') }}</span>
              </div>
              <!-- 阅读区右侧操作按钮组：可见性切换、同步团队、复制与删除 -->
              <div class="qz-reader-actions">
                <!-- 团队空间且有编辑权限时允许切换可见范围 -->
                <button
                  v-if="activeRecord && isTeamSpace && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm"
                  :title="activeRecord.visibility === 'roadmap' ? t('roadmap.scope.switchToPrivateTitle') : t('roadmap.scope.switchToTeamTitle')"
                  @click="emit('toggleVisibility', activeRecord)"
                >
                  <!-- 根据当前可见性切换团队图标或私密锁图标 -->
                  <Users v-if="activeRecord.visibility === 'roadmap'" :size="12" />
                  <Lock v-else :size="12" />
                  <span>{{ activeRecord.visibility === 'roadmap' ? t('roadmap.scope.teamVisible') : t('roadmap.scope.onlySelf') }}</span>
                </button>
                <!-- 支持同步且有编辑权限时显示同步至团队按钮 -->
                <button
                  v-if="activeRecord && canSyncToTeam && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm"
                  :title="t('roadmap.quiz.syncToTeamTitle')"
                  @click="emit('syncToTeam', activeRecord)"
                >
                  <Users :size="12" />
                  <span>{{ t('roadmap.scope.syncToTeam') }}</span>
                </button>
                <!-- 复制 Markdown 原文按钮 -->
                <button v-if="activeContent" type="button" class="qz-btn sm" @click="copyContent">
                  <!-- 根据复制状态切换对勾图标或复制图标 -->
                  <Check v-if="copied" :size="12" />
                  <Copy v-else :size="12" />
                  <span>{{ copied ? t('common.actions.copied') : t('roadmap.quiz.copyMarkdown') }}</span>
                </button>
                <!-- 有编辑权限时显示删除当前记录按钮 -->
                <button
                  v-if="activeRecord && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm danger-outline"
                  @click="emit('delete', activeRecord.id)"
                >
                  <Trash2 :size="12" />
                  <span>{{ t('common.actions.delete') }}</span>
                </button>
              </div>
            </div>

            <!-- 错误提示条：存在错误信息时展示 -->
            <p v-if="error" class="qz-err">{{ error }}</p>

            <!-- 题目与解析正文区：优先渲染已净化的 Markdown，其次展示生成等待态或空态引导 -->
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-if="renderedHtml" class="qz-md" v-html="renderedHtml" />
            <div v-else-if="busy" class="qz-empty">
              <!-- AI 正在生成且尚无首段文本时的等待提示 -->
              <Sparkles :size="20" class="qz-spark" />
              <p>{{ t('roadmap.quiz.aiGeneratingWait') }}</p>
            </div>
            <div v-else-if="!error" class="qz-empty">
              <!-- 无记录、非生成中且无错误时的空态与立即生成入口 -->
              <History :size="22" />
              <p>{{ t('roadmap.quiz.emptyDetail') }}</p>
              <button type="button" class="qz-btn primary" @click="emit('generate')">
                <Sparkles :size="13" />
                <span>{{ t('roadmap.quiz.generateNow') }}</span>
              </button>
            </div>
          </main>
        </div>
      </section>
    </div>
  </Teleport>
</template>

<style scoped>
/* ===== 遮罩层与弹窗容器 ===== */

/* 全屏半透明毛玻璃遮罩，居中承载弹窗 */
.qz-mask {
  position: fixed;
  inset: 0;
  z-index: 130;
  display: grid;
  place-items: center;
  padding: 20px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}

/* 弹窗主体卡片，限制宽高并采用纵向弹性布局 */
.qz-dialog {
  width: min(1040px, 94vw);
  height: min(86vh, 880px);
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  box-shadow: var(--shadow-lg);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

/* ===== 弹窗头部标题与节点元信息 ===== */

/* 头部栏：左右分布标题信息与操作按钮组 */
.qz-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  flex-shrink: 0;
}

/* 标题与目标节点包装容器，允许文本在窄屏收缩 */
.qz-title-wrap {
  min-width: 0;
  display: grid;
  gap: 4px;
}

/* 弹窗主标题行 */
.qz-title-wrap h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

/* 主题色星光图标 */
.qz-spark {
  color: var(--accent-primary);
}

/* 节点名称与元信息换行容器 */
.qz-target-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

/* 目标节点高亮徽标 */
.qz-target {
  font-size: 13px;
  font-weight: 600;
  color: var(--accent-primary);
  padding: 2px 8px;
  border-radius: var(--radius-xs);
  background: var(--accent-soft);
}

/* 节点附加元信息次要文字 */
.qz-meta {
  font-size: 12px;
  color: var(--text-muted);
}

/* 头部右侧按钮组，不随标题换行压缩 */
.qz-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

/* ===== 通用按钮与图标按钮 ===== */

/* 基础按钮样式 */
.qz-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

/* 基础按钮悬停态 */
.qz-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-strong);
}

/* 主强调按钮（生成/重新生成） */
.qz-btn.primary {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
}

/* 主强调按钮悬停提亮 */
.qz-btn.primary:hover {
  filter: brightness(1.06);
}

/* 危险操作实底柔化按钮（停止生成） */
.qz-btn.danger {
  border-color: color-mix(in srgb, var(--accent-danger) 45%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 危险操作描边文字按钮（删除） */
.qz-btn.danger-outline {
  color: var(--accent-danger);
}

/* 危险描边按钮悬停强化警示背景与边框 */
.qz-btn.danger-outline:hover {
  border-color: color-mix(in srgb, var(--accent-danger) 45%, transparent);
  background: var(--accent-danger-soft);
}

/* 紧凑型小按钮（用于阅读区工具栏） */
.qz-btn.sm {
  height: 26px;
  padding: 0 9px;
  font-size: 11.5px;
}

/* 方形纯图标按钮（关闭弹窗） */
.qz-icon-btn {
  width: 30px;
  height: 30px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

/* 纯图标按钮悬停态 */
.qz-icon-btn:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

/* ===== 主体分栏布局与左侧历史侧栏 ===== */

/* 桌面端左右双栏布局：固定 240px 历史侧栏 + 自适应阅读区 */
.qz-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr);
}

/* 左侧历史记录侧栏容器 */
.qz-sidebar {
  border-right: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  display: flex;
  flex-direction: column;
  min-height: 0;
}

/* 侧栏顶部标题行 */
.qz-side-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 12px 14px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  border-bottom: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

/* 历史版本纵向滚动列表 */
.qz-history-list {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 10px;
  display: grid;
  align-content: start;
  gap: 6px;
}

/* 单条历史记录卡片 */
.qz-hist-item {
  width: 100%;
  text-align: left;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  border-radius: 9px;
  padding: 9px 10px;
  display: grid;
  gap: 3px;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

/* 历史记录卡片悬停态 */
.qz-hist-item:hover {
  border-color: var(--border-strong);
  background: var(--bg-elevated);
}

/* 当前选中记录的高亮边框与柔化底色 */
.qz-hist-item.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}

/* 未保存草稿条目采用虚线边框区分 */
.qz-hist-item.draft {
  border-style: dashed;
}

/* 卡片首行：版本号与操作元素两端对齐 */
.qz-hist-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 12.5px;
}

/* 版本号加粗字重 */
.qz-hist-top strong {
  font-weight: 600;
}

/* 卡片副行：时间、作者或共享状态 */
.qz-hist-sub {
  font-size: 11.5px;
  color: var(--text-muted);
}

/* 模型名称单行截断显示 */
.qz-hist-model {
  font-size: 11px;
  color: var(--text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 实时生成中状态胶囊徽标 */
.qz-pill.live {
  font-size: 10.5px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent-primary);
}

/* 卡片内快捷删除小图标按钮 */
.qz-del-btn {
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

/* 快捷删除按钮悬停危险反馈 */
.qz-del-btn:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 历史列表加载中或空提示文字 */
.qz-hist-empty {
  margin: 12px 4px;
  font-size: 12px;
  color: var(--text-muted);
  text-align: center;
}

/* ===== 右侧阅读区、工具栏与状态提示 ===== */

/* 可独立滚动的测验阅读容器 */
.qz-reader {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 18px 24px 26px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

/* 阅读区顶部元信息与操作工具栏 */
.qz-reader-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--border-subtle);
}

/* 阅读区元信息行（时间、模型、token） */
.qz-reader-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}

/* 元信息项之间的淡化分隔圆点 */
.qz-dot {
  opacity: 0.6;
}

/* 阅读区右侧操作按钮组 */
.qz-reader-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

/* 错误提示横幅 */
.qz-err {
  margin: 0;
  padding: 10px 12px;
  border-radius: 9px;
  font-size: 13px;
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 30%, transparent);
}

/* 生成等待态与空态居中容器 */
.qz-empty {
  flex: 1;
  min-height: 220px;
  display: grid;
  place-items: center;
  align-content: center;
  gap: 10px;
  color: var(--text-muted);
  font-size: 13px;
  text-align: center;
}

/* 去除空态段落默认外边距 */
.qz-empty p {
  margin: 0;
}

/* ===== Markdown 题目与解析排版样式 ===== */

/* Markdown 正文基础字号、行高与长词换行 */
.qz-md {
  font-size: 14.5px;
  line-height: 1.75;
  color: var(--text-primary);
  word-break: break-word;
}

/* 各级标题通用间距与加粗样式 */
.qz-md :deep(h1),
.qz-md :deep(h2),
.qz-md :deep(h3),
.qz-md :deep(h4) {
  margin: 18px 0 8px;
  line-height: 1.4;
  color: var(--text-primary);
  font-weight: 700;
}

/* 标题字号层级与二级标题底部分隔线 */
.qz-md :deep(h1) { font-size: 19px; }
.qz-md :deep(h2) { font-size: 16.5px; padding-bottom: 4px; border-bottom: 1px solid var(--border-subtle); }
.qz-md :deep(h3) { font-size: 15px; }
.qz-md :deep(h4) { font-size: 14px; }
/* 首元素去掉顶部外边距以贴合容器顶缘 */
.qz-md :deep(*:first-child) { margin-top: 0; }

/* 正文段落间距 */
.qz-md :deep(p) {
  margin: 0 0 10px;
}

/* 无序与有序列表缩进与间距 */
.qz-md :deep(ul),
.qz-md :deep(ol) {
  margin: 6px 0 12px;
  padding-left: 22px;
}

/* 列表项底部间距 */
.qz-md :deep(li) {
  margin-bottom: 5px;
}

/* 引用块左侧主题色竖条与柔和背景 */
.qz-md :deep(blockquote) {
  margin: 10px 0;
  padding: 8px 14px;
  border-left: 3px solid var(--accent-primary);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  border-radius: 0 8px 8px 0;
}

/* 行内代码胶囊样式 */
.qz-md :deep(code) {
  font-family: var(--font-mono);
  font-size: 13px;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--bg-elevated);
  color: var(--text-primary);
}

/* 多行代码块容器，支持横向滚动 */
.qz-md :deep(pre) {
  margin: 10px 0 14px;
  padding: 12px 14px;
  border-radius: 10px;
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  overflow: auto;
}

/* 重置代码块内部 code 的背景与内边距 */
.qz-md :deep(pre code) {
  padding: 0;
  background: transparent;
  font-size: 12.5px;
  line-height: 1.6;
}

/* 可折叠答案/解析卡片容器 */
.qz-md :deep(details) {
  margin: 12px 0;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-canvas);
  padding: 10px 14px;
}

/* 折叠摘要标题交互样式 */
.qz-md :deep(summary) {
  cursor: pointer;
  font-weight: 600;
  color: var(--accent-primary);
  user-select: none;
}

/* 折叠展开时在摘要下方增加分隔线 */
.qz-md :deep(details[open] summary) {
  margin-bottom: 10px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border-subtle);
}

/* 表格基础宽度与边框折叠 */
.qz-md :deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 10px 0 14px;
  font-size: 13.5px;
}

/* 表头与单元格边框、内边距与左对齐 */
.qz-md :deep(th),
.qz-md :deep(td) {
  border: 1px solid var(--border-subtle);
  padding: 6px 10px;
  text-align: left;
}

/* 表头底色与加粗 */
.qz-md :deep(th) {
  background: var(--bg-canvas);
  font-weight: 600;
}

/* 水平分隔线 */
.qz-md :deep(hr) {
  border: 0;
  border-top: 1px solid var(--border-subtle);
  margin: 14px 0;
}

/* ===== 窄屏与移动端响应式布局 ===== */

@media (max-width: 760px) {
  /* 缩小遮罩四周留白 */
  .qz-mask {
    padding: 8px;
  }
  /* 移动端弹窗近乎铺满视口 */
  .qz-dialog {
    width: 100%;
    height: 92vh;
  }
  /* 头部标题与按钮改为上下堆叠 */
  .qz-head {
    flex-direction: column;
  }
  /* 按钮组占满整行并允许自动换行 */
  .qz-head-actions {
    width: 100%;
    justify-content: flex-end;
    flex-wrap: wrap;
  }
  /* 主体改为上下单列布局 */
  .qz-body {
    grid-template-columns: 1fr;
    grid-template-rows: auto minmax(0, 1fr);
  }
  /* 历史侧栏转为顶部横向条并限制最大高度 */
  .qz-sidebar {
    border-right: 0;
    border-bottom: 1px solid var(--border-subtle);
    max-height: 150px;
  }
  /* 历史记录列表改为横向滚动 */
  .qz-history-list {
    display: flex;
    overflow-x: auto;
    overflow-y: hidden;
  }
  /* 保持横向卡片最小可读宽度且不被压缩 */
  .qz-hist-item {
    min-width: 160px;
    flex-shrink: 0;
  }
  /* 收紧移动端阅读区内边距 */
  .qz-reader {
    padding: 14px 16px 20px;
  }
}
</style>
