<script setup lang="ts">
/**
 * 文档模板弹窗组件。
 * 支持浏览内置/个人/空间自定义模板、新建与删除自定义模板、基于模板变量预览创建文档，
 * 并可对当前用户拥有的个人模板发起团队空间同步。
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileCode2, Plus, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'
import { useSpaceStore } from '../../stores/space'
import TeamSyncModal from './TeamSyncModal.vue'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

/** 模板记录数据结构 */
type Template = {
  /** 模板唯一 ID */
  id: string
  /** 所属空间 ID，为空表示个人全局模板 */
  space_id?: string | null
  /** 创建者用户 ID，内置或无归属模板可为空 */
  owner_id?: string | null
  /** 模板名称 */
  name: string
  /** 模板对应的文档类型 */
  doc_type: string
  /** 模板 Markdown 正文（支持占位符渲染） */
  content_md: string
  /** 是否为系统内置模板（内置不可删除或同步） */
  built_in: boolean
}

/** 组件入参定义 */
const props = defineProps<{
  /** 控制弹窗是否显示 */
  open: boolean
  /** 当前所在空间 ID，用于筛选模板与创建文档 */
  spaceId?: string
  /** 当前空间名称，用于模板预览变量填充 */
  spaceName?: string
}>()

/** 组件对外派发的事件 */
const emit = defineEmits<{
  /** 关闭弹窗 */
  close: []
  /** 基于模板成功创建新文档后通知父级 */
  created: [docId: string]
}>()

// 鉴权状态仓库，用于获取当前用户信息
const auth = useAuthStore()
// 空间状态仓库，用于判定团队写权限及个人空间归属
const spaces = useSpaceStore()
// 国际化翻译函数与当前语言
const { t, locale } = useI18n()
// 当前可见模板列表
const items = ref<Template[]>([])
// 团队同步子弹窗显隐状态
const syncOpen = ref(false)
// 当前选定同步的模板对象
const syncTpl = ref<Template | null>(null)

/**
 * 判断模板是否允许同步至团队空间。
 * 仅非内置、存在可写团队空间、归属当前用户且处于个人作用域的模板可同步。
 * @param tpl 待判断的模板
 */
function canSyncTemplate(tpl: Template) {
  // 内置模板或无任何可写团队空间时禁止同步
  if (tpl.built_in || !spaces.hasWritableTeam) return false
  // 校验模板归属是否为当前登录用户（未标明 owner_id 时放行）
  const owned = !tpl.owner_id || tpl.owner_id === auth.user?.id
  // 校验模板是否位于全局或个人空间作用域
  const personalScope = !tpl.space_id || spaces.isPersonalSpace(tpl.space_id)
  return owned && personalScope
}

/**
 * 打开指定模板的团队同步弹窗。
 * @param tpl 目标模板
 */
function openTemplateSync(tpl: Template) {
  // 记录待同步模板并开启子弹窗
  syncTpl.value = tpl
  syncOpen.value = true
}
// 模板预览占位变量：默认分支名
const branch = ref('main')
// 应用模板时的新文档标题覆盖值
const title = ref('')
// 界面错误提示文案
const err = ref('')
// 应用模板请求提交中状态
const busy = ref(false)
// 新建模板表单展开状态
const createOpen = ref(false)
// 新建模板名称
const newName = ref('')
// 新建模板文档类型
const newDocType = ref('tech_doc')
// 新建模板 Markdown 内容
const newContent = ref('')

/** 拉取当前空间可用的模板列表 */
async function load() {
  // 清空上次错误提示
  err.value = ''
  try {
    // 若传入空间 ID 则附带查询参数以包含空间自定义模板
    const qs = props.spaceId ? `?space_id=${props.spaceId}` : ''
    items.value = await api<Template[]>(`/api/v1/templates${qs}`)
  } catch (e) {
    // 展示服务端错误或默认加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.templates.errLoadFailed')
  }
}

/**
 * 先调用预览接口渲染模板变量，再在当前空间创建文档。
 * @param tpl 待应用的模板
 */
async function applyTemplate(tpl: Template) {
  // 无目标空间时禁止创建
  if (!props.spaceId) return
  // 置为提交中并清空错误
  busy.value = true
  err.value = ''
  try {
    // 服务端渲染作者、空间与分支等占位符
    const rendered = await api<{ content_md: string }>('/api/v1/templates/preview', {
      method: 'POST',
      body: JSON.stringify({
        content_md: tpl.content_md,
        author: auth.user?.display_name || auth.user?.username || 'author',
        space: props.spaceName || '',
        branch: branch.value.trim() || 'main',
      }),
    })
    // 使用渲染结果在当前空间下创建非目录文档
    const doc = await api<{ id: string }>(`/api/v1/spaces/${props.spaceId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: title.value.trim() || tpl.name,
        doc_type: tpl.doc_type,
        content_md: rendered.content_md,
      }),
    })
    // 清空标题输入并向父级通知新建文档 ID 后关闭弹窗
    title.value = ''
    emit('created', doc.id)
    emit('close')
  } catch (e) {
    // 捕获异常并展示错误提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.templates.errApplyFailed')
  } finally {
    // 复位提交状态
    busy.value = false
  }
}

/** 提交新建模板表单并在成功后刷新列表 */
async function createTemplate() {
  // 名称或正文去空后为空时跳过提交
  if (!newName.value.trim() || !newContent.value.trim()) return
  // 清除上次错误
  err.value = ''
  try {
    // 请求新增模板接口，space_id 可空表示个人模板
    await api('/api/v1/templates', {
      method: 'POST',
      body: JSON.stringify({
        space_id: props.spaceId || null,
        name: newName.value.trim(),
        doc_type: newDocType.value,
        content_md: newContent.value,
      }),
    })
    // 清空新建表单并收起面板
    newName.value = ''
    newContent.value = ''
    createOpen.value = false
    // 刷新模板列表
    await load()
  } catch (e) {
    // 写入创建失败提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.templates.errCreateFailed')
  }
}

/**
 * 删除指定的自定义模板（内置模板不可删除）。
 * @param tpl 待删除的模板对象
 */
async function deleteTemplate(tpl: Template) {
  // 内置模板直接跳过
  if (tpl.built_in) return
  // 弹出危险操作确认框
  const confirmed = await confirmDialog({
    title: t('modals.templates.deleteTitle'),
    message: t('modals.templates.deleteMessage', { name: tpl.name }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 取消删除时直接返回
  if (!confirmed) return
  // 清空错误提示并调用删除接口
  err.value = ''
  try {
    await api(`/api/v1/templates/${tpl.id}`, { method: 'DELETE' })
    // 删除成功后重新加载列表
    await load()
  } catch (e) {
    // 展示删除失败文案
    err.value = e instanceof ApiClientError ? e.message : t('modals.templates.errDeleteFailed')
  }
}

// 注册 Esc 键关闭层级，子同步弹窗打开时不抢占响应
useEscapeLayer(() => props.open && !syncOpen.value, () => emit('close'), 100)
// 监听弹窗打开，确保团队空间缓存存在并拉取模板列表
watch(() => props.open, (v) => {
  if (v) {
    if (!spaces.team.length) void spaces.load().catch(() => {})
    void load()
  }
})
watch(locale, () => {
  if (props.open) void load()
})
</script>

<template>
  <!-- 文档模板弹窗，挂载至 body 并由 Transition 控制显隐动效 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.templates.title')">
          <!-- 弹窗标题栏与关闭按钮 -->
          <header>
            <div class="h-title"><FileCode2 :size="17" /><strong>{{ t('modals.templates.title') }}</strong></div>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>
          <!-- 顶部工具栏：目标文档标题、分支变量与新建模板折叠开关 -->
          <div class="row">
            <input v-model="title" :placeholder="t('modals.templates.docTitlePlaceholder')" />
            <input v-model="branch" :placeholder="t('modals.templates.branchPlaceholder')" style="max-width:140px" />
            <button type="button" class="ghost" @click="createOpen = !createOpen"><Plus :size="13" />{{ t('modals.templates.newTemplate') }}</button>
          </div>
          <!-- 新建自定义模板表单 -->
          <form v-if="createOpen" class="create-box" @submit.prevent="createTemplate">
            <!-- 模板名称与文档类型字段组 -->
            <div class="row">
              <input v-model="newName" required :placeholder="t('modals.templates.newNamePlaceholder')" />
              <select v-model="newDocType">
                <option value="tech_doc">{{ t('modals.templates.docTypes.tech_doc') }}</option>
                <option value="rfc">{{ t('modals.templates.docTypes.rfc') }}</option>
                <option value="faq">{{ t('modals.templates.docTypes.faq') }}</option>
                <option value="blog">{{ t('modals.templates.docTypes.blog') }}</option>
              </select>
            </div>
            <!-- 模板 Markdown 正文编辑框 -->
            <textarea v-model="newContent" rows="4" required :placeholder="t('modals.templates.contentPlaceholder')" />
            <!-- 表单底部取消与保存按钮组 -->
            <div class="row" style="justify-content:flex-end">
              <button type="button" class="ghost" @click="createOpen = false">{{ t('common.actions.cancel') }}</button>
              <button type="submit" class="primary">{{ t('modals.templates.saveTemplate') }}</button>
            </div>
          </form>
          <!-- 错误提示信息 -->
          <p v-if="err" class="err">{{ err }}</p>
          <!-- 模板卡片网格列表 -->
          <div class="grid">
            <article v-for="tpl in items" :key="tpl.id" class="card">
              <!-- 卡片标题行与非内置模板删除按钮 -->
              <div class="card-top">
                <strong>{{ tpl.name }}</strong>
                <button v-if="!tpl.built_in" type="button" class="icon danger" :title="t('common.actions.delete')" :aria-label="t('modals.templates.deleteAria')" @click="deleteTemplate(tpl)"><Trash2 :size="12" /></button>
              </div>
              <!-- 模板类型与作用域元信息 -->
              <span class="meta">{{ tpl.doc_type }} · {{ tpl.built_in ? t('modals.templates.scopeBuiltIn') : !tpl.space_id ? t('modals.templates.scopePersonal') : t('modals.templates.scopeCustom') }}</span>
              <!-- 卡片底部应用与可选团队同步按钮组 -->
              <div class="card-btns">
                <button type="button" class="primary" :disabled="busy || !spaceId" @click="applyTemplate(tpl)">{{ t('modals.templates.apply') }}</button>
                <button
                  v-if="canSyncTemplate(tpl)"
                  type="button"
                  class="ghost"
                  :title="t('modals.templates.syncTitle')"
                  @click="openTemplateSync(tpl)"
                >
                  <Users :size="12" />
                  {{ t('modals.templates.sync') }}
                </button>
              </div>
            </article>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
  <!-- 模板同步至团队空间的子弹窗 -->
  <TeamSyncModal
    :open="syncOpen"
    source-kind="template"
    :source-id="syncTpl?.id"
    :default-title="syncTpl?.name"
    @close="syncOpen = false"
    @synced="load"
  />
</template>

<style scoped>
/* 遮罩层与弹窗主体容器 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: center; padding: 16px; }
.modal { width: min(620px, 100%); max-height: 82vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; overflow: auto; box-shadow: var(--shadow-lg); }
/* 头部标题栏与通用水平行 */
header, .h-title, .row { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
/* 输入框、下拉框与新建模板表单面板 */
.row input, .row select, .create-box textarea { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; }
.create-box { display: grid; gap: 8px; padding: 10px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; }
/* 模板卡片网格、标题操作行与按钮布局 */
.card-top { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.card-btns { display: flex; gap: 6px; align-items: center; }
.card-btns .primary { flex: 1; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(175px, 1fr)); gap: 10px; }
.card { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 6px; }
.meta { font-size: 11px; color: var(--text-muted); }
/* 图标按钮及删除危险态样式 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.icon.danger { width: 24px; height: 24px; color: var(--accent-danger); }
.icon.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
/* 幽灵按钮、主按钮与错误提示 */
.ghost { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 6px 10px; cursor: pointer; font-size: 12px; }
.ghost:hover { background: var(--bg-elevated); }
.primary { border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 6px 10px; cursor: pointer; font-size: 12px; }
.err { margin: 0; color: var(--accent-danger); font-size: 12px; }
</style>