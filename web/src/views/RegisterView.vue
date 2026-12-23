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
      <p class="eyebrow">邀请注册</p>
      <h1>加入 SynapWiki</h1>
      <label>邀请码<input v-model="invite" required /></label>
      <label>邮箱<input v-model="email" type="email" required /></label>
      <label>用户名<input v-model="username" required /></label>
      <label>显示名<input v-model="displayName" required /></label>
      <label>密码<input v-model="password" type="password" minlength="8" required /></label>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="submit" :disabled="submitting">注册并进入工作台</button>
      <RouterLink class="link" to="/login">已有账号？前往登录</RouterLink>
    </form>
  </main>
</template>

<style scoped>
.page { min-height: 100vh; display: grid; place-items: center; padding: 24px; }
.card { width: min(420px, 100%); display: grid; gap: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 28px; }
.eyebrow { color: var(--accent-primary); letter-spacing: 0.08em; text-transform: uppercase; font-size: 12px; margin: 0; }
h1 { margin: 0 0 8px; }
label { display: grid; gap: 6px; color: var(--text-muted); }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; }
.link { color: var(--accent-primary); }
.error { color: #f87171; margin: 0; }
</style>
