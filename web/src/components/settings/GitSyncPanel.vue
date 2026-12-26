<script setup lang="ts">
/**
 * Git 同步设置面板组件
 * 负责按知识空间管理 Git 仓库同步配置（增删改查、手动触发同步与展示一次性 Webhook 密钥）。
 */
// 引入 Vue 响应式计算、生命周期、引用与侦听器工具
import { computed, onMounted, ref, watch } from 'vue'
// 引入国际化文案方法
import { useI18n } from 'vue-i18n'
// 引入操作与状态图标
import { Copy, GitBranch, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-vue-next'
// 引入统一 API 请求封装与错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入本地化日期时间格式化工具
import { formatDateTime } from '../../i18n'
// 引入知识空间状态仓库
import { useSpaceStore } from '../../stores/space'
// 引入全局确认弹窗方法
import { confirmDialog } from '../ui/dialog'

/**
 * Git 同步仓库配置条目类型
 */
type GitSyncRepo = {
  /** 同步配置唯一标识 */
  id: string
  /** 所属知识空间标识 */
  space_id: string
  /** Git 托管服务商类型 */
  provider: 'github' | 'gitlab' | 'gitea'
  /** Git 仓库地址 */
  repo_url: string
  /** 同步目标分支名 */
  branch: string
  /** 文档目录相对子路径 */
  docs_subpath: string
  /** 同步模式 */
  sync_mode: string
  /** 当前同步状态 */
  sync_status: string
  /** 最近一次同步完成时间，未同步时为 null */
  last_synced_at: string | null
}

/**
 * 新建 Git 同步仓库后的响应类型（含一次性 Webhook 信息）
 */
type CreatedGitSync = GitSyncRepo & {
  /** 一次性返回给用户配置的 Webhook 签名密钥 */
  webhook_secret: string
  /** 后端返回的 Webhook 相对回调路径 */
  webhook_url: string
}

// 解构国际化翻译函数
const { t } = useI18n()
// 获取知识空间 Pinia store 实例
const spaces = useSpaceStore()
// 当前选中管理的目标空间 ID
const targetSpaceId = ref('')
// 当前空间下的 Git 同步仓库列表
const items = ref<GitSyncRepo[]>([])
// 列表加载中状态标记
const loading = ref(false)
// 新增或编辑保存中状态标记
const saving = ref(false)
// 新增仓库表单展开状态标记
const formOpen = ref(false)
// 错误提示文本
const err = ref('')
// 成功或操作提示文本
const notice = ref('')

// 新增表单：Git 托管服务商
const provider = ref<'github' | 'gitlab' | 'gitea'>('github')
// 新增表单：仓库地址
const repoURL = ref('')
// 新增表单：目标分支，默认 main
const branch = ref('main')
// 新增表单：文档子路径，默认根目录
const docsSubpath = ref('/')
// 新增表单：可选访问令牌
const authToken = ref('')
// 新建仓库后暂存的一次性 Webhook URL 与密钥
const createdInfo = ref<{ webhook_url: string; webhook_secret: string } | null>(null)
// 当前处于行内编辑态的仓库 ID，未编辑时为 null
const editingRepoId = ref<string | null>(null)
// 行内编辑表单：分支名称
const editBranch = ref('')
// 行内编辑表单：文档子路径
const editSubpath = ref('')
// 行内编辑表单：新访问令牌（留空表示不修改）
const editAuthToken = ref('')
// 当前正在手动同步的仓库 ID，未同步时为 null
const syncingRepoId = ref<string | null>(null)

// 合并个人空间与团队空间列表供下拉选择
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

/**
 * 将同步状态枚举值映射为国际化显示文本
 * @param status 后端返回的同步状态字符串
 * @return 本地化状态文案，未知状态原样返回
 */
function syncStatusLabel(status: string): string {
  // 对已定义的四种标准状态执行翻译
  if (status === 'idle' || status === 'running' || status === 'ok' || status === 'failed') {
    return t(`settings.gitsync.statuses.${status}`)
  }
  // 兜底返回原始状态值
  return status
}

/**
 * 拉取当前选中空间下的 Git 同步仓库列表
 */
async function load() {
  // 未选中空间时直接清空列表并返回
  if (!targetSpaceId.value) {
    items.value = []
    return
  }
  // 进入加载状态并重置错误提示
  loading.value = true
  err.value = ''
  try {
    // 请求当前空间的仓库配置列表
    items.value = await api<GitSyncRepo[]>(`/api/v1/spaces/${targetSpaceId.value}/git-sync`)
  } catch (e) {
    // 优先展示后端业务错误消息，否则回退到通用失败文案
    err.value = e instanceof ApiClientError ? e.message : t('settings.gitsync.notices.loadFailed')
  } finally {
    // 无论成功或失败均结束加载态
    loading.value = false
  }
}

/**
 * 提交表单以新增 Git 同步仓库配置
 */
async function createRepo() {
  // 缺少目标空间或仓库地址时直接中止提交
  if (!targetSpaceId.value || !repoURL.value.trim()) return
  // 标记保存中并清理历史提示与一次性密钥信息
  saving.value = true
  err.value = ''
  notice.value = ''
  createdInfo.value = null
  try {
    // 发送创建请求，分支与子路径为空时使用默认值
    const res = await api<CreatedGitSync>(`/api/v1/spaces/${targetSpaceId.value}/git-sync`, {
      method: 'POST',
      body: JSON.stringify({
        provider: provider.value,
        repo_url: repoURL.value.trim(),
        branch: branch.value.trim() || 'main',
        docs_subpath: docsSubpath.value.trim() || '/',
        auth_token: authToken.value.trim(),
      }),
    })
    // 拼接完整 Webhook 地址并保存一次性密钥供界面复制
    createdInfo.value = {
      webhook_url: `${window.location.origin}${res.webhook_url}`,
      webhook_secret: res.webhook_secret,
    }
    // 重置新增表单各字段并收起表单
    repoURL.value = ''
    branch.value = 'main'
    docsSubpath.value = '/'
    authToken.value = ''
    formOpen.value = false
    // 展示创建成功提示并刷新列表
    notice.value = t('settings.gitsync.notices.created')
    await load()
  } catch (e) {
    // 展示创建失败错误消息
    err.value = e instanceof ApiClientError ? e.message : t('settings.gitsync.notices.createFailed')
  } finally {
    // 释放保存中状态
    saving.value = false
  }
}

/**
 * 弹窗确认后删除指定 Git 同步仓库配置
 * @param repo 待删除的仓库配置条目
 */
async function removeRepo(repo: GitSyncRepo) {
  // 打开危险操作确认弹窗等待用户确认
  const confirmed = await confirmDialog({
    title: t('settings.gitsync.notices.deleteTitle'),
    message: t('settings.gitsync.notices.deleteMsg', { url: repo.repo_url }),
    detail: t('settings.gitsync.notices.deleteDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消删除则直接退出
  if (!confirmed) return
  // 清空旧错误提示
  err.value = ''
  try {
    // 调用后端删除接口
    await api(`/api/v1/git-sync/${repo.id}`, { method: 'DELETE' })
    // 提示删除成功并重新加载列表
    notice.value = t('settings.gitsync.notices.deleted')
    await load()
  } catch (e) {
    // 展示删除失败错误消息
    err.value = e instanceof ApiClientError ? e.message : t('settings.gitsync.notices.deleteFailed')
  }
}

/**
 * 切换指定仓库的行内编辑状态并回填当前字段值
 * @param repo 目标仓库配置条目
 */
function startEdit(repo: GitSyncRepo) {
  // 若再次点击当前正在编辑的仓库则收起，否则切换到该仓库
  editingRepoId.value = editingRepoId.value === repo.id ? null : repo.id
  // 回填当前分支
  editBranch.value = repo.branch
  // 回填当前文档子路径
  editSubpath.value = repo.docs_subpath
  // 重置令牌输入框，避免回显或误覆盖旧令牌
  editAuthToken.value = ''
}

/**
 * 保存指定仓库的行内编辑修改
 * @param repo 正在编辑的仓库配置条目
 */
async function saveEdit(repo: GitSyncRepo) {
  // 标记保存中并清空提示
  saving.value = true
  err.value = ''
  notice.value = ''
  try {
    // 构造基础更新载荷，空值回退到默认分支与根路径
    const payload: Record<string, string> = {
      branch: editBranch.value.trim() || 'main',
      docs_subpath: editSubpath.value.trim() || '/',
    }
    // 仅当用户填写了新令牌时才附带 auth_token 字段
    if (editAuthToken.value.trim()) {
      payload.auth_token = editAuthToken.value.trim()
    }
    // 发送局部更新请求
    await api(`/api/v1/git-sync/${repo.id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    // 关闭编辑态、提示成功并刷新列表
    editingRepoId.value = null
    notice.value = t('settings.gitsync.notices.updated')
    await load()
  } catch (e) {
    // 展示更新失败错误消息
    err.value = e instanceof ApiClientError ? e.message : t('settings.gitsync.notices.updateFailed')
  } finally {
    // 释放保存中状态
    saving.value = false
  }
}

/**
 * 手动触发指定仓库立即执行一次文档同步
 * @param repo 目标仓库配置条目
 */
async function syncNow(repo: GitSyncRepo) {
  // 记录当前同步中的仓库并清空提示
  syncingRepoId.value = repo.id
  err.value = ''
  notice.value = ''
  try {
    // 调用同步接口并接收同步文件数量
    const res = await api<{ synced_count: number }>(`/api/v1/git-sync/${repo.id}/sync`, { method: 'POST' })
    // 展示本次同步结果提示并刷新列表状态
    notice.value = t('settings.gitsync.notices.synced', { count: res.synced_count })
    await load()
  } catch (e) {
    // 展示同步失败错误消息
    err.value = e instanceof ApiClientError ? e.message : t('settings.gitsync.notices.syncFailed')
  } finally {
    // 解除当前仓库的同步中状态
    syncingRepoId.value = null
  }
}

/**
 * 将文本复制到系统剪贴板并提示用户
 * @param text 待复制的字符串
 */
function copy(text: string) {
  // 浏览器支持 clipboard API 时写入文本并在成功后更新提示
  void navigator.clipboard?.writeText(text).then(() => {
    notice.value = t('settings.common.copiedClipboard')
  })
}

// 切换目标空间时清空上次新建的一次性密钥提示并重新加载列表
watch(targetSpaceId, () => {
  createdInfo.value = null
  void load()
})

// 组件挂载后加载空间列表，并默认选中当前空间或首个可用空间
onMounted(async () => {
  await spaces.load()
  targetSpaceId.value = spaces.currentId || allSpaces.value[0]?.id || ''
})
</script>

<template>
  <!-- Git 同步面板主容器 -->
  <div class="panel">
    <!-- 顶部标题与新增按钮区域 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.gitsync.title') }}</h1>
        <p class="muted">{{ t('settings.gitsync.subtitle') }}</p>
      </div>
      <!-- 切换新增仓库配置表单展开态 -->
      <button type="button" class="primary" :disabled="!targetSpaceId" @click="formOpen = !formOpen">
        <Plus :size="15" />
        {{ t('settings.gitsync.addRepoBtn') }}
      </button>
    </div>

    <!-- 目标空间筛选工具栏 -->
    <div class="toolbar">
      <label class="space-sel">
        {{ t('settings.gitsync.targetSpaceLabel') }}
        <select v-model="targetSpaceId">
          <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">
            {{ sp.name }} ({{ sp.space_type === 'personal' ? t('settings.spaceTypes.personal') : t('settings.spaceTypes.team') }})
          </option>
        </select>
      </label>
    </div>

    <!-- 错误提示条 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 成功与状态通知条 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 新建仓库后展示的一次性 Webhook URL 与密钥提示区 -->
    <section v-if="createdInfo" class="secret-box">
      <strong>{{ t('settings.gitsync.secretBannerTitle') }}</strong>
      <!-- Webhook 回调地址行 -->
      <div class="secret-line">
        <span class="lbl">URL</span>
        <code>{{ createdInfo.webhook_url }}</code>
        <button type="button" class="ghost" @click="copy(createdInfo.webhook_url)"><Copy :size="13" />{{ t('common.actions.copy') }}</button>
      </div>
      <!-- Webhook 签名密钥行 -->
      <div class="secret-line">
        <span class="lbl">Secret</span>
        <code>{{ createdInfo.webhook_secret }}</code>
        <button type="button" class="ghost" @click="copy(createdInfo.webhook_secret)"><Copy :size="13" />{{ t('common.actions.copy') }}</button>
      </div>
      <!-- 支持的校验请求头说明 -->
      <p class="muted">{{ t('settings.gitsync.secretHintPrefix') }} <code>X-Gitlab-Token</code> / <code>X-Webhook-Secret</code>{{ t('settings.gitsync.secretHintOr') }} <code>X-Hub-Signature-256</code>{{ t('settings.gitsync.secretHintSuffix') }}</p>
    </section>

    <!-- 新增 Git 同步仓库配置表单卡片 -->
    <section v-if="formOpen" class="card">
      <form class="form" @submit.prevent="createRepo">
        <!-- 服务商与分支双列输入 -->
        <div class="grid2">
          <label>
            {{ t('settings.gitsync.providerLabel') }}
            <select v-model="provider">
              <option value="github">GitHub</option>
              <option value="gitlab">GitLab</option>
              <option value="gitea">Gitea</option>
            </select>
          </label>
          <label>
            {{ t('settings.gitsync.branchLabel') }}
            <input v-model="branch" placeholder="main" />
          </label>
        </div>
        <!-- 仓库 URL 输入 -->
        <label>
          {{ t('settings.gitsync.repoUrlLabel') }}
          <input v-model="repoURL" required type="url" placeholder="https://github.com/org/docs-repo.git" />
        </label>
        <!-- 文档子路径与访问令牌双列输入 -->
        <div class="grid2">
          <label>
            {{ t('settings.gitsync.docsSubpathLabel') }}
            <input v-model="docsSubpath" placeholder="/" />
          </label>
          <label>
            {{ t('settings.gitsync.authTokenLabel') }}
            <input v-model="authToken" type="password" placeholder="ghp_... / glpat-..." />
          </label>
        </div>
        <!-- 新增表单底部按钮组 -->
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary" :disabled="saving">{{ saving ? t('common.actions.saving') : t('settings.gitsync.saveConfigBtn') }}</button>
        </div>
      </form>
    </section>

    <!-- 仓库列表加载态、空态与列表内容区 -->
    <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
    <div v-else-if="!items.length" class="card muted">{{ t('settings.gitsync.empty') }}</div>
    <div v-else class="list">
      <!-- 单条 Git 同步仓库配置卡片 -->
      <article v-for="repo in items" :key="repo.id" class="card">
        <div class="repo-row">
          <!-- 仓库基础信息与 Webhook 地址展示区 -->
          <div class="repo-info">
            <div class="title-line">
              <GitBranch :size="14" />
              <strong>{{ repo.repo_url }}</strong>
              <span class="pill">{{ repo.provider }}</span>
              <span class="pill">{{ syncStatusLabel(repo.sync_status) }}</span>
            </div>
            <p class="muted">
              {{ t('settings.gitsync.branchMeta') }} <code>{{ repo.branch }}</code> · {{ t('settings.gitsync.subpathMeta') }} <code>{{ repo.docs_subpath }}</code>
              <template v-if="repo.last_synced_at"> · {{ t('settings.gitsync.lastSyncedAt', { time: formatDateTime(repo.last_synced_at) }) }}</template>
            </p>
            <p class="muted">Webhook: <code>/api/v1/webhooks/git/{{ repo.id }}</code> {{ t('settings.gitsync.webhookSupport') }} <code>X-Hub-Signature-256</code> / <code>X-Gitlab-Token</code> / <code>X-Webhook-Secret</code>)</p>
          </div>
          <!-- 单条仓库操作按钮组（同步、编辑、删除） -->
          <div class="actions">
            <button type="button" class="ghost" :disabled="syncingRepoId === repo.id" @click="syncNow(repo)">
              <RefreshCw :size="14" />
              {{ syncingRepoId === repo.id ? t('settings.gitsync.syncing') : t('settings.gitsync.syncNowBtn') }}
            </button>
            <button type="button" class="ghost" @click="startEdit(repo)">
              <Pencil :size="14" />
              {{ editingRepoId === repo.id ? t('common.actions.collapse') : t('common.actions.edit') }}
            </button>
            <button type="button" class="ghost danger" @click="removeRepo(repo)">
              <Trash2 :size="14" />
              {{ t('common.actions.delete') }}
            </button>
          </div>
        </div>
        <!-- 行内编辑仓库配置表单 -->
        <form v-if="editingRepoId === repo.id" class="form" @submit.prevent="saveEdit(repo)">
          <div class="grid2">
            <label>{{ t('settings.gitsync.branchLabel') }}<input v-model="editBranch" placeholder="main" /></label>
            <label>{{ t('settings.gitsync.docsSubpathLabel') }}<input v-model="editSubpath" placeholder="/" /></label>
            <label>{{ t('settings.gitsync.editAuthTokenLabel') }}<input v-model="editAuthToken" type="password" placeholder="ghp_... / glpat-..." /></label>
          </div>
          <!-- 行内编辑表单操作按钮组 -->
          <div class="actions">
            <button type="button" class="ghost" @click="editingRepoId = null">{{ t('common.actions.cancel') }}</button>
            <button type="submit" class="primary" :disabled="saving">{{ t('settings.gitsync.saveChangesBtn') }}</button>
          </div>
        </form>
      </article>
    </div>
  </div>
</template>

<style scoped>
/* 面板整体布局与顶部区域 */
.panel { display: grid; gap: 16px; }
/* 通用水平弹性排版行 */
.head-row, .toolbar, .title-line, .secret-line, .actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
/* 页头左右两端对齐 */
.head-row { justify-content: space-between; }
/* 主标题间距与字号 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 辅助说明文字样式 */
.muted { margin: 0; font-size: 12px; color: var(--text-muted); }
/* 空间选择器标签行内布局 */
.space-sel { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); }

/* 卡片与一次性密钥提示框 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
/* 警告强调色背景的 Webhook 密钥展示框 */
.secret-box { background: color-mix(in srgb, var(--accent-warning) 10%, var(--bg-surface)); border: 1px solid var(--accent-warning); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
/* 密钥与 URL 代码块自适应滚动 */
.secret-line code { flex: 1; min-width: 180px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); padding: 5px 8px; border-radius: 6px; overflow: auto; }
/* 密钥行左侧固定标签宽度 */
.lbl { width: 46px; font-size: 12px; font-weight: 600; }

/* 新增与编辑表单样式 */
.form { display: grid; gap: 10px; }
/* 响应式多列网格布局 */
.grid2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 10px; }
/* 表单字段标签纵向堆叠 */
.form label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
/* 输入框与下拉框统一外观 */
input, select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }

/* 仓库列表与卡片内部布局 */
.list { display: grid; gap: 10px; }
/* 单条仓库信息与操作栏自适应排布 */
.repo-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
/* 仓库信息块允许收缩以避免长 URL 溢出 */
.repo-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
/* 服务商与状态胶囊徽章 */
.pill { font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }

/* 按钮与提示横幅样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
/* 主操作按钮 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 主按钮禁用态 */
.primary:disabled { opacity: 0.5; cursor: not-allowed; }
/* 次级线框按钮 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 危险操作文本高亮 */
.ghost.danger { color: #f87171; }
/* 操作按钮组靠右对齐 */
.actions { justify-content: flex-end; }
/* 错误与成功提示横幅共用基础样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 错误提示横幅配色 */
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
/* 成功提示横幅配色 */
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
