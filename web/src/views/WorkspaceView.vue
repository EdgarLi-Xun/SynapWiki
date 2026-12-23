<script setup lang="ts">
import { useThemeStore } from '../stores/theme'

const theme = useThemeStore()
</script>

<template>
  <div class="workspace">
    <aside class="sidebar">
      <strong>SynapWiki</strong>
      <p class="muted">空间</p>
      <button type="button" class="space active">个人空间</button>
      <button type="button" class="space">团队空间</button>
    </aside>
    <section class="main">
      <header>
        <h1>工作台</h1>
        <button type="button" @click="theme.mode = theme.mode === 'dark' ? 'light' : 'dark'">
          切换主题
        </button>
      </header>
      <p class="muted">Week 1 骨架：左侧空间切换栏与主题切换已就位，文档树与编辑器后续接入。</p>
    </section>
  </div>
</template>

<style scoped>
.workspace {
  min-height: 100vh;
  display: grid;
  grid-template-columns: 240px 1fr;
}
.sidebar {
  background: var(--bg-surface);
  border-right: 1px solid var(--border-subtle);
  padding: 20px;
  display: grid;
  align-content: start;
  gap: 8px;
}
.space {
  text-align: left;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 8px 10px;
}
.space.active {
  border-color: var(--accent-primary);
}
.main {
  padding: 24px;
}
header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.muted {
  color: var(--text-muted);
}
button {
  cursor: pointer;
}
</style>
