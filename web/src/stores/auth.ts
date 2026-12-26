/**
 * 认证与系统引导状态 Store：维护当前登录用户、数据库配置与初始化状态、注册策略及认证相关操作。
 */
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import { useThemeStore } from './theme'
import { useLocaleStore } from './locale'
import { tr } from '../i18n'

/**
 * 当前已认证用户信息结构。
 */
export type AuthUser = {
  /** 用户唯一标识 */
  id: string
  /** 用户电子邮箱 */
  email: string
  /** 登录用户名 */
  username: string
  /** 界面展示昵称 */
  display_name: string
  /** 头像地址，未设置时为空或 null */
  avatar_url?: string | null
  /** 全局角色（例如 'admin' 或普通成员角色） */
  global_role: string
  /** 用户个性化偏好配置对象（含主题、语言等） */
  preferences: Record<string, unknown>
}

/**
 * 系统注册模式：disabled 关闭注册，invite_only 仅限邀请，open 开放注册。
 */
export type RegistrationMode = 'disabled' | 'invite_only' | 'open'

/**
 * 后端返回的首次部署与初始化状态响应结构。
 */
export type SetupStatus = {
  /** 数据库连接是否已配置 */
  db_configured: boolean
  /** 数据库配置来源：env 环境变量、file 配置文件、none 未配置 */
  db_source: 'env' | 'file' | 'none'
  /** 系统是否已完成初始化（建表及创建初始管理员） */
  initialized: boolean
  /** 执行初始化接口是否必须提供安装令牌 */
  setup_token_required: boolean
  /** 当前生效的注册模式，可选 */
  registration_mode?: RegistrationMode
  /** 注册模式是否被服务端配置锁定而不可在界面修改，可选 */
  registration_locked?: boolean
  /** 后端返回的应用版本号，可选 */
  app_version?: string
}

/**
 * 认证与引导状态管理 Store。
 */
export const useAuthStore = defineStore('auth', () => {
  // 当前登录用户对象，未登录时为 null
  const user = ref<AuthUser | null>(null)
  // 系统是否已初始化，未知状态（尚未请求）为 null
  const initialized = ref<boolean | null>(null)
  // 数据库是否已配置，未知状态为 null
  const dbConfigured = ref<boolean | null>(null)
  // 数据库配置来源，默认 'none'
  const dbSource = ref<SetupStatus['db_source']>('none')
  // 初始化流程是否需要校验 setup token
  const setupTokenRequired = ref(false)
  // 注册模式，默认仅限邀请
  const registrationMode = ref<RegistrationMode>('invite_only')
  // 注册策略是否被锁定
  const registrationLocked = ref(false)
  // 后端返回的应用原始版本字符串
  const appVersion = ref('')
  // 引导检测失败时的本地化错误提示文本
  const bootstrapError = ref('')
  // 是否已完成首轮 bootstrap 引导检测
  const ready = ref(false)

  // 是否已登录
  const isAuthenticated = computed(() => user.value !== null)
  // 当前用户是否为全局管理员
  const isAdmin = computed(() => user.value?.global_role === 'admin')
  // 当前是否关闭用户注册
  const isRegistrationDisabled = computed(() => registrationMode.value === 'disabled')
  // 当前是否开放自由注册
  const isOpenRegistration = computed(() => registrationMode.value === 'open')
  // 无引导错误且数据库未配置或系统未初始化时，判定为需要进入 /setup 向导
  const needsSetup = computed(() => !bootstrapError.value && (dbConfigured.value === false || initialized.value === false))
  // 规范化后的应用版本展示文本（为空则返回空串，否则统一补齐 'v' 前缀）
  const appVersionLabel = computed(() => {
    // 去除首尾空白字符
    const v = appVersion.value.trim()
    // 未提供版本号时返回空字符串
    if (!v) return ''
    // 已有 'v' 前缀则原样返回，否则补加 'v'
    return v.startsWith('v') ? v : `v${v}`
  })

  /**
   * 拉取系统初始化状态并同步到 Store 字段。
   */
  async function loadSetupStatus() {
    // 请求后端初始化状态接口
    const data = await api<SetupStatus>('/api/v1/setup/status')
    // 同步数据库配置状态与来源
    dbConfigured.value = data.db_configured
    dbSource.value = data.db_source
    // 同步系统初始化完成标志与安装令牌要求
    initialized.value = data.initialized
    setupTokenRequired.value = data.setup_token_required
    // 仅接受合法枚举值，其余缺省或未知值回退为 invite_only
    if (data.registration_mode === 'disabled' || data.registration_mode === 'open') {
      registrationMode.value = data.registration_mode
    } else {
      registrationMode.value = 'invite_only'
    }
    // 同步注册策略锁定状态
    registrationLocked.value = Boolean(data.registration_locked)
    // 保存去除首尾空白后的版本号，缺省为空串
    appVersion.value = data.app_version?.trim() ?? ''
    // 请求成功则清除此前的引导错误
    bootstrapError.value = ''
    // 返回完整响应数据供调用方继续使用
    return data
  }

  /**
   * 更新内存中的注册策略状态（例如管理员在设置页修改注册模式后调用）。
   */
  function setRegistrationPolicy(mode: RegistrationMode, locked = registrationLocked.value) {
    // 写入最新注册模式
    registrationMode.value = mode
    // 写入最新锁定状态（未传入时保留当前值）
    registrationLocked.value = locked
  }

  /**
   * 获取当前会话对应的用户信息，并同步其主题与语言偏好；失败时清空登录态。
   */
  async function fetchMe() {
    try {
      // 调用当前用户信息接口
      user.value = await api<AuthUser>('/api/v1/users/me')
      // 根据用户偏好恢复主题配置
      useThemeStore().hydrateFromPreferences(user.value.preferences)
      // 根据用户偏好恢复界面语言配置
      useLocaleStore().hydrateFromPreferences(user.value.preferences)
    } catch {
      // 会话失效或请求失败时将用户置空
      user.value = null
    }
  }

  /**
   * 应用启动引导流程：先检查系统初始化状态，若已初始化则尝试恢复当前用户会话。
   */
  async function bootstrap() {
    try {
      // 加载数据库与初始化状态
      await loadSetupStatus()
      // 仅在系统已完成初始化后才请求当前用户信息
      if (initialized.value) {
        await fetchMe()
      }
    } catch {
      // 网络或服务不可用时保留 bootstrapError，避免误判为未初始化跳转 /setup。
      bootstrapError.value = tr('common.auth.bootstrapError')
      // 异常情况下清空当前用户状态
      user.value = null
    }
    // 无论成功或失败均标记引导流程已结束，放行路由守卫
    ready.value = true
  }

  /**
   * 执行账号密码登录，并更新认证状态及个人主题/语言偏好。
   */
  async function login(username: string, password: string) {
    // 提交登录凭证
    const data = await api<{ user: AuthUser }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    })
    // 写入登录用户信息并标记系统处于已初始化且已配置数据库状态
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    // 清除可能残留的引导错误信息
    bootstrapError.value = ''
    // 从用户偏好恢复主题配置
    useThemeStore().hydrateFromPreferences(data.user.preferences)
    // 从用户偏好恢复语言配置
    useLocaleStore().hydrateFromPreferences(data.user.preferences)
  }

  /**
   * 执行用户注册并在成功后自动建立登录态、同步个人偏好。
   */
  async function register(payload: Record<string, string>) {
    // 提交注册表单载荷
    const data = await api<{ user: AuthUser }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    // 保存新注册用户信息并更新系统可用状态
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    // 清除可能残留的引导错误
    bootstrapError.value = ''
    // 从用户偏好恢复主题配置
    useThemeStore().hydrateFromPreferences(data.user.preferences)
    // 从用户偏好恢复语言配置
    useLocaleStore().hydrateFromPreferences(data.user.preferences)
  }

  /**
   * 提交首次部署初始化配置（数据库与初始管理员），完成后自动登录并同步偏好。
   */
  async function setupInit(payload: unknown) {
    // 调用系统初始化接口
    const data = await api<{ user: AuthUser }>('/api/v1/setup/init', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    // 保存初始管理员用户信息并标记初始化与数据库配置完成
    user.value = data.user
    initialized.value = true
    dbConfigured.value = true
    // 清除引导错误信息
    bootstrapError.value = ''
    // 从用户偏好恢复主题配置
    useThemeStore().hydrateFromPreferences(data.user.preferences)
    // 从用户偏好恢复语言配置
    useLocaleStore().hydrateFromPreferences(data.user.preferences)
  }

  /**
   * 调用注销接口并清空本地当前用户状态。
   */
  async function logout() {
    // 通知服务端销毁当前会话
    await api('/api/v1/auth/logout', { method: 'POST' })
    // 清空前端用户对象
    user.value = null
  }

  /**
   * 直接覆盖内存中的当前用户信息（例如个人资料编辑后同步）。
   */
  function setUser(next: AuthUser) {
    // 替换为最新用户对象
    user.value = next
  }

  // 暴露认证状态、派生计算属性与业务操作方法
  return {
    user,
    initialized,
    dbConfigured,
    dbSource,
    setupTokenRequired,
    registrationMode,
    registrationLocked,
    appVersion,
    appVersionLabel,
    bootstrapError,
    ready,
    isAuthenticated,
    isAdmin,
    isRegistrationDisabled,
    isOpenRegistration,
    needsSetup,
    bootstrap,
    loadSetupStatus,
    setRegistrationPolicy,
    fetchMe,
    setUser,
    login,
    register,
    setupInit,
    logout,
  }
})
