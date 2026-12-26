<script setup lang="ts">
/**
 * 视图组件：用户注册页面（支持开放注册与邀请码注册，并在系统关闭注册时显示禁用提示）。
 */
// 引入 Vue 响应式 API
import { ref } from 'vue'
// 引入路由链接、当前路由与路由实例
import { RouterLink, useRoute, useRouter } from 'vue-router'
// 引入国际化翻译钩子
import { useI18n } from 'vue-i18n'
// 引入认证状态仓库
import { useAuthStore } from '../stores/auth'
// 引入接口错误类型用于精准错误分支判断
import { ApiClientError } from '../lib/api'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

// 获取翻译函数 t
const { t } = useI18n()
// 获取认证状态管理实例
const auth = useAuthStore()
// 获取当前路由对象以读取 URL 查询参数
const route = useRoute()
// 获取路由实例用于注册成功后跳转
const router = useRouter()
// 邀请码输入值，初始化时读取 URL 中的 invite 查询参数
const invite = ref(String(route.query.invite ?? ''))
// 邮箱输入值
const email = ref('')
// 用户名输入值
const username = ref('')
// 用户显示名称输入值
const displayName = ref('')
// 密码输入值
const password = ref('')
// 表单提交失败时的错误提示文本
const error = ref('')
// 表单是否正在提交中的加载态标记
const submitting = ref(false)

/**
 * 提交注册表单，并在后端返回禁止注册时同步前端注册策略状态。
 */
async function submit() {
  // 清空上一次的错误提示
  error.value = ''
  // 进入提交中状态，禁用提交按钮防止重复请求
  submitting.value = true
  try {
    // 调用认证仓库执行用户注册请求
    await auth.register({
      // 传入邀请码
      invite: invite.value,
      // 传入邮箱
      email: email.value,
      // 传入用户名
      username: username.value,
      // 传入显示名称
      display_name: displayName.value,
      // 传入登录密码
      password: password.value,
    })
    // 注册成功后跳转到工作区首页
    await router.push('/app')
  } catch (err) {
    // 若后端返回注册已禁用错误码，立即更新本地注册策略为 disabled
    if (err instanceof ApiClientError && err.code === 'REGISTRATION_DISABLED') {
      auth.setRegistrationPolicy('disabled', auth.registrationLocked)
    }
    // 优先展示接口返回的业务错误信息，否则回退为默认国际化失败提示
    error.value = err instanceof ApiClientError ? err.message : t('auth.register.failed')
  } finally {
    // 无论成功或失败均复位提交中状态
    submitting.value = false
  }
}
</script>

<template>
  <!-- 注册页面居中容器 -->
  <main class="page">
    <!-- 注册表单卡片，阻止浏览器默认提交并交由 submit 处理 -->
    <form class="card" @submit.prevent="submit">
      <!-- 顶部品牌标识与语言切换区 -->
      <div class="brand">
        <img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" />
        <strong>SynapWiki</strong>
        <span class="badge">{{ t('auth.brandBadge') }}</span>
        <!-- 分段式界面语言切换器 -->
        <LocaleToggle class="locale-toggle" variant="segmented" />
      </div>
      <!-- 登录 / 注册页签切换栏（系统未禁用注册时显示） -->
      <div v-if="!auth.isRegistrationDisabled" class="auth-tabs">
        <RouterLink class="tab" to="/login">{{ t('auth.tabs.login') }}</RouterLink>
        <RouterLink class="tab active" to="/register">{{ auth.isOpenRegistration ? t('auth.tabs.register') : t('auth.tabs.inviteRegister') }}</RouterLink>
      </div>
      <!-- 注册状态分支：禁用注册时展示提示卡片，否则渲染注册表单 -->
      <template v-if="auth.isRegistrationDisabled">
        <!-- 禁止注册提示标题与说明 -->
        <h1>{{ t('auth.register.disabledTitle') }}</h1>
        <p class="disabled-tip">{{ t('auth.register.disabledTip') }}</p>
        <!-- 注册被拒或请求失败的错态提示 -->
        <p v-if="error" class="error">{{ error }}</p>
        <!-- 返回登录页主操作按钮 -->
        <RouterLink class="back-btn" to="/login">{{ t('auth.register.backToLogin') }}</RouterLink>
      </template>
      <template v-else>
        <!-- 注册表单标题与仅限邀请注册提示 -->
        <h1>{{ t('auth.register.title') }}</h1>
        <p v-if="!auth.isOpenRegistration" class="disabled-tip">{{ t('auth.register.inviteOnlyTip') }}</p>
        <!-- 邀请码输入项（开放注册模式下选填，邀请模式下必填） -->
        <label>
          {{ auth.isOpenRegistration ? t('auth.register.inviteLabelOptional') : t('auth.register.inviteLabel') }}
          <input
            v-model="invite"
            :placeholder="auth.isOpenRegistration ? t('auth.register.invitePlaceholderOptional') : t('auth.register.invitePlaceholder')"
            :required="!auth.isOpenRegistration"
          />
        </label>
        <!-- 邮箱输入项 -->
        <label>{{ t('auth.register.emailLabel') }}<input v-model="email" type="email" required /></label>
        <!-- 用户名输入项（长度 3 至 64 位） -->
        <label>{{ t('auth.register.usernameLabel') }}<input v-model="username" minlength="3" maxlength="64" required /></label>
        <!-- 显示名称输入项（最长 80 位） -->
        <label>{{ t('auth.register.displayNameLabel') }}<input v-model="displayName" maxlength="80" required /></label>
        <!-- 登录密码输入项（长度 8 至 128 位） -->
        <label>{{ t('auth.register.passwordLabel') }}<input v-model="password" type="password" minlength="8" maxlength="128" required /></label>
        <!-- 注册提交失败的错态提示 -->
        <p v-if="error" class="error">{{ error }}</p>
        <!-- 注册提交按钮（提交过程中禁用并切换文案） -->
        <button type="submit" :disabled="submitting">{{ submitting ? t('auth.register.submitting') : t('auth.register.submit') }}</button>
      </template>
      <!-- 应用版本号脚注（存在版本标签时显示） -->
      <p v-if="auth.appVersionLabel" class="app-version">SynapWiki {{ auth.appVersionLabel }}</p>
    </form>
  </main>
</template>

<style scoped>
/* 页面全屏居中与渐变光晕背景 */
.page {
  min-height: 100vh; display: grid; place-items: center; padding: 24px;
  background:
    radial-gradient(circle at 20% 10%, var(--accent-soft), transparent 42%),
    radial-gradient(circle at 80% 90%, var(--accent-purple-soft), transparent 38%),
    var(--bg-canvas);
}
/* 居中注册卡片容器 */
.card { width: min(440px, 100%); display: grid; gap: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 28px; box-shadow: var(--shadow-lg); }
/* 顶部品牌条与语言切换器对齐 */
.brand { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 16px; }
.locale-toggle { margin-left: auto; flex-shrink: 0; }
.brand-icon { width: 28px; height: 28px; display: block; object-fit: contain; flex-shrink: 0; }
/* 品牌副标题徽章 */
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 登录 / 注册双列切换页签 */
.auth-tabs { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; padding: 4px; border-radius: 10px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); }
.tab { text-align: center; text-decoration: none; font-size: 13px; color: var(--text-muted); padding: 7px; border-radius: 7px; }
.tab.active { background: var(--bg-surface); color: var(--text-primary); font-weight: 600; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.16); }
/* 禁用注册或邀请码说明提示框 */
.disabled-tip { margin: 0; font-size: 13px; line-height: 1.6; color: var(--text-muted); background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px 12px; }
/* 返回登录页主按钮链接 */
.back-btn { display: block; text-align: center; text-decoration: none; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; font-weight: 600; font-size: 14px; }
/* 表单标题与控件基础样式 */
h1 { margin: 2px 0 4px; font-size: 20px; }
label { display: grid; gap: 6px; color: var(--text-muted); font-size: 13px; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
/* 提交按钮及禁用态 */
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; font-weight: 600; }
button:disabled { opacity: 0.6; cursor: not-allowed; }
/* 错误信息与版本号样式 */
.error { color: #f87171; font-size: 13px; margin: 0; }
.app-version { margin: 4px 0 0; text-align: center; font-size: 11.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
