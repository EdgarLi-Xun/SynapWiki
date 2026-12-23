<script setup lang="ts">
import { ref } from 'vue'
import { RouterLink } from 'vue-router'

const username = ref('')
const password = ref('')
</script>

<template>
  <main class="page">
    <form class="card" @submit.prevent>
      <p class="eyebrow">登录</p>
      <h1>进入工作台</h1>
      <label>
        用户名
        <input v-model="username" autocomplete="username" />
      </label>
      <label>
        密码
        <input v-model="password" type="password" autocomplete="current-password" />
      </label>
      <button type="submit">登录</button>
      <RouterLink class="link" to="/setup">返回初始化</RouterLink>
    </form>
  </main>
</template>

<style scoped>
.page {
  min-height: 100vh;
  display: grid;
  place-items: center;
  padding: 24px;
}
.card {
  width: min(420px, 100%);
  display: grid;
  gap: 12px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: 16px;
  padding: 28px;
}
.eyebrow {
  color: var(--accent-primary);
  letter-spacing: 0.08em;
  text-transform: uppercase;
  font-size: 12px;
  margin: 0;
}
h1 {
  margin: 0 0 8px;
}
label {
  display: grid;
  gap: 6px;
  color: var(--text-muted);
}
input {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 10px 12px;
}
button {
  border: 0;
  border-radius: 8px;
  padding: 10px 12px;
  background: var(--accent-primary);
  color: #fff;
  cursor: pointer;
}
.link {
  color: var(--accent-primary);
}
</style>
