<script setup lang="ts">
import { RouterLink } from 'vue-router'
</script>

<template>
  <main class="page">
    <section class="card">
      <p class="eyebrow">初始化</p>
      <h1>欢迎使用 SynapWiki</h1>
      <p class="muted">首次启动将在此完成管理员账号、默认空间与可选模型配置。</p>
      <ol>
        <li>创建管理员账号</li>
        <li>创建默认个人空间</li>
        <li>可选：配置模型或导入备份</li>
      </ol>
      <RouterLink class="link" to="/login">已初始化？前往登录</RouterLink>
    </section>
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
  width: min(480px, 100%);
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
}
h1 {
  margin: 8px 0 12px;
}
.muted,
li {
  color: var(--text-muted);
}
.link {
  color: var(--accent-primary);
}
</style>
