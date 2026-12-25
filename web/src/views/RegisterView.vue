<script setup lang="ts">
import { ref } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { ApiClientError } from '../lib/api'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const invite = ref(String(route.query.invite ?? ''))
const email = ref('')
const username = ref('')
const displayName = ref('')
const password = ref('')
const error = ref('')
const submitting = ref(false)

async function submit() {
  error.value = ''
  submitting.value = true
  try {
    await auth.register({
      invite: invite.value,
      email: email.value,
      username: username.value,
      display_name: displayName.value,
      password: password.value,
    })
    await router.push('/app')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '注册失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="page">
    <form class="card" @submit.prevent="submit">
      <div class="brand"><img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" /><strong>SynapWiki</strong><span class="badge">自托管 AI 知识库</span></div>
      <div class="auth-tabs">
        <RouterLink class="tab" to="/login">账号登录</RouterLink>
        <RouterLink class="tab active" to="/register">邀请注册</RouterLink>
      </div>
      <h1>加入 SynapWiki</h1>
      <p class="iso-tip">注册后将自动为你创建独立的<strong>个人私有空间</strong>（仅本人可见，Admin 亦不可越权访问或检索）。</p>
      <label>邀请码<input v-model="invite" placeholder="粘贴管理员生成的邀请码" required /></label>
      <label>邮箱<input v-model="email" type="email" required /></label>
      <label>用户名<input v-model="username" required /></label>
      <label>显示名<input v-model="displayName" required /></label>
      <label>密码（至少 8 位）<input v-model="password" type="password" minlength="8" required /></label>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="submit" :disabled="submitting">{{ submitting ? '注册中…' : '注册并进入工作台' }}</button>
    </form>
  </main>
</template>

<style scoped>
.page {
  min-height: 100vh; display: grid; place-items: center; padding: 24px;
  background:
    radial-gradient(circle at 20% 10%, var(--accent-soft), transparent 42%),
    radial-gradient(circle at 80% 90%, var(--accent-purple-soft), transparent 38%),
    var(--bg-canvas);
}
.card { width: min(440px, 100%); display: grid; gap: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 28px; box-shadow: var(--shadow-lg); }
.brand { display: flex; align-items: center; gap: 8px; font-size: 16px; }
.brand-icon { width: 28px; height: 28px; display: block; object-fit: contain; flex-shrink: 0; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
.auth-tabs { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; padding: 4px; border-radius: 10px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); }
.tab { text-align: center; text-decoration: none; font-size: 13px; color: var(--text-muted); padding: 7px; border-radius: 7px; }
.tab.active { background: var(--bg-surface); color: var(--text-primary); font-weight: 600; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.16); }
.iso-tip { margin: 0; font-size: 12px; line-height: 1.5; color: var(--accent-success); background: color-mix(in srgb, var(--accent-success) 10%, transparent); border: 1px solid color-mix(in srgb, var(--accent-success) 35%, transparent); border-radius: 8px; padding: 8px 10px; }
h1 { margin: 2px 0 4px; font-size: 20px; }
label { display: grid; gap: 6px; color: var(--text-muted); font-size: 13px; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; font-weight: 600; }
button:disabled { opacity: 0.6; cursor: not-allowed; }
.error { color: #f87171; font-size: 13px; margin: 0; }
</style>
