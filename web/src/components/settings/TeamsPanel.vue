<script setup lang="ts">
/**
 * 团队与个人空间管理设置面板组件。
 *
 * 负责展示并维护当前用户的团队空间与个人空间，支持新建团队空间、编辑空间名称/描述/可见性/默认视图、
 * 删除团队空间、进入空间工作台，以及按空间管理成员（加载候选人、添加成员、变更成员角色、移除成员）。
 */
// 引入 Vue 响应式与生命周期钩子
import { computed, onMounted, ref } from 'vue'
// 引入路由跳转 Hook 与声明式链接组件
import { RouterLink, useRouter } from 'vue-router'
// 引入国际化文案工具
import { useI18n } from 'vue-i18n'
// 引入面板操作所需的 Lucide 图标组件
import { ExternalLink, Lock, Pencil, Plus, RefreshCw, Trash2, UserPlus, Users } from 'lucide-vue-next'
// 引入统一 API 请求封装与客户端错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入本地化日期格式化工具
import { formatDate } from '../../i18n'
// 引入鉴权状态仓库（判断管理员权限）
import { useAuthStore } from '../../stores/auth'
// 引入空间状态仓库与空间项类型
import { useSpaceStore, type SpaceItem } from '../../stores/space'
// 引入通用危险操作确认弹窗工具
import { confirmDialog } from '../ui/dialog'

/**
 * 空间成员视图模型。
 */
type SpaceMember = {
  /** 所属空间 ID */
  space_id: string
  /** 成员用户 ID */
  user_id: string
  /** 成员在空间内的角色：admin 管理员 / editor 编辑者 / viewer 只读查看者 */
  role: 'admin' | 'editor' | 'viewer'
  /** 加入空间的时间戳字符串 */
  joined_at: string
  /** 登录用户名 */
  username: string
  /** 界面展示昵称 */
  display_name: string
  /** 用户邮箱 */
  email: string
  /** 是否为空间所有者（所有者不可降级或移除） */
  is_owner: boolean
}

/**
 * 可被添加进空间的候选用户视图模型。
 */
type CandidateUser = {
  /** 候选用户 ID */
  id: string
  /** 登录用户名 */
  username: string
  /** 界面展示昵称 */
  display_name: string
  /** 用户邮箱 */
  email: string
  /** 用户的全局系统角色 */
  global_role: string
}

// 获取翻译函数 t
const { t } = useI18n()
// 获取鉴权仓库实例
const auth = useAuthStore()
// 获取空间仓库实例
const spaces = useSpaceStore()
// 获取路由实例用于跳转进入空间
const router = useRouter()

// 空间列表加载中状态
const loading = ref(false)
// 顶部全局错误提示文案
const err = ref('')
// 顶部全局成功提示文案
const notice = ref('')

// 新建团队空间表单展开状态
const createOpen = ref(false)
// 新建团队空间提交中状态
const creating = ref(false)
// 标记用户是否手动修改过 URL Slug（修改后不再随名称自动生成）
const slugTouched = ref(false)
// 新建团队空间表单数据对象
const createForm = ref({
  // 空间名称
  name: '',
  // 空间唯一标识 Slug
  slug: '',
  // 空间描述
  description: '',
  // 空间可见性，默认团队内部可见
  visibility: 'internal',
  // 空间默认视图模板，默认技术文档
  default_view: 'tech_doc',
})

// 当前处于编辑态的空间 ID，为空表示没有展开的编辑表单
const editingId = ref<string | null>(null)
// 保存空间设置请求提交中状态
const savingEdit = ref(false)
// 编辑已有空间（团队/个人）的表单数据对象
const editForm = ref({
  // 空间名称
  name: '',
  // 空间描述
  description: '',
  // 空间可见性（仅团队空间提交时附带）
  visibility: 'internal',
  // 空间默认视图模板
  default_view: 'tech_doc',
})

// 当前展开成员管理面板的团队空间 ID
const expandedSpaceId = ref<string | null>(null)
// 当前展开空间的成员列表加载中状态
const memberLoading = ref(false)
// 成员管理子面板内的错误提示文案
const memberError = ref('')
// 当前展开空间的成员列表数据
const members = ref<SpaceMember[]>([])
// 当前展开空间可添加的候选用户列表
const candidates = ref<CandidateUser[]>([])
// 添加成员下拉框当前选中的候选用户 ID
const addUserId = ref('')
// 添加成员下拉框当前选中的角色，默认 editor
const addRole = ref<'admin' | 'editor' | 'viewer'>('editor')
// 添加成员请求提交中状态
const addingMember = ref(false)
// 正在更新角色或移除的成员用户 ID（用于禁用对应行控件）
const updatingMemberId = ref<string | null>(null)

// 计算属性：空间可见性枚举到国际化显示文案的映射表
const visibilityLabels = computed<Record<string, string>>(() => ({
  // 仅成员可见
  private: t('settings.teams.visibility.private'),
  // 团队内部可见
  internal: t('settings.teams.visibility.internal'),
  // 持链接可见
  link: t('settings.teams.visibility.link'),
  // 公开可见
  public: t('settings.teams.visibility.public'),
}))

// 计算属性：空间默认视图枚举到国际化显示文案的映射表
const viewLabels = computed<Record<string, string>>(() => ({
  // 技术文档视图
  tech_doc: t('settings.teams.views.tech_doc'),
  // RFC 评审视图
  rfc: t('settings.teams.views.rfc'),
  // 常见问题视图
  faq: t('settings.teams.views.faq'),
  // 博客文章视图
  blog: t('settings.teams.views.blog'),
  // 路线图视图
  roadmap: t('settings.teams.views.roadmap'),
}))

// 计算属性：空间成员角色枚举到国际化显示文案的映射表
const memberRoleLabels = computed<Record<string, string>>(() => ({
  // 空间管理员
  admin: t('settings.teams.memberRoles.admin'),
  // 编辑者
  editor: t('settings.teams.memberRoles.editor'),
  // 只读查看者
  viewer: t('settings.teams.memberRoles.viewer'),
}))

/**
 * 根据输入的原始空间名称生成符合 URL 规范的建议 Slug。
 *
 * @param raw 原始空间名称文本
 * @returns 小写连字符格式且长度不超过 48 的建议 Slug
 */
function suggestSlug(raw: string): string {
  // 依次执行去空白、转小写、非字母数字替换为连字符、去掉首尾连字符并截断为 48 位
  return raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
}

/**
 * 处理新建表单中空间名称输入事件：若 Slug 未被手动编辑则自动同步建议值。
 */
function onCreateNameInput() {
  // 仅在用户未手动改过 Slug 时自动派生态
  if (!slugTouched.value) {
    // 根据当前名称计算并回填建议 Slug
    createForm.value.slug = suggestSlug(createForm.value.name)
  }
}

/**
 * 加载或刷新当前用户可访问的所有空间列表。
 */
async function loadSpaces() {
  // 标记列表进入加载态
  loading.value = true
  // 清空旧错误提示
  err.value = ''
  try {
    // 调用仓库方法拉取最新团队与个人空间列表
    await spaces.load()
  } catch (e) {
    // 优先展示后端业务错误消息，否则回退为通用加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.loadFailed')
  } finally {
    // 无论成功或失败均结束加载态
    loading.value = false
  }
}

/**
 * 打开新建团队空间表单并重置相关状态与提示。
 */
function openCreate() {
  // 收起正在编辑的已有空间表单，避免冲突
  editingId.value = null
  // 重置 Slug 手动编辑标记
  slugTouched.value = false
  // 重置新建表单为默认值
  createForm.value = {
    // 清空名称
    name: '',
    // 清空 Slug
    slug: '',
    // 清空描述
    description: '',
    // 默认可见性设为团队内部可见
    visibility: 'internal',
    // 默认视图设为技术文档
    default_view: 'tech_doc',
  }
  // 展开新建表单卡片
  createOpen.value = true
  // 清空错误与成功提示
  err.value = ''
  notice.value = ''
}

/**
 * 提交新建团队空间请求，成功后收起表单并自动展开新空间的成员面板。
 */
async function submitCreate() {
  // 去除名称与 Slug 首尾空白
  const name = createForm.value.name.trim()
  const slug = createForm.value.slug.trim()
  // 校验必填字段是否为空
  if (!name || !slug) {
    // 提示名称与 Slug 均为必填
    err.value = t('settings.teams.notices.requiredNameSlug')
    return
  }
  // 进入提交中状态并清空旧提示
  creating.value = true
  err.value = ''
  notice.value = ''
  try {
    // 调用仓库方法创建团队空间
    const created = await spaces.createTeam(name, slug, {
      // 去除描述首尾空白
      description: createForm.value.description.trim(),
      // 传递可见性设置
      visibility: createForm.value.visibility,
      // 传递默认视图设置
      default_view: createForm.value.default_view,
    })
    // 创建成功后收起新建表单
    createOpen.value = false
    // 显示包含新空间名称的成功提示
    notice.value = t('settings.teams.notices.created', { name: created.name })
    // 自动展开新建空间的成员管理子面板方便继续邀请成员
    await openMembers(created)
  } catch (e) {
    // 写入创建失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.createFailed')
  } finally {
    // 结束提交中状态
    creating.value = false
  }
}

/**
 * 切换指定空间的内联编辑表单展开状态，并回填该空间当前属性。
 *
 * @param sp 目标空间项
 */
function toggleEdit(sp: SpaceItem) {
  // 切换编辑态前清空全局提示
  err.value = ''
  notice.value = ''
  // 若再次点击当前正在编辑的空间则收起表单
  if (editingId.value === sp.id) {
    editingId.value = null
    return
  }
  // 展开编辑前先收起新建表单
  createOpen.value = false
  // 记录当前编辑的空间 ID
  editingId.value = sp.id
  // 用当前空间属性初始化编辑表单
  editForm.value = {
    // 回填名称
    name: sp.name,
    // 回填描述（空值兜底为空串）
    description: sp.description ?? '',
    // 回填可见性
    visibility: sp.visibility,
    // 回填默认视图
    default_view: sp.default_view,
  }
}

/**
 * 提交对指定空间（团队或个人）的基础设置修改请求。
 *
 * @param sp 待更新的目标空间项
 */
async function submitEdit(sp: SpaceItem) {
  // 去除名称首尾空白
  const name = editForm.value.name.trim()
  // 校验空间名称非空
  if (!name) {
    // 提示名称必填并终止提交
    err.value = t('settings.teams.notices.nameRequired')
    return
  }
  // 进入保存中状态并清空旧提示
  savingEdit.value = true
  err.value = ''
  notice.value = ''
  try {
    // 构造 PATCH 请求载荷
    const payload: Record<string, string> = {
      // 更新后的名称
      name,
      // 更新后的描述（去除首尾空白）
      description: editForm.value.description.trim(),
      // 更新后的默认视图
      default_view: editForm.value.default_view,
    }
    // 仅团队空间允许修改可见性字段
    if (sp.space_type === 'team') {
      payload.visibility = editForm.value.visibility
    }
    // 调用更新空间接口
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    // 保存成功后收起编辑表单
    editingId.value = null
    // 显示保存成功提示
    notice.value = t('settings.teams.notices.updated', { name })
    // 重新拉取空间列表同步最新数据
    await spaces.load()
  } catch (e) {
    // 写入更新失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.updateFailed')
  } finally {
    // 结束保存中状态
    savingEdit.value = false
  }
}

/**
 * 加载指定团队空间的成员列表，若当前用户可管理成员则同时拉取候选用户列表。
 *
 * @param sp 目标团队空间项
 */
async function loadMembersData(sp: SpaceItem) {
  // 标记成员区域加载中并清空旧错误
  memberLoading.value = true
  memberError.value = ''
  try {
    // 请求空间成员列表
    const list = await api<SpaceMember[]>(`/api/v1/spaces/${sp.id}/members`)
    // 更新成员列表状态
    members.value = list
    // 若具备成员管理权限则额外拉取候选用户
    if (sp.can_manage_members) {
      // 请求尚未加入该空间的候选用户列表
      const cands = await api<CandidateUser[]>(`/api/v1/spaces/${sp.id}/candidate-users`)
      // 更新候选人列表
      candidates.value = cands
      // 若原选中候选人已不在列表中，则回退为第一位候选人或空串
      if (!cands.some((c) => c.id === addUserId.value)) {
        addUserId.value = cands[0]?.id ?? ''
      }
    } else {
      // 无成员管理权限时清空候选人及选择项
      candidates.value = []
      addUserId.value = ''
    }
  } catch (e) {
    // 写入成员加载失败错误并清空陈旧列表
    memberError.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.loadMembersFailed')
    members.value = []
    candidates.value = []
  } finally {
    // 结束成员加载态
    memberLoading.value = false
  }
}

/**
 * 切换指定团队空间成员管理面板的展开/收起状态，展开时自动加载成员数据。
 *
 * @param sp 目标团队空间项
 */
async function openMembers(sp: SpaceItem) {
  // 若当前已展开该空间成员面板则直接收起
  if (expandedSpaceId.value === sp.id) {
    expandedSpaceId.value = null
    return
  }
  // 切换展开的空间 ID
  expandedSpaceId.value = sp.id
  // 重置新增成员默认角色为 editor
  addRole.value = 'editor'
  // 加载该空间的成员与候选人数据
  await loadMembersData(sp)
}

/**
 * 将当前选中的候选用户添加到指定团队空间。
 *
 * @param sp 目标团队空间项
 */
async function submitAddMember(sp: SpaceItem) {
  // 未选择候选用户时直接忽略提交
  if (!addUserId.value) return
  // 进入添加中状态并清空旧提示
  addingMember.value = true
  memberError.value = ''
  notice.value = ''
  try {
    // 调用添加空间成员接口
    await api(`/api/v1/spaces/${sp.id}/members`, {
      method: 'POST',
      body: JSON.stringify({ user_id: addUserId.value, role: addRole.value }),
    })
    // 显示添加成功提示
    notice.value = t('settings.teams.notices.memberAdded', { name: sp.name })
    // 刷新成员列表和候选人列表
    await loadMembersData(sp)
  } catch (e) {
    // 写入添加失败错误提示
    memberError.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.addMemberFailed')
  } finally {
    // 结束添加中状态
    addingMember.value = false
  }
}

/**
 * 变更指定空间成员的角色权限，失败时回滚下拉框显示值并刷新成员数据。
 *
 * @param sp 所属团队空间项
 * @param member 目标成员对象
 * @param nextRole 目标新角色
 * @param target 触发变更的原生 select 元素（用于失败时回滚选中值）
 */
async function changeMemberRole(sp: SpaceItem, member: SpaceMember, nextRole: 'admin' | 'editor' | 'viewer', target?: HTMLSelectElement) {
  // 角色未发生变化时无需发请求
  if (member.role === nextRole) return
  // 记录正在更新的成员 ID 并清空旧提示
  updatingMemberId.value = member.user_id
  memberError.value = ''
  notice.value = ''
  try {
    // 调用更新成员角色接口
    await api(`/api/v1/spaces/${sp.id}/members/${member.user_id}`, {
      method: 'PATCH',
      body: JSON.stringify({ role: nextRole }),
    })
    // 显示角色变更成功提示
    notice.value = t('settings.teams.notices.roleChanged', {
      name: member.display_name,
      role: memberRoleLabels.value[nextRole],
    })
    // 重新加载成员列表以保持与后端一致
    await loadMembersData(sp)
  } catch (e) {
    // 请求失败时将 select 控件值回滚为原角色
    if (target) target.value = member.role
    // 显示角色变更失败提示
    memberError.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.changeRoleFailed')
    // 重新加载成员列表保证状态一致性
    await loadMembersData(sp)
  } finally {
    // 解除当前成员行的禁用状态
    updatingMemberId.value = null
  }
}

/**
 * 二次确认后从指定团队空间中移除成员。
 *
 * @param sp 所属团队空间项
 * @param member 待移除的成员对象
 */
async function removeMember(sp: SpaceItem, member: SpaceMember) {
  // 弹出危险操作确认对话框
  const confirmed = await confirmDialog({
    title: t('settings.teams.notices.removeMemberTitle'),
    message: t('settings.teams.notices.removeMemberMsg', {
      displayName: member.display_name,
      username: member.username,
      space: sp.name,
    }),
    detail: t('settings.teams.notices.removeMemberDetail'),
    confirmText: t('settings.teams.notices.removeMemberConfirm'),
    tone: 'danger',
  })
  // 用户取消确认时终止操作
  if (!confirmed) return
  // 标记该成员正在处理并清空旧提示
  updatingMemberId.value = member.user_id
  memberError.value = ''
  notice.value = ''
  try {
    // 调用移除空间成员接口
    await api(`/api/v1/spaces/${sp.id}/members/${member.user_id}`, { method: 'DELETE' })
    // 显示移除成功提示
    notice.value = t('settings.teams.notices.memberRemoved', { name: member.display_name, space: sp.name })
    // 刷新成员列表与候选人列表
    await loadMembersData(sp)
  } catch (e) {
    // 写入移除失败提示
    memberError.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.removeMemberFailed')
  } finally {
    // 解除该成员行的禁用状态
    updatingMemberId.value = null
  }
}

/**
 * 二次确认后删除指定团队空间，并清理本地展开态与刷新空间列表。
 *
 * @param sp 待删除的团队空间项
 */
async function removeTeamSpace(sp: SpaceItem) {
  // 弹出危险操作确认对话框
  const confirmed = await confirmDialog({
    title: t('settings.teams.notices.deleteSpaceTitle'),
    message: t('settings.teams.notices.deleteSpaceMsg', { name: sp.name, slug: sp.slug }),
    detail: t('settings.teams.notices.deleteSpaceDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!confirmed) return
  // 清空全局提示信息
  err.value = ''
  notice.value = ''
  try {
    // 调用删除空间接口
    await api(`/api/v1/spaces/${sp.id}`, { method: 'DELETE' })
    // 若被删除空间正展开成员面板则收起
    if (expandedSpaceId.value === sp.id) expandedSpaceId.value = null
    // 若被删除空间正处于编辑态则收起
    if (editingId.value === sp.id) editingId.value = null
    // 显示空间删除成功提示
    notice.value = t('settings.teams.notices.spaceDeleted', { name: sp.name })
    // 重新加载空间列表
    await spaces.load()
  } catch (e) {
    // 写入删除失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.teams.notices.deleteSpaceFailed')
  }
}

/**
 * 选中目标空间并跳转至主工作台路由。
 *
 * @param sp 目标空间项
 */
function enterSpace(sp: SpaceItem) {
  // 在空间仓库中切换当前激活空间
  spaces.select(sp.id)
  // 导航至工作台首页
  void router.push('/app')
}

// 组件挂载时自动加载最新空间列表
onMounted(() => void loadSpaces())
</script>

<template>
  <!-- 团队与个人空间管理主面板 -->
  <div class="panel">
    <!-- 顶部标题与全局操作按钮区 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.teams.title') }}</h1>
        <p class="muted">{{ t('settings.teams.subtitle') }}</p>
      </div>
      <!-- 刷新列表与新建团队空间按钮组 -->
      <div class="head-actions">
        <button type="button" class="ghost" @click="loadSpaces">
          <RefreshCw :size="14" />
          {{ t('common.actions.refresh') }}
        </button>
        <button type="button" class="primary" @click="openCreate">
          <Plus :size="15" />
          {{ t('settings.teams.createTeamBtn') }}
        </button>
      </div>
    </div>

    <!-- 全局错误提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 全局操作成功提示横幅 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 新建团队空间折叠卡片表单 -->
    <section v-if="createOpen" class="card">
      <div class="card-title"><strong>{{ t('settings.teams.createCardTitle') }}</strong></div>
      <!-- 新建团队空间提交表单 -->
      <form class="form" @submit.prevent="submitCreate">
        <!-- 名称与 Slug 双列输入 -->
        <div class="form-grid">
          <label>
            {{ t('settings.teams.nameLabel') }}
            <input v-model="createForm.name" required maxlength="80" :placeholder="t('settings.teams.namePlaceholder')" @input="onCreateNameInput" />
          </label>
          <label>
            {{ t('settings.teams.slugLabel') }}
            <input v-model="createForm.slug" required maxlength="64" :placeholder="t('settings.teams.slugPlaceholder')" @input="slugTouched = true" />
          </label>
        </div>
        <!-- 空间描述输入 -->
        <label>
          {{ t('settings.teams.descLabel') }}
          <input v-model="createForm.description" maxlength="200" :placeholder="t('settings.teams.descPlaceholder')" />
        </label>
        <!-- 可见性与默认视图双列选择 -->
        <div class="form-grid">
          <label>
            {{ t('settings.teams.visibilityLabel') }}
            <select v-model="createForm.visibility">
              <option value="internal">{{ t('settings.teams.visibilityCreate.internal') }}</option>
              <option value="private">{{ t('settings.teams.visibilityCreate.private') }}</option>
              <option value="link">{{ t('settings.teams.visibilityCreate.link') }}</option>
              <option value="public">{{ t('settings.teams.visibilityCreate.public') }}</option>
            </select>
          </label>
          <label>
            {{ t('settings.teams.defaultViewLabel') }}
            <select v-model="createForm.default_view">
              <option value="tech_doc">{{ t('settings.teams.views.tech_doc') }}</option>
              <option value="rfc">{{ t('settings.teams.views.rfc') }}</option>
              <option value="faq">{{ t('settings.teams.views.faq') }}</option>
              <option value="blog">{{ t('settings.teams.views.blog') }}</option>
              <option value="roadmap">{{ t('settings.teams.views.roadmap') }}</option>
            </select>
          </label>
        </div>
        <!-- 创建表单底部提交与取消按钮组 -->
        <div class="actions">
          <button type="button" class="ghost" @click="createOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary" :disabled="creating">{{ creating ? t('common.actions.creating') : t('settings.teams.createSpaceBtn') }}</button>
        </div>
      </form>
    </section>

    <!-- 团队空间列表分区 -->
    <section class="section-block">
      <!-- 分区标题与数量徽章 -->
      <div class="section-head">
        <h2>{{ t('settings.teams.teamSectionTitle') }}</h2>
        <span class="count-pill">{{ t('settings.teams.spaceCount', { count: spaces.team.length }) }}</span>
      </div>
      <!-- 团队空间加载态、空态与卡片列表 -->
      <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
      <div v-else-if="!spaces.team.length" class="card muted">
        {{ t('settings.teams.emptyTeam') }}
      </div>
      <div v-else class="space-list">
        <!-- 单个团队空间卡片 -->
        <article v-for="sp in spaces.team" :key="sp.id" class="card space-card">
          <!-- 空间摘要头部与操作按钮组 -->
          <div class="space-head">
            <!-- 空间名称、标识徽章与描述 -->
            <div class="space-info">
              <div class="title-line">
                <strong>{{ sp.name }}</strong>
                <code class="slug">{{ sp.slug }}</code>
                <span class="pill">{{ visibilityLabels[sp.visibility] || sp.visibility }}</span>
                <span class="pill">{{ viewLabels[sp.default_view] || sp.default_view }}</span>
                <span class="pill" :class="sp.can_manage ? 'accent' : ''">{{ sp.can_manage ? t('settings.teams.canManage') : t('settings.teams.readOnly') }}</span>
              </div>
              <!-- 可选空间描述文案 -->
              <p v-if="sp.description" class="desc">{{ sp.description }}</p>
            </div>
            <!-- 进入、编辑、成员管理与删除按钮组 -->
            <div class="card-actions">
              <button type="button" class="ghost" @click="enterSpace(sp)">
                <ExternalLink :size="14" />
                {{ t('settings.teams.enterBtn') }}
              </button>
              <button v-if="sp.can_manage" type="button" class="ghost" :class="{ active: editingId === sp.id }" @click="toggleEdit(sp)">
                <Pencil :size="14" />
                {{ editingId === sp.id ? t('common.actions.collapse') : t('common.actions.edit') }}
              </button>
              <button type="button" class="ghost" :class="{ active: expandedSpaceId === sp.id }" @click="openMembers(sp)">
                <Users :size="14" />
                {{ expandedSpaceId === sp.id ? t('settings.teams.collapseMembers') : t('settings.teams.manageMembers') }}
              </button>
              <button v-if="sp.can_manage" type="button" class="ghost danger" @click="removeTeamSpace(sp)">
                <Trash2 :size="14" />
                {{ t('common.actions.delete') }}
              </button>
            </div>
          </div>

          <!-- 团队空间内联编辑表单子面板 -->
          <form v-if="editingId === sp.id && sp.can_manage" class="sub-panel form" @submit.prevent="submitEdit(sp)">
            <!-- 名称与描述输入行 -->
            <div class="form-grid">
              <label>
                {{ t('settings.teams.nameLabel') }}
                <input v-model="editForm.name" required maxlength="80" />
              </label>
              <label>
                {{ t('settings.teams.descShortLabel') }}
                <input v-model="editForm.description" maxlength="200" :placeholder="t('settings.teams.optionalPlaceholder')" />
              </label>
            </div>
            <!-- 可见性与默认视图选择行 -->
            <div class="form-grid">
              <label>
                {{ t('settings.teams.visibilityLabel') }}
                <select v-model="editForm.visibility">
                  <option value="internal">{{ t('settings.teams.visibility.internal') }}</option>
                  <option value="private">{{ t('settings.teams.visibility.private') }}</option>
                  <option value="link">{{ t('settings.teams.visibility.link') }}</option>
                  <option value="public">{{ t('settings.teams.visibility.public') }}</option>
                </select>
              </label>
              <label>
                {{ t('settings.teams.defaultViewLabel') }}
                <select v-model="editForm.default_view">
                  <option value="tech_doc">{{ t('settings.teams.views.tech_doc') }}</option>
                  <option value="rfc">{{ t('settings.teams.views.rfc') }}</option>
                  <option value="faq">{{ t('settings.teams.views.faq') }}</option>
                  <option value="blog">{{ t('settings.teams.views.blog') }}</option>
                  <option value="roadmap">{{ t('settings.teams.views.roadmap') }}</option>
                </select>
              </label>
            </div>
            <!-- 编辑表单取消与保存按钮组 -->
            <div class="actions">
              <button type="button" class="ghost" @click="editingId = null">{{ t('common.actions.cancel') }}</button>
              <button type="submit" class="primary" :disabled="savingEdit">{{ savingEdit ? t('common.actions.saving') : t('settings.teams.saveSettingsBtn') }}</button>
            </div>
          </form>

          <!-- 团队空间成员管理展开子面板 -->
          <div v-if="expandedSpaceId === sp.id" class="sub-panel">
            <!-- 成员分区标题与成员计数 -->
            <div class="member-head">
              <strong>{{ t('settings.teams.membersTitle') }}</strong>
              <span v-if="!memberLoading" class="muted">{{ t('settings.teams.membersCount', { count: members.length }) }}</span>
            </div>
            <!-- 成员管理错态提示横幅 -->
            <p v-if="memberError" class="err-banner">{{ memberError }}</p>

            <!-- 添加新成员工具栏表单（仅具备成员管理权限可见） -->
            <form v-if="sp.can_manage_members" class="add-member-bar" @submit.prevent="submitAddMember(sp)">
              <!-- 候选用户选择框或全部已加入空态提示 -->
              <select v-if="candidates.length" v-model="addUserId" class="grow" :aria-label="t('settings.teams.selectUserAria')">
                <option v-for="u in candidates" :key="u.id" :value="u.id">
                  {{ u.display_name }} (@{{ u.username }} · {{ u.email }})
                </option>
              </select>
              <span v-else class="muted grow">
                {{ t('settings.teams.allUsersJoined') }}
                <RouterLink v-if="auth.isAdmin" class="inline-link" to="/app/settings?section=users">{{ t('settings.teams.inviteLink') }}</RouterLink>
              </span>
              <!-- 新增成员初始角色选择器 -->
              <select v-if="candidates.length" v-model="addRole" :aria-label="t('settings.teams.selectRoleAria')">
                <option value="editor">{{ t('settings.teams.memberRoles.editor') }}</option>
                <option value="admin">{{ t('settings.teams.memberRoles.admin') }}</option>
                <option value="viewer">{{ t('settings.teams.memberRoles.viewer') }}</option>
              </select>
              <!-- 添加成员提交按钮 -->
              <button v-if="candidates.length" type="submit" class="primary" :disabled="addingMember || !addUserId">
                <UserPlus :size="14" />
                {{ addingMember ? t('settings.teams.addingMember') : t('settings.teams.addMemberBtn') }}
              </button>
            </form>

            <!-- 成员列表加载态、空态与列表内容 -->
            <div v-if="memberLoading" class="muted">{{ t('settings.teams.loadingMembers') }}</div>
            <p v-else-if="!members.length" class="muted">{{ t('settings.teams.emptyMembers') }}</p>
            <div v-else class="member-list">
              <!-- 单条成员记录行 -->
              <div v-for="m in members" :key="m.user_id" class="member-row">
                <!-- 成员身份信息与加入日期 -->
                <div class="member-info">
                  <div class="title-line">
                    <strong>{{ m.display_name }}</strong>
                    <span class="muted">@{{ m.username }}</span>
                    <span v-if="m.is_owner" class="pill owner">{{ t('settings.teams.ownerTag') }}</span>
                  </div>
                  <span class="meta">{{ m.email }} · {{ t('settings.teams.joinedAt', { date: formatDate(m.joined_at) }) }}</span>
                </div>
                <!-- 成员角色变更与移除操作组 -->
                <div class="member-actions">
                  <!-- 可管理且非所有者时渲染角色下拉框，否则显示只读徽章 -->
                  <select
                    v-if="sp.can_manage_members && !m.is_owner"
                    :value="m.role"
                    :disabled="updatingMemberId === m.user_id"
                    :aria-label="t('settings.teams.changeRoleAria')"
                    @change="changeMemberRole(sp, m, ($event.target as HTMLSelectElement).value as 'admin' | 'editor' | 'viewer', $event.target as HTMLSelectElement)"
                  >
                    <option value="admin">{{ t('settings.teams.memberRoles.admin') }}</option>
                    <option value="editor">{{ t('settings.teams.memberRoles.editor') }}</option>
                    <option value="viewer">{{ t('settings.teams.memberRoles.viewer') }}</option>
                  </select>
                  <span v-else class="pill">{{ memberRoleLabels[m.role] || m.role }}</span>
                  <!-- 移除成员按钮（所有者不可移除） -->
                  <button
                    v-if="sp.can_manage_members && !m.is_owner"
                    type="button"
                    class="ghost danger"
                    :disabled="updatingMemberId === m.user_id"
                    @click="removeMember(sp, m)"
                  >
                    <Trash2 :size="14" />
                    {{ t('common.actions.remove') }}
                  </button>
                </div>
              </div>
            </div>
          </div>
        </article>
      </div>
    </section>

    <!-- 个人空间列表分区 -->
    <section class="section-block">
      <!-- 分区标题与个人空间数量徽章 -->
      <div class="section-head">
        <h2>{{ t('settings.teams.personalSectionTitle') }}</h2>
        <span class="count-pill">{{ t('settings.teams.spaceCount', { count: spaces.personal.length }) }}</span>
      </div>
      <!-- 个人空间空态与卡片列表 -->
      <div v-if="!spaces.personal.length && !loading" class="card muted">{{ t('settings.teams.emptyPersonal') }}</div>
      <div v-else class="space-list">
        <!-- 单个个人空间卡片 -->
        <article v-for="sp in spaces.personal" :key="sp.id" class="card space-card">
          <!-- 个人空间摘要头部与操作按钮组 -->
          <div class="space-head">
            <!-- 个人空间标识、默认视图与隔离徽章 -->
            <div class="space-info">
              <div class="title-line">
                <Lock :size="14" class="lock-icon" />
                <strong>{{ sp.name }}</strong>
                <code class="slug">{{ sp.slug }}</code>
                <span class="pill">{{ viewLabels[sp.default_view] || sp.default_view }}</span>
                <span class="pill isolated">{{ t('settings.teams.isolatedTag') }}</span>
              </div>
              <!-- 可选个人空间描述文案 -->
              <p v-if="sp.description" class="desc">{{ sp.description }}</p>
            </div>
            <!-- 进入与编辑个人空间按钮组 -->
            <div class="card-actions">
              <button type="button" class="ghost" @click="enterSpace(sp)">
                <ExternalLink :size="14" />
                {{ t('settings.teams.enterBtn') }}
              </button>
              <button type="button" class="ghost" :class="{ active: editingId === sp.id }" @click="toggleEdit(sp)">
                <Pencil :size="14" />
                {{ editingId === sp.id ? t('common.actions.collapse') : t('common.actions.edit') }}
              </button>
            </div>
          </div>

          <!-- 个人空间内联编辑表单子面板 -->
          <form v-if="editingId === sp.id" class="sub-panel form" @submit.prevent="submitEdit(sp)">
            <!-- 名称与默认视图双列输入 -->
            <div class="form-grid">
              <label>
                {{ t('settings.teams.nameLabel') }}
                <input v-model="editForm.name" required maxlength="80" />
              </label>
              <label>
                {{ t('settings.teams.defaultViewLabel') }}
                <select v-model="editForm.default_view">
                  <option value="tech_doc">{{ t('settings.teams.views.tech_doc') }}</option>
                  <option value="rfc">{{ t('settings.teams.views.rfc') }}</option>
                  <option value="faq">{{ t('settings.teams.views.faq') }}</option>
                  <option value="blog">{{ t('settings.teams.views.blog') }}</option>
                  <option value="roadmap">{{ t('settings.teams.views.roadmap') }}</option>
                </select>
              </label>
            </div>
            <!-- 空间描述输入 -->
            <label>
              {{ t('settings.teams.descShortLabel') }}
              <input v-model="editForm.description" maxlength="200" :placeholder="t('settings.teams.optionalPlaceholder')" />
            </label>
            <!-- 编辑表单取消与保存按钮组 -->
            <div class="actions">
              <button type="button" class="ghost" @click="editingId = null">{{ t('common.actions.cancel') }}</button>
              <button type="submit" class="primary" :disabled="savingEdit">{{ savingEdit ? t('common.actions.saving') : t('settings.teams.saveSettingsBtn') }}</button>
            </div>
          </form>
        </article>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* 面板根容器与基础排版布局 */
.panel { display: grid; gap: 18px; }
/* 各区块头部及成员行两端对齐弹性布局 */
.head-row, .section-head, .space-head, .member-head, .member-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
/* 头部、卡片与成员行右侧操作按钮组 */
.head-actions, .card-actions, .member-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
h2 { margin: 0; font-size: 15px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 分区容器与计数胶囊样式 */
.section-block { display: grid; gap: 10px; }
.count-pill { font-size: 11px; color: var(--text-muted); background: var(--bg-elevated); border-radius: 999px; padding: 2px 8px; }
/* 空间列表与通用卡片样式 */
.space-list { display: grid; gap: 10px; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
.card-title strong { font-size: 14px; }
/* 空间/成员左侧信息区（允许窄屏收缩省略） */
.space-info, .member-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
.title-line { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.lock-icon { color: var(--text-muted); flex-shrink: 0; }
.slug { font-size: 11.5px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 4px; padding: 1px 6px; color: var(--text-secondary); }
.desc { margin: 0; font-size: 12.5px; color: var(--text-secondary); }
.meta { font-size: 12px; color: var(--text-muted); }
/* 状态与权限语义徽章样式 */
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); white-space: nowrap; }
.pill.accent { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.pill.owner { background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.pill.isolated { background: var(--accent-warning-soft); color: var(--accent-warning); }
/* 卡片内展开的子面板与表单控件样式 */
.sub-panel { border-top: 1px solid var(--border-subtle); padding-top: 12px; display: grid; gap: 10px; }
.form { display: grid; gap: 12px; }
.form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
input, select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
/* 控件聚焦高亮边框 */
input:focus, select:focus { outline: none; border-color: var(--accent-primary); }
/* 成员添加栏、内联邀请链接与成员列表行样式 */
.add-member-bar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
.grow { flex: 1; min-width: 200px; }
.inline-link { color: var(--accent-primary); text-decoration: none; font-weight: 500; margin-left: 4px; }
.inline-link:hover { text-decoration: underline; }
.member-list { display: grid; gap: 8px; }
.member-row { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 9px; padding: 10px 12px; }
/* 表单底部操作按钮对齐容器 */
.actions { display: flex; justify-content: flex-end; gap: 8px; }
/* 错误与成功通知横幅样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 主按钮与次级按钮（含激活与危险变体）样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.active { border-color: var(--border-strong); background: var(--bg-elevated); }
.ghost.danger { color: var(--accent-danger); }
/* 移动端窄屏响应式布局调整 */
@media (max-width: 640px) {
  .form-grid { grid-template-columns: 1fr; }
  .add-member-bar { flex-direction: column; align-items: stretch; }
  .grow { min-width: 0; width: 100%; }
}
</style>
