<script setup lang="ts">
import { onMounted } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ArrowLeft, Settings } from 'lucide-vue-next'
import QAPanel from '../components/qa-drawer/QAPanel.vue'
import { useSpaceStore } from '../stores/space'

const spaces = useSpaceStore()
const router = useRouter()

onMounted(async () => {
  if (!spaces.currentId) {
    await spaces.load()
  }
})

function openDoc(docId: string) {
  void router.push({ path: '/app', query: { doc: docId } })
}
</script>

<template>
  <div class="qa-page">
    <header class="qa-top">
      <RouterLink class="back" to="/app">
        <ArrowLeft :size="16" />
        返回工作台
      </RouterLink>
      <strong>AI 知识库问答</strong>
      <RouterLink class="settings-link" to="/app/settings">
        <Settings :size="15" />
        模型设置
      </RouterLink>
    </header>
    <div class="qa-body">
      <QAPanel :current-space-id="spaces.currentId" @open-doc="openDoc" @saved-note="openDoc" />
    </div>
  </div>
</template>

<style scoped>
.qa-page { height: 100vh; display: grid; grid-template-rows: 52px minmax(0, 1fr); background: var(--bg-canvas); color: var(--text-primary); }
.qa-top { display: flex; align-items: center; gap: 16px; padding: 0 20px; background: var(--bg-chrome); border-bottom: 1px solid var(--border-subtle); }
.back, .settings-link { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
.settings-link { margin-left: auto; color: var(--text-muted); }
.qa-body {
  min-height: 0; padding: 16px;
  background-color: var(--bg-canvas);
  background-image: var(--canvas-pattern);
  background-size: var(--canvas-pattern-size);
}
.qa-body :deep(.qa-shell) {
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  overflow: hidden;
  background: var(--bg-surface);
  box-shadow: var(--shadow-sm);
}
</style>
