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
      <p class="eyebrow">登录</p>
      <h1>进入工作台</h1>
      <label>
        用户名或邮箱
        <input v-model="username" autocomplete="username" required />
      </label>
      <label>
        密码
        <input v-model="password" type="password" autocomplete="current-password" required />
      </label>
      <p v-if="error || auth.bootstrapError" class="error">{{ error || auth.bootstrapError }}</p>
      <Button type="submit" :disabled="submitting">登录</Button>
      <RouterLink class="link" to="/register">持有邀请码？前往注册</RouterLink>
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
