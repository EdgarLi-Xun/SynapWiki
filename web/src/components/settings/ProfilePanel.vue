<script setup lang="ts">
/**
 * 个人资料设置面板组件
 * 负责管理当前登录用户的头像上传/移除、基础资料编辑以及登录密码修改。
 */
// 引入 Vue 计算属性、响应式引用与侦听器
import { computed, ref, watch } from 'vue'
// 引入国际化文案方法
import { useI18n } from 'vue-i18n'
// 引入面板操作与加载图标
import { KeyRound, Loader2, Save, Trash2, Upload, User } from 'lucide-vue-next'
// 引入统一 API 请求封装与错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入认证状态仓库与用户类型定义
import { useAuthStore, type AuthUser } from '../../stores/auth'

// 头像文件大小上限：2 MB
const MAX_AVATAR_BYTES = 2 * 1024 * 1024
// 允许上传的头像图片 MIME 类型白名单
const ALLOWED_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']
// 用户名合法性校验正则（3~64 位字母、数字、点、下划线或连字符）
const USERNAME_RE = /^[a-zA-Z0-9._-]{3,64}$/

// 解构国际化翻译函数
const { t } = useI18n()

// 全局角色编码到本地化标签的映射表
const roleLabels = computed<Record<string, string>>(() => ({
  // 管理员角色名称
  admin: t('settings.roles.admin'),
  // 普通成员角色名称
  member: t('settings.roles.member'),
  // 只读访客角色名称
  viewer: t('settings.roles.viewer'),
}))

// 获取当前认证状态 store 实例
const auth = useAuthStore()

// 基础资料表单：显示名称
const displayName = ref(auth.user?.display_name ?? '')
// 基础资料表单：用户名
const username = ref(auth.user?.username ?? '')
// 基础资料表单：邮箱地址
const email = ref(auth.user?.email ?? '')

// 基础资料错误提示文案
const profileErr = ref('')
// 基础资料成功提示文案
const profileOk = ref('')
// 基础资料保存中状态标记
const savingProfile = ref(false)

// 隐藏文件选择输入框 DOM 引用
const fileInputRef = ref<HTMLInputElement | null>(null)
// 头像操作错误提示文案
const avatarErr = ref('')
// 头像操作成功提示文案
const avatarOk = ref('')
// 头像上传中状态标记
const uploadingAvatar = ref(false)
// 头像移除中状态标记
const removingAvatar = ref(false)
// 头像图片加载失败回退标记
const avatarLoadFailed = ref(false)

// 修改密码表单：当前密码
const currentPassword = ref('')
// 修改密码表单：新密码
const newPassword = ref('')
// 修改密码表单：确认新密码
const confirmPassword = ref('')
// 修改密码错误提示文案
const pwdErr = ref('')
// 修改密码成功提示文案
const pwdOk = ref('')
// 修改密码提交中状态标记
const savingPwd = ref(false)

// 头像缺省时展示的用户首字符（大写）
const userInitial = computed(() =>
  (auth.user?.display_name || auth.user?.username || 'U').slice(0, 1).toUpperCase(),
)
// 当前用户全局角色的展示标签
const roleLabel = computed(() => roleLabels.value[auth.user?.global_role ?? ''] ?? auth.user?.global_role ?? '')
// 是否满足渲染真实头像图片的条件
const showAvatarImg = computed(() => Boolean(auth.user?.avatar_url) && !avatarLoadFailed.value)

// 监听当前登录用户信息变更并同步回填基础资料表单
watch(
  () => auth.user,
  (u) => {
    // 用户未加载时跳过同步
    if (!u) return
    // 回填最新显示名称、用户名与邮箱
    displayName.value = u.display_name
    username.value = u.username
    email.value = u.email
  },
  { immediate: true },
)

// 头像地址发生变化时重置加载失败标记以重新尝试加载
watch(
  () => auth.user?.avatar_url,
  () => {
    avatarLoadFailed.value = false
  },
)

/**
 * 清理旧提示并触发隐藏的文件选择框以选取新头像
 */
function triggerPickAvatar() {
  // 清空头像区错误与成功提示
  avatarErr.value = ''
  avatarOk.value = ''
  // 模拟点击隐藏的文件输入框
  fileInputRef.value?.click()
}

/**
 * 处理头像文件选择事件，执行类型与大小校验并上传
 * @param event 文件输入变更事件
 */
async function onAvatarSelected(event: Event) {
  // 读取文件输入元素与首个选中文件
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  // 立即清空 input 值以支持再次选择同一文件
  input.value = ''
  // 未选中文件时直接返回
  if (!file) return

  // 清空旧提示
  avatarErr.value = ''
  avatarOk.value = ''
  // 校验图片 MIME 类型是否符合白名单
  if (!ALLOWED_TYPES.includes(file.type)) {
    avatarErr.value = t('settings.profile.notices.invalidAvatarType')
    return
  }
  // 校验文件大小是否超过上限
  if (file.size > MAX_AVATAR_BYTES) {
    avatarErr.value = t('settings.profile.notices.avatarTooLarge')
    return
  }

  // 组装 multipart/form-data 请求体
  const form = new FormData()
  form.append('file', file)
  // 标记上传中状态
  uploadingAvatar.value = true
  try {
    // 调用头像上传接口并获取更新后的用户信息
    const updated = await api<AuthUser>('/api/v1/users/me/avatar', {
      method: 'POST',
      body: form,
    })
    // 更新本地认证用户状态并重置加载失败标记
    auth.setUser(updated)
    avatarLoadFailed.value = false
    // 展示头像更新成功提示
    avatarOk.value = t('settings.profile.notices.avatarUpdated')
  } catch (err) {
    // 展示后端错误或回退通用上传失败文案
    avatarErr.value = err instanceof ApiClientError ? err.message : t('settings.profile.notices.avatarUploadFailed')
  } finally {
    // 结束上传中状态
    uploadingAvatar.value = false
  }
}

/**
 * 删除当前用户的自定义头像并同步认证状态
 */
async function removeAvatar() {
  // 清空旧提示并标记移除中状态
  avatarErr.value = ''
  avatarOk.value = ''
  removingAvatar.value = true
  try {
    // 调用头像删除接口
    const updated = await api<AuthUser>('/api/v1/users/me/avatar', {
      method: 'DELETE',
    })
    // 更新本地用户信息并重置图片加载失败标记
    auth.setUser(updated)
    avatarLoadFailed.value = false
    // 展示头像移除成功提示
    avatarOk.value = t('settings.profile.notices.avatarRemoved')
  } catch (err) {
    // 展示移除失败错误提示
    avatarErr.value = err instanceof ApiClientError ? err.message : t('settings.profile.notices.avatarRemoveFailed')
  } finally {
    // 结束移除中状态
    removingAvatar.value = false
  }
}

/**
 * 校验并保存当前用户的基础资料（显示名称、用户名、邮箱）
 */
async function saveProfile() {
  // 清空旧提示
  profileErr.value = ''
  profileOk.value = ''

  // 去除表单各字段首尾空白
  const nextDisplayName = displayName.value.trim()
  const nextUsername = username.value.trim()
  const nextEmail = email.value.trim()

  // 校验显示名称非空且按 Unicode 字符数不超过 80
  if (!nextDisplayName || [...nextDisplayName].length > 80) {
    profileErr.value = t('settings.profile.notices.displayNameInvalid')
    return
  }
  // 校验用户名字符集与长度
  if (!USERNAME_RE.test(nextUsername)) {
    profileErr.value = t('settings.profile.notices.usernameInvalid')
    return
  }
  // 校验邮箱非空且包含 @ 符号
  if (!nextEmail || !nextEmail.includes('@')) {
    profileErr.value = t('settings.profile.notices.emailInvalid')
    return
  }

  // 标记保存中状态
  savingProfile.value = true
  try {
    // 提交基础资料局部更新请求
    const updated = await api<AuthUser>('/api/v1/users/me', {
      method: 'PATCH',
      body: JSON.stringify({
        display_name: nextDisplayName,
        username: nextUsername,
        email: nextEmail,
      }),
    })
    // 同步更新本地用户状态并提示保存成功
    auth.setUser(updated)
    profileOk.value = t('settings.profile.notices.profileSaved')
  } catch (err) {
    // 展示资料保存失败提示
    profileErr.value = err instanceof ApiClientError ? err.message : t('settings.profile.notices.profileSaveFailed')
  } finally {
    // 释放保存中状态
    savingProfile.value = false
  }
}

/**
 * 校验并提交当前用户的登录密码修改请求
 */
async function changePassword() {
  // 清空旧提示
  pwdErr.value = ''
  pwdOk.value = ''

  // 校验当前密码已填写
  if (!currentPassword.value) {
    pwdErr.value = t('settings.profile.notices.currentPasswordRequired')
    return
  }
  // 校验新密码长度范围（8~128 位）
  if (newPassword.value.length < 8 || newPassword.value.length > 128) {
    pwdErr.value = t('settings.profile.notices.newPasswordLength')
    return
  }
  // 校验新密码与当前密码不同
  if (newPassword.value === currentPassword.value) {
    pwdErr.value = t('settings.profile.notices.newPasswordSame')
    return
  }
  // 校验两次输入的新密码一致
  if (newPassword.value !== confirmPassword.value) {
    pwdErr.value = t('settings.profile.notices.passwordMismatch')
    return
  }

  // 标记密码提交中状态
  savingPwd.value = true
  try {
    // 调用密码修改接口
    const res = await api<{ user: AuthUser }>('/api/v1/users/me/password', {
      method: 'POST',
      body: JSON.stringify({
        current_password: currentPassword.value,
        new_password: newPassword.value,
      }),
    })
    // 更新用户信息并清空所有密码输入框
    auth.setUser(res.user)
    currentPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    // 展示密码更新成功提示
    pwdOk.value = t('settings.profile.notices.passwordUpdated')
  } catch (err) {
    // 展示密码更新失败提示
    pwdErr.value = err instanceof ApiClientError ? err.message : t('settings.profile.notices.passwordUpdateFailed')
  } finally {
    // 释放提交中状态
    savingPwd.value = false
  }
}
</script>

<template>
  <!-- 个人资料设置面板主容器 -->
  <div class="panel">
    <!-- 顶部页面标题与副标题 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.profile.title') }}</h1>
        <p class="muted">{{ t('settings.profile.subtitle') }}</p>
      </div>
    </div>

    <!-- 头像管理卡片 -->
    <section class="card">
      <div class="sec-title"><User :size="16" /><strong>{{ t('settings.profile.avatarSection') }}</strong></div>
      <!-- 头像操作错误与成功反馈横幅 -->
      <p v-if="avatarErr" class="err-banner">{{ avatarErr }}</p>
      <p v-if="avatarOk" class="ok-banner">{{ avatarOk }}</p>
      <div class="avatar-row">
        <!-- 圆形头像预览（失败时自动回退首字符） -->
        <div class="avatar-preview">
          <img
            v-if="showAvatarImg"
            :src="auth.user!.avatar_url!"
            :alt="auth.user?.display_name || auth.user?.username || t('settings.profile.avatarAlt')"
            @error="avatarLoadFailed = true"
          />
          <span v-else>{{ userInitial }}</span>
        </div>
        <!-- 头像上传与移除操作区 -->
        <div class="avatar-meta">
          <div class="btn-row">
            <!-- 隐藏的原生文件选择器 -->
            <input
              ref="fileInputRef"
              type="file"
              accept="image/png,image/jpeg,image/gif,image/webp"
              hidden
              @change="onAvatarSelected"
            />
            <!-- 上传或更换头像按钮 -->
            <button type="button" class="primary" :disabled="uploadingAvatar || removingAvatar" @click="triggerPickAvatar">
              <Loader2 v-if="uploadingAvatar" :size="14" class="spin" />
              <Upload v-else :size="14" />
              {{ uploadingAvatar ? t('settings.profile.uploading') : auth.user?.avatar_url ? t('settings.profile.changeAvatar') : t('settings.profile.uploadAvatar') }}
            </button>
            <!-- 已有头像时显示移除按钮 -->
            <button
              v-if="auth.user?.avatar_url"
              type="button"
              class="ghost danger"
              :disabled="uploadingAvatar || removingAvatar"
              @click="removeAvatar"
            >
              <Loader2 v-if="removingAvatar" :size="14" class="spin" />
              <Trash2 v-else :size="14" />
              {{ t('settings.profile.removeAvatar') }}
            </button>
          </div>
          <!-- 头像格式与体积要求说明 -->
          <p class="hint">{{ t('settings.profile.avatarHint') }}</p>
        </div>
      </div>
    </section>

    <!-- 基础资料编辑卡片 -->
    <section class="card">
      <div class="sec-title"><strong>{{ t('settings.profile.basicSection') }}</strong></div>
      <!-- 基础资料操作错误与成功反馈横幅 -->
      <p v-if="profileErr" class="err-banner">{{ profileErr }}</p>
      <p v-if="profileOk" class="ok-banner">{{ profileOk }}</p>
      <!-- 基础资料双列表单 -->
      <form class="form-grid" @submit.prevent="saveProfile">
        <label>
          {{ t('settings.profile.displayNameLabel') }}
          <input v-model="displayName" type="text" maxlength="80" autocomplete="name" required />
        </label>
        <label>
          {{ t('settings.profile.usernameLabel') }}
          <input v-model="username" type="text" maxlength="64" autocomplete="username" required />
        </label>
        <label>
          {{ t('settings.profile.emailLabel') }}
          <input v-model="email" type="email" maxlength="254" autocomplete="email" required />
        </label>
        <label>
          {{ t('settings.profile.globalRoleLabel') }}
          <input :value="roleLabel" type="text" disabled />
        </label>
        <!-- 基础资料提交按钮组 -->
        <div class="form-actions">
          <button type="submit" class="primary" :disabled="savingProfile">
            <Loader2 v-if="savingProfile" :size="14" class="spin" />
            <Save v-else :size="14" />
            {{ savingProfile ? t('common.actions.saving') : t('settings.profile.saveBasicBtn') }}
          </button>
        </div>
      </form>
    </section>

    <!-- 修改登录密码卡片 -->
    <section class="card">
      <div class="sec-title"><KeyRound :size="16" /><strong>{{ t('settings.profile.passwordSection') }}</strong></div>
      <!-- 修改密码错误与成功反馈横幅 -->
      <p v-if="pwdErr" class="err-banner">{{ pwdErr }}</p>
      <p v-if="pwdOk" class="ok-banner">{{ pwdOk }}</p>
      <!-- 密码修改表单 -->
      <form class="form-grid" @submit.prevent="changePassword">
        <label class="full-row">
          {{ t('settings.profile.currentPasswordLabel') }}
          <input v-model="currentPassword" type="password" autocomplete="current-password" required />
        </label>
        <label>
          {{ t('settings.profile.newPasswordLabel') }}
          <input v-model="newPassword" type="password" minlength="8" maxlength="128" autocomplete="new-password" required />
        </label>
        <label>
          {{ t('settings.profile.confirmPasswordLabel') }}
          <input v-model="confirmPassword" type="password" minlength="8" maxlength="128" autocomplete="new-password" required />
        </label>
        <!-- 修改密码提交按钮组 -->
        <div class="form-actions">
          <button type="submit" class="primary" :disabled="savingPwd">
            <Loader2 v-if="savingPwd" :size="14" class="spin" />
            <KeyRound v-else :size="14" />
            {{ savingPwd ? t('common.actions.submitting') : t('settings.profile.updatePasswordBtn') }}
          </button>
        </div>
      </form>
      <!-- 密码安全要求说明 -->
      <p class="hint">{{ t('settings.profile.passwordHint') }}</p>
    </section>
  </div>
</template>

<style scoped>
/* 面板整体布局与页头区域 */
.panel { display: grid; gap: 16px; }
/* 页头标题容器 */
.head-row { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
/* 主标题样式 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 副标题辅助文字 */
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
/* 表单底部说明文字 */
.hint { margin: 0; font-size: 12px; color: var(--text-muted); line-height: 1.5; }

/* 设置卡片与分区标题 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 18px; display: grid; gap: 14px; }
/* 卡片标题图标与文案横排 */
.sec-title { display: flex; align-items: center; gap: 8px; font-size: 14px; }

/* 头像预览与操作区 */
.avatar-row { display: flex; align-items: center; gap: 16px; flex-wrap: wrap; }
/* 圆形头像容器（无图时显示渐变底色首字符） */
.avatar-preview {
  width: 68px;
  height: 68px;
  border-radius: 50%;
  overflow: hidden;
  background: linear-gradient(135deg, var(--accent-primary), color-mix(in srgb, var(--accent-primary) 72%, #0f172a));
  color: #fff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
  font-weight: 700;
  border: 2px solid var(--border-subtle);
  flex-shrink: 0;
}
/* 头像图片铺满圆形容器并保持裁剪比例 */
.avatar-preview img { width: 100%; height: 100%; object-fit: cover; display: block; }
/* 头像按钮与提示纵向排布 */
.avatar-meta { display: grid; gap: 8px; }
/* 头像操作按钮行 */
.btn-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }

/* 基础资料与密码表单网格 */
.form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
/* 表单字段标签纵向堆叠 */
.form-grid label { display: grid; gap: 6px; font-size: 12px; color: var(--text-muted); }
/* 跨整行字段与提交区 */
.form-grid .full-row, .form-actions { grid-column: 1 / -1; }
/* 提交按钮靠左对齐 */
.form-actions { display: flex; justify-content: flex-start; padding-top: 2px; }
/* 输入框统一外观 */
input {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 13px;
}
/* 输入框聚焦高亮边框 */
input:focus { outline: none; border-color: var(--accent-primary); }
/* 只读禁用输入框样式 */
input:disabled { opacity: 0.7; cursor: not-allowed; }

/* 按钮与提示横幅样式 */
.primary, .ghost {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border-radius: 8px;
  padding: 7px 14px;
  cursor: pointer;
  font-size: 13px;
  white-space: nowrap;
}
/* 主操作按钮 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 次级线框按钮 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 危险操作文本配色 */
.ghost.danger { color: var(--accent-danger); }
/* 按钮禁用态 */
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
/* 错误与成功提示横幅共用样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 错误提示横幅配色 */
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
/* 成功提示横幅配色 */
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }

/* 加载图标旋转动画与响应式断点 */
.spin { animation: spin 1s linear infinite; }
/* 连续 360 度旋转关键帧 */
@keyframes spin { to { transform: rotate(360deg); } }
/* 窄屏宽度下表单切换为单列布局 */
@media (max-width: 640px) {
  .form-grid { grid-template-columns: 1fr; }
}
</style>
