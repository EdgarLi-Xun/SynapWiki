<script setup lang="ts">
/**
 * 视图组件：命令片段库管理页面，支持按关键词/分类/语言检索、参数化命令模板增删改、
 * 实时变量预览、一键复制并计次，以及同步个人命令片段至团队空间。
 */
// 引入 Vue 计算属性、挂载钩子与响应式引用
import { computed, onMounted, ref } from 'vue'
// 引入路由返回链接组件
import { RouterLink } from 'vue-router'
// 引入国际化翻译钩子
import { useI18n } from 'vue-i18n'
// 引入工具栏与卡片操作图标
import { ArrowLeft, Copy, Pencil, Plus, Search, Terminal, Trash2, Users } from 'lucide-vue-next'
// 引入统一 HTTP 请求封装与接口错误类
import { api, ApiClientError } from '../lib/api'
// 引入空间状态仓库
import { useSpaceStore } from '../stores/space'
// 引入团队同步弹窗组件
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
// 引入通用确认弹窗工具
import { confirmDialog } from '../components/ui/dialog'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

/**
 * 命令模板变量定义。
 */
type Variable = {
  /** 变量占位符名称 */
  name: string
  /** 变量默认填充值 */
  default: string
}

/**
 * 命令片段实体结构。
 */
type Snippet = {
  /** 命令片段唯一标识 */
  id: string
  /** 所属知识空间 ID */
  space_id: string
  /** 片段标题 */
  title: string
  /** 片段补充说明（可为空） */
  description: string | null
  /** 命令语言或脚本类型（如 bash、sql） */
  language: string
  /** 分类标签（可为空，如 docker、k8s） */
  category: string | null
  /** 含变量占位符的原始命令模板 */
  command_template: string
  /** 解析得到的模板变量定义数组 */
  variables_schema: Variable[]
  /** 片段标签数组 */
  tags: string[]
  /** 累计复制/使用次数 */
  use_count: number
}

// 获取国际化翻译函数与空间仓库实例
const { t } = useI18n()
const spaces = useSpaceStore()
// 当前展示的命令片段列表
const items = ref<Snippet[]>([])
// 搜索关键词、分类与语言筛选输入值
const query = ref('')
const category = ref('')
const language = ref('')
// 页面级错误与成功通知提示
const err = ref('')
const notice = ref('')

// 新增/编辑表单展开状态
const formOpen = ref(false)
// 当前正在编辑的片段 ID（null 表示处于新建模式）
const editingId = ref<string | null>(null)
// 表单字段：标题、描述、语言、分类、命令模板及目标空间 ID
const title = ref('')
const description = ref('')
const formLang = ref('bash')
const formCategory = ref('docker')
const cmdTemplate = ref('')
const targetSpaceId = ref('')
// 按片段 ID -> 变量名 记录的实时预览输入值
const varValues = ref<Record<string, Record<string, string>>>({})
// 团队同步弹窗开关状态
const syncOpen = ref(false)
// 当前待同步至团队空间的片段对象
const syncSnippet = ref<Snippet | null>(null)

/**
 * 打开团队同步弹窗并绑定当前选中的命令片段。
 */
function openSnippetSync(sn: Snippet) {
  syncSnippet.value = sn
  syncOpen.value = true
}

/**
 * 同步成功回调：提示用户并重新拉取片段列表。
 */
function onSnippetSynced() {
  notice.value = t('views.snippets.notice.synced')
  void load()
}

// 合并个人空间与团队空间列表，用于新建片段时选择归属空间
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

/**
 * 加载空间元数据并按当前筛选条件拉取命令片段列表。
 */
async function load() {
  // 清空旧错误提示
  err.value = ''
  try {
    // 刷新空间列表，确保新建空间下拉与权限判断准确
    await spaces.load()
    // 首次无目标空间时默认选中当前空间或首个可用空间
    if (!targetSpaceId.value) targetSpaceId.value = spaces.currentId || allSpaces.value[0]?.id || ''
    // 拼接非空查询参数
    const qs = new URLSearchParams()
    if (query.value.trim()) qs.set('q', query.value.trim())
    if (category.value.trim()) qs.set('category', category.value.trim())
    if (language.value.trim()) qs.set('language', language.value.trim())
    // 拉取片段列表并写入响应式状态
    items.value = await api<Snippet[]>(`/api/v1/snippets${qs.toString() ? `?${qs}` : ''}`)
  } catch (e) {
    // 展示后端错误信息或默认加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('views.snippets.errors.loadFailed')
  }
}

/**
 * 切换打开或收起新建命令片段表单，并重置为默认初始值。
 */
function openCreateForm() {
  // 若已处于新建态则直接收起表单
  if (formOpen.value && !editingId.value) {
    formOpen.value = false
    return
  }
  // 清空编辑 ID 与各输入字段并预设默认语言与分类
  editingId.value = null
  title.value = ''
  description.value = ''
  formLang.value = 'bash'
  formCategory.value = 'docker'
  cmdTemplate.value = ''
  formOpen.value = true
}

/**
 * 打开表单并回填指定片段数据进入编辑模式。
 */
function startEdit(sn: Snippet) {
  editingId.value = sn.id
  targetSpaceId.value = sn.space_id
  title.value = sn.title
  description.value = sn.description || ''
  formLang.value = sn.language || 'bash'
  formCategory.value = sn.category || ''
  cmdTemplate.value = sn.command_template
  formOpen.value = true
}

/**
 * 提交新建或更新命令片段请求。
 */
async function createSnippet() {
  // 校验标题与命令模板必填
  if (!title.value.trim() || !cmdTemplate.value.trim()) return
  // 新建模式下必须选择目标空间
  if (!editingId.value && !targetSpaceId.value) return
  err.value = ''
  try {
    // 编辑模式发送 PATCH 更新请求
    if (editingId.value) {
      await api(`/api/v1/snippets/${editingId.value}`, {
        method: 'PATCH',
        body: JSON.stringify({
          title: title.value.trim(),
          description: description.value.trim(),
          language: formLang.value.trim(),
          category: formCategory.value.trim(),
          command_template: cmdTemplate.value.trim(),
        }),
      })
      // 提示更新成功
      notice.value = t('views.snippets.notice.updated')
    } else {
      // 新建模式发送 POST 创建请求
      await api('/api/v1/snippets', {
        method: 'POST',
        body: JSON.stringify({
          space_id: targetSpaceId.value,
          title: title.value.trim(),
          description: description.value.trim(),
          language: formLang.value.trim(),
          category: formCategory.value.trim(),
          command_template: cmdTemplate.value.trim(),
        }),
      })
    }
    // 重置表单状态、关闭面板并刷新列表
    editingId.value = null
    title.value = ''
    description.value = ''
    cmdTemplate.value = ''
    formOpen.value = false
    await load()
  } catch (e) {
    // 按新建或编辑态回退对应的错误提示文案
    err.value = e instanceof ApiClientError ? e.message : (editingId.value ? t('views.snippets.errors.updateFailed') : t('views.snippets.errors.createFailed'))
  }
}

/**
 * 使用用户输入值或默认值替换命令模板中的占位符，生成最终可执行命令预览。
 */
function rendered(sn: Snippet) {
  // 读取当前片段的变量覆盖值字典
  const vals = varValues.value[sn.id] || {}
  // 正则替换 {{var}} 或 {{var:default}} 占位符
  return sn.command_template.replace(/\{\{([a-zA-Z0-9_]+)(?::([^}]*))?\}\}/g, (_, k: string, def = '') => vals[k] ?? def)
}

/**
 * 更新某片段下指定变量的实时输入值。
 */
function setVar(snId: string, key: string, value: string) {
  // 以不可变方式更新对应片段的变量映射表
  varValues.value = {
    ...varValues.value,
    [snId]: { ...(varValues.value[snId] || {}), [key]: value },
  }
}

/**
 * 复制渲染后的最终命令到剪贴板，并异步上报使用次数加一。
 */
async function copySnippet(sn: Snippet) {
  // 计算替换变量后的命令文本并写入剪贴板
  const text = rendered(sn)
  await navigator.clipboard?.writeText(text)
  // 展示已复制成功提示
  notice.value = t('views.snippets.notice.copied', { title: sn.title })
  try {
    // 上报使用次数并在本地乐观递增
    await api(`/api/v1/snippets/${sn.id}/use`, { method: 'POST' })
    sn.use_count += 1
  } catch {
    // 忽略计数上报失败（ignore counter update failure），不影响复制体验
  }
}

/**
 * 弹窗二次确认后删除指定命令片段并刷新列表。
 */
async function removeSnippet(id: string) {
  // 查找目标片段用于在确认弹窗中展示标题
  const target = items.value.find((s) => s.id === id)
  const confirmed = await confirmDialog({
    title: t('views.snippets.deleteConfirm.title'),
    message: target?.title ? t('views.snippets.deleteConfirm.messageNamed', { title: target.title }) : t('views.snippets.deleteConfirm.message'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!confirmed) return
  try {
    // 调用删除接口并刷新列表
    await api(`/api/v1/snippets/${id}`, { method: 'DELETE' })
    await load()
  } catch (e) {
    // 展示删除失败错误信息
    err.value = e instanceof ApiClientError ? e.message : t('views.snippets.errors.deleteFailed')
  }
}

// 组件挂载时拉取空间与命令片段初始数据
onMounted(() => void load())
</script>

<template>
  <!-- 命令片段库整体两行布局（顶栏 + 主体） -->
  <div class="page">
    <!-- 顶部返回链接、标题、新建按钮与语言切换器 -->
    <header class="top">
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />{{ t('common.actions.backToWorkspace') }}</RouterLink>
      <Terminal :size="16" />
      <strong>{{ t('views.snippets.title') }}</strong>
      <button type="button" class="primary" style="margin-left:auto" @click="openCreateForm">
        <Plus :size="14" />
        {{ t('views.snippets.newBtn') }}
      </button>
      <LocaleToggle />
    </header>

    <!-- 主内容区域 -->
    <main class="main">
      <!-- 多条件检索栏（关键词、分类、语言与搜索按钮） -->
      <div class="filters">
        <div class="search-box">
          <Search :size="14" />
          <input v-model="query" :placeholder="t('views.snippets.filters.searchPlaceholder')" @keydown.enter="load" />
        </div>
        <input v-model="category" :placeholder="t('views.snippets.filters.categoryPlaceholder')" @keydown.enter="load" />
        <input v-model="language" :placeholder="t('views.snippets.filters.languagePlaceholder')" @keydown.enter="load" />
        <button type="button" class="ghost" @click="load">{{ t('views.snippets.filters.searchBtn') }}</button>
      </div>

      <!-- 错误与成功通知文案 -->
      <p v-if="err" class="err">{{ err }}</p>
      <p v-if="notice" class="ok">{{ notice }}</p>

      <!-- 新增 / 编辑命令片段表单卡片 -->
      <section v-if="formOpen" class="card">
        <form class="form" @submit.prevent="createSnippet">
          <!-- 第一行元数据：归属空间（仅新建可选）、标题、语言与分类 -->
          <div class="row2">
            <label v-if="!editingId">{{ t('views.snippets.form.spaceLabel') }}
              <select v-model="targetSpaceId" required>
                <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
              </select>
            </label>
            <label>{{ t('views.snippets.form.titleLabel') }}<input v-model="title" required :placeholder="t('views.snippets.form.titlePlaceholder')" /></label>
            <label>{{ t('views.snippets.form.languageLabel') }}<input v-model="formLang" placeholder="bash" /></label>
            <label>{{ t('views.snippets.form.categoryLabel') }}<input v-model="formCategory" placeholder="k8s" /></label>
          </div>
          <!-- 片段描述输入项 -->
          <label>{{ t('views.snippets.form.descLabel') }}<input v-model="description" :placeholder="t('views.snippets.form.descPlaceholder')" /></label>
          <!-- 命令模板输入项（提示占位符语法） -->
          <label>
            <i18n-t keypath="views.snippets.form.cmdTemplateLabel" tag="span">
              <template #token><code v-pre>{{var:default}}</code></template>
            </i18n-t>
            <textarea v-model="cmdTemplate" rows="3" required placeholder="kubectl logs -n default my-pod --tail=200" />
          </label>
          <!-- 表单取消与保存按钮组 -->
          <div class="actions">
            <button type="button" class="ghost" @click="formOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="submit" class="primary">{{ t('views.snippets.form.saveBtn') }}</button>
          </div>
        </form>
      </section>

      <!-- 命令片段空态提示与卡片网格列表分支 -->
      <div v-if="!items.length" class="card muted">{{ t('views.snippets.empty') }}</div>
      <div v-else class="grid">
        <article v-for="sn in items" :key="sn.id" class="card">
          <!-- 卡片头部：标题、语言/分类标签、使用次数及操作按钮组 -->
          <div class="card-head">
            <div>
              <strong>{{ sn.title }}</strong>
              <span class="pill">{{ sn.language }}</span>
              <span v-if="sn.category" class="pill">{{ sn.category }}</span>
              <span class="muted">{{ t('views.snippets.card.useCount', { count: sn.use_count }) }}</span>
            </div>
            <!-- 同步团队、复制、编辑与删除按钮组 -->
            <div class="card-actions">
              <button
                v-if="spaces.hasWritableTeam && spaces.isPersonalSpace(sn.space_id)"
                type="button"
                class="ghost"
                :title="t('views.snippets.card.syncTitle')"
                @click="openSnippetSync(sn)"
              >
                <Users :size="13" />{{ t('views.snippets.card.syncBtn') }}
              </button>
              <button type="button" class="ghost" @click="copySnippet(sn)"><Copy :size="13" />{{ t('common.actions.copy') }}</button>
              <button type="button" class="ghost" :title="t('views.snippets.card.editTitle')" @click="startEdit(sn)"><Pencil :size="13" /></button>
              <button type="button" class="ghost danger" :title="t('common.actions.delete')" @click="removeSnippet(sn.id)"><Trash2 :size="13" /></button>
            </div>
          </div>
          <!-- 片段补充说明 -->
          <p v-if="sn.description" class="muted">{{ sn.description }}</p>
          <!-- 模板变量实时填充输入栏 -->
          <div v-if="sn.variables_schema.length" class="vars">
            <label v-for="v in sn.variables_schema" :key="v.name">
              {{ v.name }}
              <input :value="varValues[sn.id]?.[v.name] ?? v.default" @input="setVar(sn.id, v.name, ($event.target as HTMLInputElement).value)" />
            </label>
          </div>
          <!-- 渲染后的命令实时预览框与一键复制按钮 -->
          <div class="cmd-preview">
            <div class="cmd-preview-head">
              <span>{{ t('views.snippets.card.previewTitle') }}</span>
              <button type="button" class="cmd-copy" @click="copySnippet(sn)"><Copy :size="12" />{{ t('views.snippets.card.copyAllBtn') }}</button>
            </div>
            <pre><code>{{ rendered(sn) }}</code></pre>
          </div>
        </article>
      </div>
    </main>
    <!-- 将个人命令片段同步到团队空间的弹窗 -->
    <TeamSyncModal
      :open="syncOpen"
      source-kind="snippet"
      :source-id="syncSnippet?.id"
      :default-title="syncSnippet?.title"
      @close="syncOpen = false"
      @synced="onSnippetSynced"
    />
  </div>
</template>

<style scoped>
/* 页面整体上下两行网格容器 */
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
/* 顶部工具栏与返回链接 */
.top { display: flex; align-items: center; gap: 12px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
/* 主内容居中最大宽度容器 */
.main { padding: 20px; max-width: 1040px; width: 100%; margin: 0 auto; display: grid; align-content: start; gap: 14px; }
/* 弹性换行工具栏与卡片头布局 */
.filters, .card-head, .card-actions, .actions, .vars { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.card-head { justify-content: space-between; }
/* 搜索框组合控件 */
.search-box { display: flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-surface); border-radius: 8px; padding: 0 10px; flex: 1; min-width: 200px; }
.search-box input { border: 0; background: transparent; padding: 7px 0; width: 100%; }
/* 表单网格与通用输入控件样式 */
.row2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
.form { display: grid; gap: 10px; }
.form label, .vars label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
input, select, textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; outline: none; }
/* 卡片容器、列表网格与属性标签 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
.grid { display: grid; gap: 12px; }
.pill { margin-left: 6px; font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 命令实时预览区块与复制按钮 */
.cmd-preview { border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle)); background: var(--bg-canvas); border-radius: 10px; overflow: hidden; }
.cmd-preview-head { display: flex; justify-content: space-between; align-items: center; padding: 6px 10px; border-bottom: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--accent-primary) 8%, var(--bg-surface)); font-size: 11px; color: var(--text-muted); }
.cmd-copy { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-primary) 40%, transparent); background: transparent; color: var(--accent-primary); border-radius: 6px; padding: 2px 8px; font-size: 11px; cursor: pointer; }
.cmd-preview pre { margin: 0; border: 0; border-radius: 0; background: transparent; padding: 10px 12px; overflow: auto; font-size: 13px; }
/* 主按钮与幽灵按钮通用样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
/* 辅助说明、错误与成功通知文字样式 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: #f87171; font-size: 13px; margin: 0; }
.ok { color: var(--accent-success); font-size: 13px; margin: 0; }
</style>