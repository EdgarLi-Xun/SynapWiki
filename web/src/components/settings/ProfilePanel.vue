<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { KeyRound, Loader2, Save, Trash2, Upload, User } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore, type AuthUser } from '../../stores/auth'

const MAX_AVATAR_BYTES = 2 * 1024 * 1024
const ALLOWED_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']
const USERNAME_RE = /^[a-zA-Z0-9._-]{3,64}$/

const roleLabels: Record<string, string> = {
  admin: '管理员',
  member: '成员',
  viewer: '访客',
}

const auth = useAuthStore()

const displayName = ref(auth.user?.display_name ?? '')
const username = ref(auth.user?.username ?? '')
const email = ref(auth.user?.email ?? '')

const profileErr = ref('')
const profileOk = ref('')
const savingProfile = ref(false)

const fileInputRef = ref<HTMLInputElement | null>(null)
const avatarErr = ref('')
const avatarOk = ref('')
const uploadingAvatar = ref(false)
const removingAvatar = ref(false)
const avatarLoadFailed = ref(false)

const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const pwdErr = ref('')
const pwdOk = ref('')
const savingPwd = ref(false)

const userInitial = computed(() =>
  (auth.user?.display_name || auth.user?.username || 'U').slice(0, 1).toUpperCase(),
)
const roleLabel = computed(() => roleLabels[auth.user?.global_role ?? ''] ?? auth.user?.global_role ?? '')
const showAvatarImg = computed(() => Boolean(auth.user?.avatar_url) && !avatarLoadFailed.value)

watch(
  () => auth.user,
  (u) => {
    if (!u) return
    displayName.value = u.display_name
    username.value = u.username
    email.value = u.email
  },
  { immediate: true },
)

watch(
  () => auth.user?.avatar_url,
  () => {
    avatarLoadFailed.value = false
  },
)

function triggerPickAvatar() {
  avatarErr.value = ''
  avatarOk.value = ''
  fileInputRef.value?.click()
}

async function onAvatarSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return

  avatarErr.value = ''
  avatarOk.value = ''
  if (!ALLOWED_TYPES.includes(file.type)) {
    avatarErr.value = '仅支持 PNG、JPEG、GIF 或 WebP 格式的图片'
    return
  }
  if (file.size > MAX_AVATAR_BYTES) {
    avatarErr.value = '头像图片大小不能超过 2MB'
    return
  }

  const form = new FormData()
  form.append('file', file)
  uploadingAvatar.value = true
  try {
    const updated = await api<AuthUser>('/api/v1/users/me/avatar', {
      method: 'POST',
      body: form,
    })
    auth.setUser(updated)
    avatarLoadFailed.value = false
    avatarOk.value = '头像已更新'
  } catch (err) {
    avatarErr.value = err instanceof ApiClientError ? err.message : '上传头像失败'
  } finally {
    uploadingAvatar.value = false
  }
}

async function removeAvatar() {
  avatarErr.value = ''
  avatarOk.value = ''
  removingAvatar.value = true
  try {
    const updated = await api<AuthUser>('/api/v1/users/me/avatar', {
      method: 'DELETE',
    })
    auth.setUser(updated)
    avatarLoadFailed.value = false
    avatarOk.value = '已恢复默认首字母头像'
  } catch (err) {
    avatarErr.value = err instanceof ApiClientError ? err.message : '移除头像失败'
  } finally {
    removingAvatar.value = false
  }
}

async function saveProfile() {
  profileErr.value = ''
  profileOk.value = ''

  const nextDisplayName = displayName.value.trim()
  const nextUsername = username.value.trim()
  const nextEmail = email.value.trim()

  if (!nextDisplayName || [...nextDisplayName].length > 80) {
    profileErr.value = '显示名不能为空，且不超过 80 个字符'
    return
  }
  if (!USERNAME_RE.test(nextUsername)) {
    profileErr.value = '用户名需为 3~64 位字母、数字、点、下划线或连字符'
    return
  }
  if (!nextEmail || !nextEmail.includes('@')) {
    profileErr.value = '请输入合法的邮箱地址'
    return
  }

  savingProfile.value = true
  try {
    const updated = await api<AuthUser>('/api/v1/users/me', {
      method: 'PATCH',
      body: JSON.stringify({
        display_name: nextDisplayName,
        username: nextUsername,
        email: nextEmail,
      }),
    })
    auth.setUser(updated)
    profileOk.value = '个人基础信息已保存'
  } catch (err) {
    profileErr.value = err instanceof ApiClientError ? err.message : '保存个人基础信息失败'
  } finally {
    savingProfile.value = false
  }
}

async function changePassword() {
  pwdErr.value = ''
  pwdOk.value = ''

  if (!currentPassword.value) {
    pwdErr.value = '请输入当前密码'
    return
  }
  if (newPassword.value.length < 8 || newPassword.value.length > 128) {
    pwdErr.value = '新密码长度需在 8~128 位之间'
    return
  }
  if (newPassword.value === currentPassword.value) {
    pwdErr.value = '新密码不能与当前密码相同'
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    pwdErr.value = '两次输入的新密码不一致'
    return
  }

  savingPwd.value = true
  try {
    const res = await api<{ user: AuthUser }>('/api/v1/users/me/password', {
      method: 'POST',
      body: JSON.stringify({
        current_password: currentPassword.value,
        new_password: newPassword.value,
      }),
    })
    auth.setUser(res.user)
    currentPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    pwdOk.value = '密码已修改，当前会话已自动刷新'
  } catch (err) {
    pwdErr.value = err instanceof ApiClientError ? err.message : '修改密码失败'
  } finally {
    savingPwd.value = false
  }
}
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>个人资料与安全</h1>
        <p class="muted">管理个人头像、显示名、用户名、邮箱以及登录密码。</p>
      </div>
    </div>

    <section class="card">
      <div class="sec-title"><User :size="16" /><strong>个人头像</strong></div>
      <p v-if="avatarErr" class="err-banner">{{ avatarErr }}</p>
      <p v-if="avatarOk" class="ok-banner">{{ avatarOk }}</p>
      <div class="avatar-row">
        <div class="avatar-preview">
          <img
            v-if="showAvatarImg"
            :src="auth.user!.avatar_url!"
            :alt="auth.user?.display_name || auth.user?.username || '个人头像'"
            @error="avatarLoadFailed = true"
          />
          <span v-else>{{ userInitial }}</span>
        </div>
        <div class="avatar-meta">
          <div class="btn-row">
            <input
              ref="fileInputRef"
              type="file"
              accept="image/png,image/jpeg,image/gif,image/webp"
              hidden
              @change="onAvatarSelected"
            />
            <button type="button" class="primary" :disabled="uploadingAvatar || removingAvatar" @click="triggerPickAvatar">
              <Loader2 v-if="uploadingAvatar" :size="14" class="spin" />
              <Upload v-else :size="14" />
              {{ uploadingAvatar ? '上传中…' : auth.user?.avatar_url ? '更换头像' : '上传头像' }}
            </button>
            <button
              v-if="auth.user?.avatar_url"
              type="button"
              class="ghost danger"
              :disabled="uploadingAvatar || removingAvatar"
              @click="removeAvatar"
            >
              <Loader2 v-if="removingAvatar" :size="14" class="spin" />
              <Trash2 v-else :size="14" />
              移除头像
            </button>
          </div>
          <p class="hint">支持 PNG、JPEG、GIF、WebP，文件大小不超过 2MB。移除后恢复默认首字母头像。</p>
        </div>
      </div>
    </section>

    <section class="card">
      <div class="sec-title"><strong>基础信息</strong></div>
      <p v-if="profileErr" class="err-banner">{{ profileErr }}</p>
      <p v-if="profileOk" class="ok-banner">{{ profileOk }}</p>
      <form class="form-grid" @submit.prevent="saveProfile">
        <label>
          显示名
          <input v-model="displayName" type="text" maxlength="80" autocomplete="name" required />
        </label>
        <label>
          用户名
          <input v-model="username" type="text" maxlength="64" autocomplete="username" required />
        </label>
        <label>
          邮箱
          <input v-model="email" type="email" maxlength="254" autocomplete="email" required />
        </label>
        <label>
          全局角色（只读）
          <input :value="roleLabel" type="text" disabled />
        </label>
        <div class="form-actions">
          <button type="submit" class="primary" :disabled="savingProfile">
            <Loader2 v-if="savingProfile" :size="14" class="spin" />
            <Save v-else :size="14" />
            {{ savingProfile ? '保存中…' : '保存基础信息' }}
          </button>
        </div>
      </form>
    </section>

    <section class="card">
      <div class="sec-title"><KeyRound :size="16" /><strong>修改密码</strong></div>
      <p v-if="pwdErr" class="err-banner">{{ pwdErr }}</p>
      <p v-if="pwdOk" class="ok-banner">{{ pwdOk }}</p>
      <form class="form-grid" @submit.prevent="changePassword">
        <label class="full-row">
          当前密码
          <input v-model="currentPassword" type="password" autocomplete="current-password" required />
        </label>
        <label>
          新密码（8~128 位）
          <input v-model="newPassword" type="password" minlength="8" maxlength="128" autocomplete="new-password" required />
        </label>
        <label>
          确认新密码
          <input v-model="confirmPassword" type="password" minlength="8" maxlength="128" autocomplete="new-password" required />
        </label>
        <div class="form-actions">
          <button type="submit" class="primary" :disabled="savingPwd">
            <Loader2 v-if="savingPwd" :size="14" class="spin" />
            <KeyRound v-else :size="14" />
            {{ savingPwd ? '提交中…' : '更新密码' }}
          </button>
        </div>
      </form>
      <p class="hint">修改密码后会立即刷新当前浏览器会话；其他设备已签发的令牌在自然过期前仍可能有效，请注意登出不信任设备。</p>
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.hint { margin: 0; font-size: 12px; color: var(--text-muted); line-height: 1.5; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 18px; display: grid; gap: 14px; }
.sec-title { display: flex; align-items: center; gap: 8px; font-size: 14px; }
.avatar-row { display: flex; align-items: center; gap: 16px; flex-wrap: wrap; }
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
.avatar-preview img { width: 100%; height: 100%; object-fit: cover; display: block; }
.avatar-meta { display: grid; gap: 8px; }
.btn-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.form-grid label { display: grid; gap: 6px; font-size: 12px; color: var(--text-muted); }
.form-grid .full-row, .form-actions { grid-column: 1 / -1; }
.form-actions { display: flex; justify-content: flex-start; padding-top: 2px; }
input {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 8px 10px;
  font-size: 13px;
}
input:focus { outline: none; border-color: var(--accent-primary); }
input:disabled { opacity: 0.7; cursor: not-allowed; }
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
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: var(--accent-danger); }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 640px) {
  .form-grid { grid-template-columns: 1fr; }
}
</style>
