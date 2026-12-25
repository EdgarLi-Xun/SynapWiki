<script setup lang="ts">
import { ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { ApiClientError } from '../lib/api'
import Button from '../components/ui/Button.vue'

const auth = useAuthStore()
const router = useRouter()
const username = ref('')
const password = ref('')
const error = ref('')
const submitting = ref(false)

async function submit() {
  error.value = ''
  submitting.value = true
  try {
    await auth.login(username.value, password.value)
    await router.push('/app')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '登录失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="page">
    <form class="card" @submit.prevent="submit">
      <div class="brand"><img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" /><strong>SynapWiki</strong><span class="badge">自托管 AI 知识库</span></div>
      <div v-if="!auth.isRegistrationDisabled" class="auth-tabs">
        <RouterLink class="tab active" to="/login">账号登录</RouterLink>
        <RouterLink class="tab" to="/register">{{ auth.isOpenRegistration ? '账号注册' : '邀请注册' }}</RouterLink>
      </div>
      <h1>进入工作台</h1>
      <label>
        用户名或邮箱
        <input v-model="username" autocomplete="username" placeholder="you@company.com" required />
      </label>
      <label>
        密码
        <input v-model="password" type="password" autocomplete="current-password" required />
      </label>
      <p v-if="error || auth.bootstrapError" class="error">{{ error || auth.bootstrapError }}</p>
      <Button type="submit" :disabled="submitting">{{ submitting ? '登录中…' : '登录' }}</Button>
      <p v-if="auth.appVersionLabel" class="app-version">SynapWiki {{ auth.appVersionLabel }}</p>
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
h1 { margin: 2px 0 4px; font-size: 20px; }
label { display: grid; gap: 6px; color: var(--text-muted); font-size: 13px; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
.error { color: #f87171; font-size: 13px; margin: 0; }
.app-version { margin: 4px 0 0; text-align: center; font-size: 11.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
