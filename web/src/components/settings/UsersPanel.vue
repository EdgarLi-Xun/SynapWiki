<script setup lang="ts">
/**
 * 用户与邀请管理设置面板组件（仅系统管理员可操作）。
 *
 * 负责展示账号与有效邀请统计、切换系统注册策略（受环境变量锁定时只读）、
 * 管理员直建账号、生成与撤销注册邀请链接/邀请码、搜索用户、行内修改用户显示名、
 * 重置用户密码以及调整用户全局系统角色。
 */
// 引入 Vue 响应式与生命周期钩子
import { computed, onMounted, ref } from 'vue'
// 引入国际化文案工具
import { useI18n } from 'vue-i18n'
// 引入用户与邀请管理所需的 Lucide 图标组件
import { Check, Copy, KeyRound, Link2, Lock, Pencil, RefreshCw, Search, Trash2, UserPlus, X } from 'lucide-vue-next'
// 引入统一 API 请求封装与客户端错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入本地化日期与日期时间格式化工具
import { formatDate, formatDateTime } from '../../i18n'
// 引入鉴权状态仓库与注册模式类型
import { useAuthStore, type RegistrationMode } from '../../stores/auth'
// 引入通用确认弹窗与输入弹窗工具
import { confirmDialog, promptDialog } from '../ui/dialog'

/**
 * 系统用户管理列表项视图模型。
 */
type ManagedUser = {
  /** 用户唯一 ID */
  id: string
  /** 用户电子邮箱 */
  email: string
  /** 用户登录名 */
  username: string
  /** 界面展示昵称 */
  display_name: string
  /** 全局系统角色：admin 管理员 / member 成员 / viewer 只读访客 */
  global_role: 'admin' | 'member' | 'viewer'
  /** 账号创建时间 */
  created_at: string
}

/**
 * 注册邀请记录列表项视图模型。
 */
type InviteItem = {
  /** 邀请记录唯一 ID */
  id: string
  /** 邀请码脱敏前缀 */
  token_prefix: string
  /** 受邀人注册后获得的默认角色 */
  role: 'member' | 'viewer'
  /** 创建人用户 ID */
  created_by: string
  /** 创建人展示名称 */
  creator_name: string
  /** 邀请失效时间 */
  expires_at: string
  /** 邀请被使用时间，未使用时为 null */
  consumed_at: string | null
  /** 使用该邀请注册的用户 ID，未使用时为 null */
  consumed_by: string | null
  /** 使用该邀请注册的用户昵称，未使用时为 null */
  consumer_name: string | null
  /** 邀请状态：active 有效 / consumed 已使用 / expired 已过期 */
  status: 'active' | 'consumed' | 'expired'
  /** 邀请记录创建时间 */
  created_at: string
}

/**
 * 生成邀请接口响应模型（含明文邀请码与相对链接）。
 */
type CreatedInvite = {
  /** 邀请记录唯一 ID */
  id: string
  /** 一次性明文邀请码 */
  token: string
  /** 受邀默认角色 */
  role: string
  /** 邀请失效时间 */
  expires_at: string
  /** 相对路径形式的注册邀请 URL */
  invite_url: string
}

/**
 * 系统注册策略设置视图模型。
 */
type AuthSettings = {
  /** 当前生效的注册模式 */
  registration_mode: RegistrationMode
  /** 数据库中保存的注册模式 */
  stored_mode: RegistrationMode
  /** 是否被服务端环境变量（如 DISABLE_REGISTRATION=true）锁定 */
  locked_by_env: boolean
}

// 获取翻译函数 t
const { t } = useI18n()
// 获取鉴权仓库实例
const auth = useAuthStore()

// 系统用户列表
const users = ref<ManagedUser[]>([])
// 注册邀请记录列表
const invites = ref<InviteItem[]>([])
// 当前系统注册策略设置
const authSettings = ref<AuthSettings>({
  // 默认仅限邀请注册
  registration_mode: 'invite_only',
  // 默认存储模式同上
  stored_mode: 'invite_only',
  // 默认未被环境变量锁定
  locked_by_env: false,
})
// 保存注册策略提交中状态
const savingSettings = ref(false)
// 全量数据加载中状态
const loading = ref(false)
// 页面级错误提示文案
const err = ref('')
// 页面级成功提示文案
const notice = ref('')

// 直建用户表单：邮箱
const newUserEmail = ref('')
// 直建用户表单：用户名
const newUserUsername = ref('')
// 直建用户表单：展示昵称
const newUserDisplayName = ref('')
// 直建用户表单：初始密码
const newUserPassword = ref('')
// 直建用户表单：全局角色，默认 member
const newUserRole = ref<'admin' | 'member' | 'viewer'>('member')
// 直建用户提交中状态
const creatingUser = ref(false)

// 用户列表搜索关键词
const searchQuery = ref('')
// 邀请记录状态筛选标签，默认 all
const inviteFilter = ref<'all' | 'active' | 'consumed' | 'expired'>('all')
// 新生成邀请默认分配的角色
const inviteRole = ref<'member' | 'viewer'>('member')
// 新生成邀请有效期选项，默认 7 天（168h）
const inviteExpiry = ref('168h')
// 生成邀请提交中状态
const creatingInvite = ref(false)
// 最近一次成功生成的邀请链接与明文码信息（为空时不展示）
const latestInvite = ref<{ url: string; token: string; expiresAt: string; role: string } | null>(null)

// 当前处于行内编辑显示名态的用户 ID
const editingUserId = ref<string | null>(null)
// 行内编辑中的显示名输入值
const editDisplayName = ref('')
// 正在提交修改（改名/重置密码/改角色）的用户 ID（用于禁用该行操作）
const updatingUserId = ref<string | null>(null)
// 正在撤销的邀请记录 ID（用于禁用该行撤销按钮）
const revokingInviteId = ref<string | null>(null)

// 计算属性：全局角色枚举到国际化显示文案的映射表
const roleLabels = computed<Record<string, string>>(() => ({
  // 系统管理员
  admin: t('settings.roles.admin'),
  // 普通成员
  member: t('settings.roles.member'),
  // 只读访客
  viewer: t('settings.roles.viewer'),
}))

// 计算属性：邀请状态枚举到国际化显示文案的映射表
const inviteStatusLabels = computed<Record<string, string>>(() => ({
  // 有效可用
  active: t('settings.users.inviteStatuses.active'),
  // 已使用
  consumed: t('settings.users.inviteStatuses.consumed'),
  // 已过期
  expired: t('settings.users.inviteStatuses.expired'),
}))

// 计算属性：注册模式枚举到国际化显示文案的映射表
const registrationModeLabels = computed<Record<RegistrationMode, string>>(() => ({
  // 关闭自助注册
  disabled: t('settings.users.registrationModes.disabled'),
  // 仅限邀请注册
  invite_only: t('settings.users.registrationModes.invite_only'),
  // 开放注册
  open: t('settings.users.registrationModes.open'),
}))

// 计算属性：当前管理员账号总数
const adminCount = computed(() => users.value.filter((u) => u.global_role === 'admin').length)
// 计算属性：当前仍有效的邀请链接总数
const activeInviteCount = computed(() => invites.value.filter((i) => i.status === 'active').length)
// 计算属性：系统注册是否被设为禁用状态
const registrationDisabled = computed(() => authSettings.value.registration_mode === 'disabled')

// 计算属性：按展示名、用户名、邮箱不区分大小写过滤后的用户列表
const filteredUsers = computed(() => {
  // 规整搜索词（去空白并转小写）
  const q = searchQuery.value.trim().toLowerCase()
  // 无关键词时返回全量用户
  if (!q) return users.value
  // 按显示名、用户名或邮箱模糊匹配
  return users.value.filter(
    (u) =>
      u.display_name.toLowerCase().includes(q) ||
      u.username.toLowerCase().includes(q) ||
      u.email.toLowerCase().includes(q),
  )
})

// 计算属性：按当前选中的状态筛选标签过滤后的邀请列表
const filteredInvites = computed(() => {
  // all 模式返回全部记录
  if (inviteFilter.value === 'all') return invites.value
  // 仅保留匹配当前状态的邀请记录
  return invites.value.filter((i) => i.status === inviteFilter.value)
})

/**
 * 并行加载用户列表、邀请记录及注册策略设置（仅管理员调用）。
 */
async function loadAll() {
  // 非管理员直接跳过请求
  if (!auth.isAdmin) return
  // 标记进入加载态并清空旧错误
  loading.value = true
  err.value = ''
  try {
    // 并行拉取用户列表、邀请列表与注册策略配置
    const [uList, iList, settings] = await Promise.all([
      api<ManagedUser[]>('/api/v1/users'),
      api<InviteItem[]>('/api/v1/auth/invites'),
      api<AuthSettings>('/api/v1/auth/settings'),
    ])
    // 更新本地用户、邀请与策略状态
    users.value = uList
    invites.value = iList
    authSettings.value = settings
    // 同步全局鉴权仓库里的注册策略状态
    auth.setRegistrationPolicy(settings.registration_mode, settings.locked_by_env)
  } catch (e) {
    // 写入加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.loadFailed')
  } finally {
    // 结束加载态
    loading.value = false
  }
}

/**
 * 复制文本至剪贴板，优先使用 Clipboard API 并在不支持时回退 textarea 方案。
 *
 * @param text 待复制的文本内容
 * @param label 用于提示文案的字段标签名称
 */
async function copyText(text: string, label: string) {
  // 复制前清空旧提示
  notice.value = ''
  err.value = ''
  try {
    // 优先使用现代异步剪贴板 API
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      // 回退方案：创建隐藏临时 textarea 执行 execCommand 复制
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    // 提示复制成功
    notice.value = t('settings.users.notices.copied', { label })
  } catch {
    // 提示复制失败
    err.value = t('settings.users.notices.copyFailed', { label })
  }
}

/**
 * 更新系统注册模式；切换到关闭或开放模式前弹出风险确认对话框。
 *
 * @param nextMode 目标注册模式
 */
async function updateRegistrationMode(nextMode: RegistrationMode) {
  // 受环境变量锁定或未发生模式变化时直接返回
  if (authSettings.value.locked_by_env || authSettings.value.registration_mode === nextMode) return
  // 切换至关闭注册前要求二次确认
  if (nextMode === 'disabled') {
    const confirmed = await confirmDialog({
      title: t('settings.users.notices.disableRegTitle'),
      message: t('settings.users.notices.disableRegMsg'),
      detail: t('settings.users.notices.disableRegDetail'),
      confirmText: t('settings.users.notices.disableRegConfirm'),
      tone: 'warning',
    })
    // 用户取消时放弃变更
    if (!confirmed) return
  } else if (nextMode === 'open') {
    // 切换至开放注册前要求二次确认
    const confirmed = await confirmDialog({
      title: t('settings.users.notices.openRegTitle'),
      message: t('settings.users.notices.openRegMsg'),
      detail: t('settings.users.notices.openRegDetail'),
      confirmText: t('settings.users.notices.openRegConfirm'),
      tone: 'warning',
    })
    // 用户取消时放弃变更
    if (!confirmed) return
  }
  // 进入保存中状态并清空旧提示
  savingSettings.value = true
  err.value = ''
  notice.value = ''
  try {
    // 调用更新注册策略接口
    const updated = await api<AuthSettings>('/api/v1/auth/settings', {
      method: 'PATCH',
      body: JSON.stringify({ registration_mode: nextMode }),
    })
    // 更新本地与全局仓库中的注册策略
    authSettings.value = updated
    auth.setRegistrationPolicy(updated.registration_mode, updated.locked_by_env)
    // 根据最新生效模式显示对应成功提示
    notice.value = updated.registration_mode === 'disabled'
      ? t('settings.users.notices.regDisabled')
      : updated.registration_mode === 'open'
        ? t('settings.users.notices.regOpen')
        : t('settings.users.notices.regInviteOnly')
  } catch (e) {
    // 写入策略更新失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.regUpdateFailed')
  } finally {
    // 结束保存中状态
    savingSettings.value = false
  }
}

/**
 * 管理员直接创建新用户账号，成功后清空表单并刷新用户列表。
 */
async function createUser() {
  // 进入提交中状态并清空旧提示
  creatingUser.value = true
  err.value = ''
  notice.value = ''
  try {
    // 调用直建用户接口
    const created = await api<ManagedUser>('/api/v1/users', {
      method: 'POST',
      body: JSON.stringify({
        // 去除邮箱首尾空白
        email: newUserEmail.value.trim(),
        // 去除用户名首尾空白
        username: newUserUsername.value.trim(),
        // 去除展示昵称首尾空白
        display_name: newUserDisplayName.value.trim(),
        // 原样传递初始密码
        password: newUserPassword.value,
        // 传递初始全局角色
        global_role: newUserRole.value,
      }),
    })
    // 创建成功后重置全部表单字段
    newUserEmail.value = ''
    newUserUsername.value = ''
    newUserDisplayName.value = ''
    newUserPassword.value = ''
    newUserRole.value = 'member'
    // 显示新用户创建成功提示
    notice.value = t('settings.users.notices.userCreated', {
      displayName: created.display_name,
      username: created.username,
    })
    // 重新拉取用户列表以同步最新数据
    users.value = await api<ManagedUser[]>('/api/v1/users')
  } catch (e) {
    // 写入创建失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.createUserFailed')
  } finally {
    // 结束提交中状态
    creatingUser.value = false
  }
}

/**
 * 生成新的注册邀请链接与邀请码，并在结果框中展示完整 URL。
 */
async function createInvite() {
  // 进入生成中状态并清空旧提示
  creatingInvite.value = true
  err.value = ''
  notice.value = ''
  try {
    // 调用生成邀请接口
    const res = await api<CreatedInvite>('/api/v1/auth/invites', {
      method: 'POST',
      body: JSON.stringify({ role: inviteRole.value, expires_in: inviteExpiry.value }),
    })
    // 拼接当前站点 origin 得到可分享的完整邀请地址
    latestInvite.value = {
      url: `${window.location.origin}${res.invite_url}`,
      token: res.token,
      expiresAt: res.expires_at,
      role: res.role,
    }
    // 显示邀请创建成功提示
    notice.value = t('settings.users.notices.inviteCreated')
    // 刷新邀请记录列表
    invites.value = await api<InviteItem[]>('/api/v1/auth/invites')
  } catch (e) {
    // 写入生成失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.createInviteFailed')
  } finally {
    // 结束生成中状态
    creatingInvite.value = false
  }
}

/**
 * 二次确认后撤销指定的有效邀请记录并刷新邀请列表。
 *
 * @param item 待撤销的邀请记录
 */
async function revokeInvite(item: InviteItem) {
  // 弹出危险操作确认弹窗
  const confirmed = await confirmDialog({
    title: t('settings.users.notices.revokeInviteTitle'),
    message: t('settings.users.notices.revokeInviteMsg', { prefix: item.token_prefix }),
    detail: t('settings.users.notices.revokeInviteDetail'),
    confirmText: t('settings.users.notices.revokeInviteConfirm'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!confirmed) return
  // 标记该邀请正在撤销并清空旧提示
  revokingInviteId.value = item.id
  err.value = ''
  notice.value = ''
  try {
    // 调用撤销邀请接口
    await api(`/api/v1/auth/invites/${item.id}`, { method: 'DELETE' })
    // 显示撤销成功提示
    notice.value = t('settings.users.notices.inviteRevoked')
    // 重新拉取邀请记录列表
    invites.value = await api<InviteItem[]>('/api/v1/auth/invites')
  } catch (e) {
    // 写入撤销失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.revokeInviteFailed')
  } finally {
    // 解除该邀请行按钮禁用
    revokingInviteId.value = null
  }
}

/**
 * 进入指定用户的显示名行内编辑态并回填原名称。
 *
 * @param user 目标用户对象
 */
function startEditName(user: ManagedUser) {
  // 记录正在编辑的用户 ID
  editingUserId.value = user.id
  // 回填当前显示名
  editDisplayName.value = user.display_name
}

/**
 * 退出显示名行内编辑态并清空草稿值。
 */
function cancelEditName() {
  // 清除编辑中用户 ID 与草稿内容
  editingUserId.value = null
  editDisplayName.value = ''
}

/**
 * 保存指定用户修改后的显示名，若修改的是当前登录用户则同步刷新会话资料。
 *
 * @param user 目标用户对象
 */
async function saveDisplayName(user: ManagedUser) {
  // 去除首尾空白
  const next = editDisplayName.value.trim()
  // 校验新显示名非空
  if (!next) {
    err.value = t('settings.users.notices.displayNameEmpty')
    return
  }
  // 标记该用户正在更新并清空旧提示
  updatingUserId.value = user.id
  err.value = ''
  notice.value = ''
  try {
    // 调用更新用户资料接口
    const updated = await api<ManagedUser>(`/api/v1/users/${user.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ display_name: next }),
    })
    // 在本地列表中原地替换更新后的用户项
    users.value = users.value.map((item) => (item.id === user.id ? updated : item))
    // 若编辑的是当前登录用户本人则刷新全局用户信息
    if (auth.user?.id === user.id) {
      await auth.fetchMe()
    }
    // 退出编辑态
    cancelEditName()
    // 显示修改成功提示
    notice.value = t('settings.users.notices.displayNameUpdated', { name: updated.display_name })
  } catch (e) {
    // 写入更新失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.updateDisplayNameFailed')
  } finally {
    // 解除该用户行的禁用状态
    updatingUserId.value = null
  }
}

/**
 * 弹出输入对话框并校验新密码长度后重置指定用户密码。
 *
 * @param user 目标用户对象
 */
async function resetUserPassword(user: ManagedUser) {
  // 弹出带校验规则的密码输入弹窗
  const nextPassword = await promptDialog({
    title: t('settings.users.notices.resetPwdTitle'),
    message: t('settings.users.notices.resetPwdMsg', {
      displayName: user.display_name,
      username: user.username,
    }),
    label: t('settings.users.notices.resetPwdLabel'),
    placeholder: t('settings.users.notices.resetPwdPlaceholder'),
    confirmText: t('settings.users.notices.resetPwdConfirm'),
    tone: 'warning',
    validate: (val) => {
      // 校验新密码长度须在 8 至 128 位之间
      if (val.length < 8 || val.length > 128) return t('settings.users.notices.resetPwdLengthErr')
      return null
    },
  })
  // 用户取消或未输入时直接返回
  if (!nextPassword) return
  // 标记该用户正在处理并清空旧提示
  updatingUserId.value = user.id
  err.value = ''
  notice.value = ''
  try {
    // 调用管理员重置密码接口
    await api(`/api/v1/users/${user.id}/reset-password`, {
      method: 'POST',
      body: JSON.stringify({ new_password: nextPassword }),
    })
    // 显示密码重置成功提示
    notice.value = t('settings.users.notices.resetPwdDone', { name: user.display_name })
  } catch (e) {
    // 写入密码重置失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.resetPwdFailed')
  } finally {
    // 解除该用户行的禁用状态
    updatingUserId.value = null
  }
}

/**
 * 变更指定用户的全局系统角色；管理员降级自身前弹窗确认，失败或取消时回滚下拉框值。
 *
 * @param user 目标用户对象
 * @param nextRole 目标全局角色
 * @param target 触发变更的原生 select 元素（用于取消或失败时回滚）
 */
async function changeRole(user: ManagedUser, nextRole: 'admin' | 'member' | 'viewer', target?: HTMLSelectElement) {
  // 角色未改变时跳过请求
  if (user.global_role === nextRole) return
  // 管理员降级自己时要求二次风险确认
  if (user.id === auth.user?.id && nextRole !== 'admin') {
    const confirmed = await confirmDialog({
      title: t('settings.users.notices.selfRoleTitle'),
      message: t('settings.users.notices.selfRoleMsg', { role: roleLabels.value[nextRole] }),
      detail: t('settings.users.notices.selfRoleDetail'),
      confirmText: t('settings.users.notices.selfRoleConfirm'),
      tone: 'warning',
    })
    // 用户取消时回滚 select 控件值并终止
    if (!confirmed) {
      if (target) target.value = user.global_role
      return
    }
  }
  // 标记该用户正在更新并清空旧提示
  updatingUserId.value = user.id
  err.value = ''
  notice.value = ''
  try {
    // 调用更新用户全局角色接口
    const updated = await api<ManagedUser>(`/api/v1/users/${user.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ global_role: nextRole }),
    })
    // 更新本地用户列表中对应记录
    users.value = users.value.map((item) => (item.id === user.id ? updated : item))
    // 显示角色变更成功提示
    notice.value = t('settings.users.notices.roleUpdated', {
      name: updated.display_name,
      role: roleLabels.value[nextRole],
    })
    // 若修改的是当前登录用户则刷新会话权限
    if (auth.user?.id === user.id) {
      await auth.fetchMe()
    }
  } catch (e) {
    // 失败时将下拉框回滚为原角色
    if (target) target.value = user.global_role
    // 写入角色变更失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.users.notices.changeRoleFailed')
  } finally {
    // 解除该用户行的禁用状态
    updatingUserId.value = null
  }
}

// 组件挂载时加载用户、邀请与注册策略数据
onMounted(() => void loadAll())
</script>

<template>
  <!-- 用户与邀请管理主面板 -->
  <div class="panel">
    <!-- 顶部标题与管理员刷新按钮区 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.users.title') }}</h1>
        <p class="muted">{{ t('settings.users.subtitle') }}</p>
      </div>
      <!-- 仅管理员可见的刷新按钮 -->
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="loadAll">
        <RefreshCw :size="14" />
        {{ t('common.actions.refresh') }}
      </button>
    </div>

    <!-- 非管理员无权访问提示与管理员主内容分支 -->
    <p v-if="!auth.isAdmin" class="info-banner">{{ t('settings.users.adminOnly') }}</p>
    <template v-else>
      <!-- 错误提示横幅 -->
      <p v-if="err" class="err-banner">{{ err }}</p>
      <!-- 成功提示横幅 -->
      <p v-if="notice" class="ok-banner">{{ notice }}</p>

      <!-- 核心统计概览卡片网格 -->
      <section class="stats-grid" :aria-label="t('settings.users.statsAria')">
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.users.statUsers') }}</span>
          <strong class="stat-val">{{ users.length }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.users.statAdmins') }}</span>
          <strong class="stat-val">{{ adminCount }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">{{ t('settings.users.statActiveInvites') }}</span>
          <strong class="stat-val">{{ activeInviteCount }}</strong>
        </div>
      </section>

      <!-- 系统注册策略配置卡片 -->
      <section class="card">
        <!-- 标题、当前模式徽章与环境变量锁定标签 -->
        <div class="section-head">
          <strong>{{ t('settings.users.policyTitle') }}</strong>
          <div class="title-line">
            <span class="pill" :class="`mode-${authSettings.registration_mode}`">
              {{ registrationModeLabels[authSettings.registration_mode] }}
            </span>
            <span v-if="authSettings.locked_by_env" class="pill locked">
              <Lock :size="11" />
              {{ t('settings.users.lockedByEnv') }}
            </span>
          </div>
        </div>
        <p class="muted">{{ t('settings.users.policyDesc') }}</p>
        <!-- 受环境变量锁定时的提示横幅 -->
        <p v-if="authSettings.locked_by_env" class="info-banner">
          {{ t('settings.users.lockedNoticePrefix') }} <code>DISABLE_REGISTRATION=true</code> {{ t('settings.users.lockedNoticeSuffix') }}
        </p>
        <!-- 三种注册模式切换按钮网格 -->
        <div class="mode-grid">
          <button
            type="button"
            class="mode-card"
            :class="{ active: authSettings.registration_mode === 'disabled' }"
            :disabled="savingSettings || authSettings.locked_by_env"
            @click="updateRegistrationMode('disabled')"
          >
            <strong>{{ t('settings.users.modeCards.disabledTitle') }}</strong>
            <span>{{ t('settings.users.modeCards.disabledDesc') }}</span>
          </button>
          <button
            type="button"
            class="mode-card"
            :class="{ active: authSettings.registration_mode === 'invite_only' }"
            :disabled="savingSettings || authSettings.locked_by_env"
            @click="updateRegistrationMode('invite_only')"
          >
            <strong>{{ t('settings.users.modeCards.inviteTitle') }}</strong>
            <span>{{ t('settings.users.modeCards.inviteDesc') }}</span>
          </button>
          <button
            type="button"
            class="mode-card"
            :class="{ active: authSettings.registration_mode === 'open' }"
            :disabled="savingSettings || authSettings.locked_by_env"
            @click="updateRegistrationMode('open')"
          >
            <strong>{{ t('settings.users.modeCards.openTitle') }}</strong>
            <span>{{ t('settings.users.modeCards.openDesc') }}</span>
          </button>
        </div>
      </section>

      <!-- 管理员直建用户表单卡片 -->
      <section class="card">
        <strong>{{ t('settings.users.createUserTitle') }}</strong>
        <p class="muted">{{ t('settings.users.createUserDesc') }}</p>
        <!-- 直建用户双列表单 -->
        <form class="create-user-form" @submit.prevent="createUser">
          <label>
            {{ t('settings.users.emailLabel') }}
            <input v-model="newUserEmail" type="email" :placeholder="t('settings.users.emailPlaceholder')" required />
          </label>
          <label>
            {{ t('settings.users.usernameLabel') }}
            <input v-model="newUserUsername" minlength="3" maxlength="64" placeholder="alice" required />
          </label>
          <label>
            {{ t('settings.users.displayNameLabel') }}
            <input v-model="newUserDisplayName" maxlength="80" placeholder="Alice" required />
          </label>
          <label>
            {{ t('settings.users.initPasswordLabel') }}
            <input v-model="newUserPassword" type="password" minlength="8" maxlength="128" autocomplete="new-password" required />
          </label>
          <label>
            {{ t('settings.users.globalRoleLabel') }}
            <select v-model="newUserRole">
              <option value="member">{{ t('settings.users.roleOptionMember') }}</option>
              <option value="viewer">{{ t('settings.users.roleOptionViewer') }}</option>
              <option value="admin">{{ t('settings.users.roleOptionAdmin') }}</option>
            </select>
          </label>
          <!-- 提交创建用户按钮 -->
          <div class="form-submit-cell">
            <button type="submit" class="primary" :disabled="creatingUser">
              <UserPlus :size="14" />
              {{ creatingUser ? t('common.actions.creating') : t('settings.users.createUserBtn') }}
            </button>
          </div>
        </form>
      </section>

      <!-- 生成注册邀请卡片 -->
      <section class="card">
        <strong>{{ t('settings.users.inviteTitle') }}</strong>
        <!-- 注册已关闭时提示新邀请暂不可用 -->
        <p v-if="registrationDisabled" class="info-banner">
          {{ t('settings.users.inviteDisabledHint') }}
        </p>
        <!-- 邀请角色、有效期与生成按钮表单 -->
        <form class="invite-form" @submit.prevent="createInvite">
          <label>
            {{ t('settings.users.inviteRoleLabel') }}
            <select v-model="inviteRole">
              <option value="member">{{ t('settings.users.roleOptionMember') }}</option>
              <option value="viewer">{{ t('settings.users.roleOptionViewer') }}</option>
            </select>
          </label>
          <label>
            {{ t('settings.users.inviteExpiryLabel') }}
            <select v-model="inviteExpiry">
              <option value="24h">{{ t('settings.users.expiry24h') }}</option>
              <option value="168h">{{ t('settings.users.expiry7d') }}</option>
              <option value="720h">{{ t('settings.users.expiry30d') }}</option>
            </select>
          </label>
          <button type="submit" class="primary" :disabled="creatingInvite">
            <Link2 :size="14" />
            {{ creatingInvite ? t('settings.users.generatingInvite') : t('settings.users.generateInviteBtn') }}
          </button>
        </form>

        <!-- 最新生成的邀请链接与邀请码复制面板 -->
        <div v-if="latestInvite" class="generated-box">
          <div class="gen-head">
            <strong>{{ t('settings.users.generatedInviteHead', { role: roleLabels[latestInvite.role] || latestInvite.role, expiresAt: formatDateTime(latestInvite.expiresAt) }) }}</strong>
          </div>
          <!-- 完整邀请 URL 与复制链接/复制码按钮组 -->
          <div class="copy-row">
            <code>{{ latestInvite.url }}</code>
            <button type="button" class="ghost" @click="copyText(latestInvite.url, t('settings.users.inviteLinkLabel'))">
              <Copy :size="14" />
              {{ t('settings.users.copyInviteUrl') }}
            </button>
            <button type="button" class="ghost" @click="copyText(latestInvite.token, t('settings.users.inviteTokenLabel'))">
              <Copy :size="14" />
              {{ t('settings.users.copyInviteCode') }}
            </button>
          </div>
        </div>
      </section>

      <!-- 邀请记录列表卡片 -->
      <section class="card">
        <!-- 标题与状态筛选胶囊按钮组 -->
        <div class="section-head">
          <strong>{{ t('settings.users.inviteRecordsTitle') }}</strong>
          <div class="filter-bar">
            <button
              v-for="tab in (['all', 'active', 'consumed', 'expired'] as const)"
              :key="tab"
              type="button"
              class="filter-pill"
              :class="{ active: inviteFilter === tab }"
              @click="inviteFilter = tab"
            >
              {{ tab === 'all' ? t('common.actions.all') : inviteStatusLabels[tab] }}
            </button>
          </div>
        </div>
        <!-- 邀请记录加载态、空态与列表内容 -->
        <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
        <p v-else-if="!filteredInvites.length" class="muted">{{ t('settings.users.emptyInvites') }}</p>
        <div v-else class="item-list">
          <!-- 单条邀请记录行 -->
          <div v-for="item in filteredInvites" :key="item.id" class="list-row">
            <!-- 邀请前缀、角色状态徽章及时间元信息 -->
            <div class="row-info">
              <div class="title-line">
                <code>{{ item.token_prefix }}…</code>
                <span class="pill">{{ roleLabels[item.role] || item.role }}</span>
                <span class="pill" :class="`status-${item.status}`">{{ inviteStatusLabels[item.status] }}</span>
              </div>
              <span class="meta">
                {{ t('settings.users.inviteMeta', { creator: item.creator_name, createdAt: formatDateTime(item.created_at), expiresAt: formatDateTime(item.expires_at) }) }}
                <!-- 已被消费时追加显示使用人名称 -->
                <template v-if="item.consumer_name"> · {{ t('settings.users.inviteConsumer', { consumer: item.consumer_name }) }}</template>
              </span>
            </div>
            <!-- 仅有效邀请显示撤销按钮 -->
            <button
              v-if="item.status === 'active'"
              type="button"
              class="ghost danger"
              :disabled="revokingInviteId === item.id"
              @click="revokeInvite(item)"
            >
              <Trash2 :size="14" />
              {{ t('settings.users.revokeBtn') }}
            </button>
          </div>
        </div>
      </section>

      <!-- 用户管理列表卡片 -->
      <section class="card">
        <!-- 标题与用户搜索输入框 -->
        <div class="section-head">
          <strong>{{ t('settings.users.usersListTitle') }}</strong>
          <label class="search-box">
            <Search :size="14" />
            <input v-model="searchQuery" :placeholder="t('settings.users.searchPlaceholder')" />
          </label>
        </div>
        <!-- 用户列表加载态、空态与列表内容 -->
        <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
        <p v-else-if="!filteredUsers.length" class="muted">{{ t('settings.users.emptyUsers') }}</p>
        <div v-else class="item-list">
          <!-- 单个用户行 -->
          <div v-for="u in filteredUsers" :key="u.id" class="list-row">
            <!-- 用户身份信息与行内改名区域 -->
            <div class="row-info">
              <!-- 行内编辑显示名表单态与常规展示态切换 -->
              <div v-if="editingUserId === u.id" class="inline-edit">
                <input v-model="editDisplayName" maxlength="80" :aria-label="t('settings.users.editDisplayNameAria')" @keyup.enter="saveDisplayName(u)" />
                <button type="button" class="ghost" :disabled="updatingUserId === u.id" @click="saveDisplayName(u)">
                  <Check :size="14" />
                  {{ t('common.actions.save') }}
                </button>
                <button type="button" class="ghost" @click="cancelEditName">
                  <X :size="14" />
                  {{ t('common.actions.cancel') }}
                </button>
              </div>
              <div v-else class="title-line">
                <strong>{{ u.display_name }}</strong>
                <span class="muted">@{{ u.username }}</span>
                <span v-if="u.id === auth.user?.id" class="pill self">{{ t('settings.users.selfBadge') }}</span>
                <button type="button" class="icon-btn" :title="t('settings.users.editDisplayNameAria')" :aria-label="t('settings.users.editDisplayNameAria')" @click="startEditName(u)">
                  <Pencil :size="13" />
                </button>
              </div>
              <span class="meta">{{ t('settings.users.userMeta', { email: u.email, date: formatDate(u.created_at) }) }}</span>
            </div>
            <!-- 重置密码与全局角色切换按钮组 -->
            <div class="row-actions">
              <button
                type="button"
                class="ghost"
                :disabled="updatingUserId === u.id"
                :title="t('settings.users.resetPwdTitle')"
                @click="resetUserPassword(u)"
              >
                <KeyRound :size="13" />
                {{ t('settings.users.resetPwdBtn') }}
              </button>
              <select
                :value="u.global_role"
                :disabled="updatingUserId === u.id"
                :aria-label="t('settings.users.changeRoleAria')"
                @change="changeRole(u, ($event.target as HTMLSelectElement).value as 'admin' | 'member' | 'viewer', $event.target as HTMLSelectElement)"
              >
                <option value="admin">{{ t('settings.roles.admin') }}</option>
                <option value="member">{{ t('settings.roles.member') }}</option>
                <option value="viewer">{{ t('settings.roles.viewer') }}</option>
              </select>
            </div>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
/* 面板根容器与通用两端对齐布局 */
.panel { display: grid; gap: 16px; }
.head-row, .section-head, .list-row, .copy-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 顶部统计概览卡片网格 */
.stats-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.stat-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px 14px; display: grid; gap: 4px; }
.stat-label { font-size: 12px; color: var(--text-muted); }
/* 使用等宽数字对齐统计数值 */
.stat-val { font-size: 22px; font-variant-numeric: tabular-nums; }
/* 通用设置卡片容器 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
/* 注册策略模式选择卡片网格与激活/禁用态 */
.mode-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.mode-card {
  display: grid; gap: 4px; text-align: left;
  border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary);
  border-radius: 10px; padding: 12px; cursor: pointer; font-size: 13px;
}
.mode-card span { font-size: 12px; color: var(--text-muted); line-height: 1.5; }
.mode-card:hover:not(:disabled) { border-color: var(--border-strong); }
.mode-card.active { border-color: var(--accent-primary); background: var(--accent-soft); box-shadow: inset 0 0 0 1px var(--accent-primary); }
.mode-card:disabled { opacity: 0.65; cursor: not-allowed; }
/* 直建用户表单与生成邀请表单布局 */
.create-user-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; align-items: flex-end; }
.create-user-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
.form-submit-cell { display: flex; align-items: flex-end; justify-content: flex-start; }
.invite-form { display: flex; flex-wrap: wrap; gap: 12px; align-items: flex-end; }
.invite-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); min-width: 210px; flex: 1; }
/* 通用输入与下拉控件样式 */
input, select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
input:focus, select:focus { outline: none; border-color: var(--accent-primary); }
/* 新生成的邀请链接展示框样式 */
.generated-box { border: 1px solid var(--accent-success); background: var(--accent-success-soft); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.gen-head strong { font-size: 12.5px; color: var(--accent-success); }
.copy-row code { flex: 1; min-width: 200px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 7px 10px; font-size: 12px; word-break: break-all; }
/* 邀请筛选胶囊栏与用户搜索框样式 */
.filter-bar { display: flex; flex-wrap: wrap; gap: 6px; }
.filter-pill { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-secondary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
.filter-pill.active { border-color: var(--border-strong); background: var(--bg-elevated); color: var(--text-primary); font-weight: 600; }
.search-box { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 8px; padding: 0 10px; color: var(--text-muted); min-width: 240px; }
.search-box:focus-within { border-color: var(--accent-primary); }
.search-box input { border: 0; padding: 6px 0; background: transparent; width: 100%; }
/* 邀请记录与用户列表行样式 */
.item-list { display: grid; gap: 8px; }
.list-row { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 9px; padding: 10px 12px; }
.row-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
.row-actions, .inline-edit { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.title-line { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.title-line code { font-size: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); padding: 1px 6px; border-radius: 4px; }
.meta { font-size: 12px; color: var(--text-muted); }
/* 角色、邀请状态与注册模式语义徽章 */
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); white-space: nowrap; }
.pill.self { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.pill.status-active { background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.pill.status-consumed { background: var(--accent-soft); color: var(--accent-primary); }
.pill.status-expired { background: var(--bg-elevated); color: var(--text-muted); }
.pill.status-disabled, .pill.mode-disabled { background: var(--accent-warning-soft); color: var(--accent-warning); font-weight: 600; }
.pill.mode-invite_only { background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.pill.mode-open { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.pill.locked { display: inline-flex; align-items: center; gap: 4px; background: var(--bg-elevated); color: var(--text-primary); font-weight: 600; }
/* 行内编辑图标按钮样式 */
.icon-btn { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: 3px; border-radius: 5px; display: inline-flex; align-items: center; }
.icon-btn:hover { color: var(--text-primary); background: var(--bg-elevated); }
/* 信息、错误与成功通知横幅样式 */
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 主按钮与次级/危险按钮样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: var(--accent-danger); }
/* 移动端窄屏响应式布局调整 */
@media (max-width: 640px) {
  .stats-grid, .mode-grid, .create-user-form { grid-template-columns: 1fr; }
  .invite-form label { min-width: 0; width: 100%; }
  .search-box { width: 100%; min-width: 0; }
}
</style>
