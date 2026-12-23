<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { ApiClientError } from '../lib/api'

const auth = useAuthStore()
const router = useRouter()
const tab = ref<'init' | 'restore'>('init')
const step = ref(1)
const error = ref('')
const submitting = ref(false)

const email = ref('')
const username = ref('')
const displayName = ref('')
const password = ref('')
const spaceName = ref('个人空间')
const spaceSlug = ref('')
const modelName = ref('')
const modelProvider = ref('ollama')
const modelBaseUrl = ref('http://127.0.0.1:11434')
const modelIdentifier = ref('')
const modelApiKey = ref('')

async function submit() {
  error.value = ''
  submitting.value = true
  try {
    await auth.setupInit({
      admin: {
        email: email.value,
        username: username.value,
        display_name: displayName.value,
        password: password.value,
      },
      space: {
        name: spaceName.value,
        slug: spaceSlug.value || `personal-${username.value}`,
      },
      model: modelName.value
        ? {
            name: modelName.value,
            model_type: 'chat',
            provider: modelProvider.value,
            base_url: modelBaseUrl.value,
            model_identifier: modelIdentifier.value,
            api_key: modelApiKey.value,
            is_local: modelProvider.value === 'ollama',
          }
        : null,
    })
    await router.push('/app')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '初始化失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <main class="page">
    <section class="card">
      <p class="eyebrow">初始化</p>
      <h1>欢迎使用 SynapWiki</h1>
      <div class="tabs">
        <button type="button" :class="{ active: tab === 'init' }" @click="tab = 'init'">从零开始</button>
        <button type="button" :class="{ active: tab === 'restore' }" @click="tab = 'restore'">从备份恢复</button>
      </div>

      <div v-if="tab === 'restore'" class="muted">
        备份包一键恢复将在后续阶段接入。当前请先完成从零初始化。
      </div>

      <form v-else class="form" @submit.prevent="step < 3 ? step += 1 : submit()">
        <p class="muted">第 {{ step }} / 3 步</p>
        <template v-if="step === 1">
          <label>邮箱<input v-model="email" type="email" required /></label>
          <label>用户名<input v-model="username" required /></label>
          <label>显示名<input v-model="displayName" required /></label>
          <label>密码<input v-model="password" type="password" minlength="8" required /></label>
        </template>
        <template v-else-if="step === 2">
          <label>默认个人空间名称<input v-model="spaceName" required /></label>
          <label>空间标识<input v-model="spaceSlug" placeholder="personal-admin" /></label>
        </template>
        <template v-else>
          <p class="muted">可选：配置初始模型。也可以稍后在设置中完成。</p>
          <label>模型名称<input v-model="modelName" placeholder="可留空跳过" /></label>
          <label>提供方<input v-model="modelProvider" /></label>
          <label>Base URL<input v-model="modelBaseUrl" /></label>
          <label>模型标识<input v-model="modelIdentifier" /></label>
          <label>API Key<input v-model="modelApiKey" type="password" /></label>
        </template>
        <p v-if="error" class="error">{{ error }}</p>
        <div class="actions">
          <button v-if="step > 1" type="button" class="ghost" @click="step -= 1">上一步</button>
          <button type="submit" :disabled="submitting">{{ step < 3 ? '下一步' : '完成初始化' }}</button>
        </div>
      </form>
    </section>
  </main>
</template>

<style scoped>
.page { min-height: 100vh; display: grid; place-items: center; padding: 24px; }
.card { width: min(520px, 100%); background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 28px; }
.eyebrow { color: var(--accent-primary); letter-spacing: 0.08em; text-transform: uppercase; font-size: 12px; }
h1 { margin: 8px 0 16px; }
.tabs, .actions { display: flex; gap: 8px; margin-bottom: 16px; }
.form { display: grid; gap: 12px; }
label { display: grid; gap: 6px; color: var(--text-muted); }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; }
button.active, .ghost { background: var(--bg-elevated); color: var(--text-primary); border: 1px solid var(--border-subtle); }
.muted { color: var(--text-muted); }
.error { color: #f87171; }
</style>
