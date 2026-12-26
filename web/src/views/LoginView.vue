<script setup lang="ts">
/**
 * 登录视图组件
 * 负责展示品牌信息、登录/注册标签页、用户名密码登录表单以及可选的 SSO 单点登录入口，
 * 并在挂载时读取 SSO 配置及处理地址栏中的 SSO 错误提示。
 */
// 引入 Vue 生命周期与响应式引用工具
import { onMounted, ref } from 'vue'
// 引入路由链接及路由实例、当前路由信息钩子
import { RouterLink, useRoute, useRouter } from 'vue-router'
// 引入国际化文案翻译钩子
import { useI18n } from 'vue-i18n'
// 引入认证状态仓库
import { useAuthStore } from '../stores/auth'
// 引入统一 HTTP 请求封装与业务错误类型
import { api, ApiClientError } from '../lib/api'
// 引入通用按钮组件
import Button from '../components/ui/Button.vue'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

// 国际化翻译函数
const { t } = useI18n()
// 认证状态仓库实例（用于执行登录及读取注册开关、版本信息与启动错误）
const auth = useAuthStore()
// 路由跳转实例
const router = useRouter()
// 当前路由对象（用于读取 sso_error 查询参数）
const route = useRoute()
// 登录表单用户名输入值
const username = ref('')
// 登录表单密码输入值
const password = ref('')
// 登录或 SSO 异常错误提示文案
const error = ref('')
// 登录表单提交中加载状态，用于禁用重复提交
const submitting = ref(false)
// SSO 单点登录配置状态
// 字段说明：enabled 是否启用 SSO；provider_name 身份提供商展示名；login_url 可选的自定义登录跳转地址
const ssoConfig = ref<{ enabled: boolean; provider_name: string; login_url?: string }>({ enabled: false, provider_name: '' })

// 组件挂载后检查 URL 中是否携带 SSO 错误参数，并向后端拉取 SSO 启用配置
onMounted(async () => {
  // 若查询参数中存在非空字符串 sso_error，则设置对应国际化错误提示
  if (typeof route.query.sso_error === 'string' && route.query.sso_error) {
    // 写入 SSO 登录失败提示文案
    error.value = t('auth.login.ssoError')
  }
  // 尝试请求 SSO 配置接口
  try {
    // 拉取 SSO 开关、提供商名称和登录地址
    ssoConfig.value = await api('/api/v1/auth/sso/config')
  } catch {
    // 接口失败时回退为禁用 SSO，避免阻塞普通账号密码登录
    ssoConfig.value = { enabled: false, provider_name: '' }
  }
})

/**
 * 提交账号密码登录表单
 * @returns Promise<void>
 */
async function submit() {
  // 提交前清空历史错误提示
  error.value = ''
  // 标记进入提交中状态
  submitting.value = true
  // 调用认证仓库执行登录并在成功后跳转工作区
  try {
    // 使用输入的用户名和密码发起登录请求
    await auth.login(username.value, password.value)
    // 登录成功后重定向至应用主工作区
    await router.push('/app')
  } catch (err) {
    // 优先展示后端业务错误消息，否则展示通用登录失败文案
    error.value = err instanceof ApiClientError ? err.message : t('auth.login.failed')
  } finally {
    // 无论成功或失败均复位提交中状态
    submitting.value = false
  }
}
</script>

<template>
  <!-- 登录页全屏居中容器 -->
  <main class="page">
    <!-- 登录表单卡片，阻止默认表单刷新并调用 submit -->
    <form class="card" @submit.prevent="submit">
      <!-- 顶部品牌标识与语言切换区 -->
      <div class="brand">
        <!-- 产品图标 -->
        <img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" />
        <!-- 产品名称 -->
        <strong>SynapWiki</strong>
        <!-- 品牌副标题徽章 -->
        <span class="badge">{{ t('auth.brandBadge') }}</span>
        <!-- 分段式界面语言切换控件 -->
        <LocaleToggle class="locale-toggle" variant="segmented" />
      </div>
      <!-- 未禁用注册时展示登录/注册切换标签页 -->
      <div v-if="!auth.isRegistrationDisabled" class="auth-tabs">
        <!-- 当前登录页标签 -->
        <RouterLink class="tab active" to="/login">{{ t('auth.tabs.login') }}</RouterLink>
        <!-- 注册页标签，按开放注册或邀请注册动态切换文案 -->
        <RouterLink class="tab" to="/register">{{ auth.isOpenRegistration ? t('auth.tabs.register') : t('auth.tabs.inviteRegister') }}</RouterLink>
      </div>
      <!-- 表单主标题 -->
      <h1>{{ t('auth.login.title') }}</h1>
      <!-- 用户名输入项 -->
      <label>
        {{ t('auth.login.usernameLabel') }}
        <input v-model="username" autocomplete="username" :placeholder="t('auth.login.usernamePlaceholder')" required />
      </label>
      <!-- 密码输入项 -->
      <label>
        {{ t('auth.login.passwordLabel') }}
        <input v-model="password" type="password" autocomplete="current-password" required />
      </label>
      <!-- 错误提示区：显示登录/SSO 错误或认证初始化错误 -->
      <p v-if="error || auth.bootstrapError" class="error">{{ error || auth.bootstrapError }}</p>
      <!-- 主登录提交按钮，提交中时禁用并切换文案 -->
      <Button type="submit" :disabled="submitting">{{ submitting ? t('auth.login.submitting') : t('auth.login.submit') }}</Button>
      <!-- 启用 SSO 时展示单点登录跳转按钮 -->
      <a v-if="ssoConfig.enabled" class="sso-btn" :href="ssoConfig.login_url || '/api/v1/auth/sso/login'">
        {{ t('auth.login.ssoButton', { provider: ssoConfig.provider_name || 'SSO' }) }}
      </a>
      <!-- 应用版本号展示（有版本标签时渲染） -->
      <p v-if="auth.appVersionLabel" class="app-version">SynapWiki {{ auth.appVersionLabel }}</p>
    </form>
  </main>
</template>

<style scoped>
/* 页面布局与径向渐变背景 */
.page {
  min-height: 100vh; display: grid; place-items: center; padding: 24px;
  background:
    radial-gradient(circle at 20% 10%, var(--accent-soft), transparent 42%),
    radial-gradient(circle at 80% 90%, var(--accent-purple-soft), transparent 38%),
    var(--bg-canvas);
}
/* 登录表单卡片容器 */
.card { width: min(440px, 100%); display: grid; gap: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 28px; box-shadow: var(--shadow-lg); }
/* 顶部品牌栏布局 */
.brand { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 16px; }
/* 语言切换器靠右固定 */
.locale-toggle { margin-left: auto; flex-shrink: 0; }
/* 品牌图标尺寸与等比缩放 */
.brand-icon { width: 28px; height: 28px; display: block; object-fit: contain; flex-shrink: 0; }
/* 品牌徽章样式 */
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 登录/注册双列标签容器 */
.auth-tabs { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; padding: 4px; border-radius: 10px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); }
/* 单个标签链接基础样式 */
.tab { text-align: center; text-decoration: none; font-size: 13px; color: var(--text-muted); padding: 7px; border-radius: 7px; }
/* 激活态标签高亮样式 */
.tab.active { background: var(--bg-surface); color: var(--text-primary); font-weight: 600; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.16); }
/* 表单标题样式 */
h1 { margin: 2px 0 4px; font-size: 20px; }
/* 表单标签与输入项纵向排列 */
label { display: grid; gap: 6px; color: var(--text-muted); font-size: 13px; }
/* 文本与密码输入框统一样式 */
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
/* 错误提示文案颜色 */
.error { color: #f87171; font-size: 13px; margin: 0; }
/* SSO 第三方登录按钮样式 */
.sso-btn { display: block; text-align: center; text-decoration: none; font-size: 13px; font-weight: 500; padding: 9px 12px; border-radius: 8px; border: 1px solid var(--border-subtle); background: var(--bg-elevated); color: var(--text-primary); }
/* SSO 按钮悬停高亮边框 */
.sso-btn:hover { border-color: var(--accent-primary); }
/* 底部版本号文本样式（等宽数字对齐） */
.app-version { margin: 4px 0 0; text-align: center; font-size: 11.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
