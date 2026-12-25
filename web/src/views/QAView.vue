<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { Activity, ArrowLeft, ChevronDown, Cpu, KeyRound, Moon, Sun } from 'lucide-vue-next'
import QAPanel from '../components/qa-drawer/QAPanel.vue'
import { api } from '../lib/api'
import { useAuthStore } from '../stores/auth'
import { useSpaceStore } from '../stores/space'
import { useThemeStore } from '../stores/theme'

type ModelSummary = {
  id: string
  model_types?: string[]
  model_type: string
}

const auth = useAuthStore()
const spaces = useSpaceStore()
const theme = useThemeStore()
const route = useRoute()
const router = useRouter()

const modelList = ref<ModelSummary[]>([])

const initialTab = computed<'chat' | 'inspector'>(() =>
  route.query.tab === 'inspector' ? 'inspector' : 'chat',
)

const modelStatus = computed(() => {
  const hasType = (t: string) =>
    modelList.value.some((m) =>
      (Array.isArray(m.model_types) && m.model_types.length > 0 ? m.model_types : [m.model_type]).includes(t),
    )
  const hasChat = hasType('chat')
  const hasEmbed = hasType('embedding')
  if (hasChat && hasEmbed) return { label: 'Chat + Embedding 已配置', cls: 'dot-ok' }
  if (hasChat) return { label: '待配置 Embedding', cls: 'dot-warn' }
  if (hasEmbed) return { label: '待配置 Chat', cls: 'dot-warn' }
  return { label: '模型待配置', cls: 'dot-muted' }
})

const currentSpaceName = computed(() => spaces.current?.name ?? '全库问答')

onMounted(async () => {
  if (!spaces.currentId) {
    await spaces.load()
  }
  try {
    modelList.value = await api<ModelSummary[]>('/api/v1/models')
  } catch {
    modelList.value = []
  }
})

function openDoc(docId: string) {
  void router.push({ path: '/app', query: { doc: docId } })
}

function onTabChange(tab: 'chat' | 'inspector') {
  const nextQuery = { ...route.query }
  if (tab === 'inspector') nextQuery.tab = 'inspector'
  else delete nextQuery.tab
  if ((route.query.tab ?? undefined) !== (nextQuery.tab ?? undefined)) {
    void router.replace({ query: nextQuery })
  }
}

async function toggleMode() {
  theme.mode = theme.resolvedMode === 'dark' ? 'light' : 'dark'
  if (auth.isAuthenticated) {
    try {
      await theme.syncToServer()
    } catch {
      // keep local preference even if remote sync fails
    }
  }
}
</script>

<template>
  <div class="qa-page">
    <header class="qa-top">
      <div class="qa-top-left">
        <RouterLink class="top-back" to="/app" title="返回工作台">
          <ArrowLeft :size="15" />
          <span class="back-label">返回工作台</span>
        </RouterLink>
        <span class="top-divider" aria-hidden="true" />
        <div class="brand">
          <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="22" height="22" />
          <strong class="brand-title">AI 知识库问答</strong>
        </div>
      </div>

      <div class="qa-top-right">
        <div v-if="spaces.personal.length || spaces.team.length" class="space-wrap">
          <select
            class="space-select"
            :value="spaces.currentId"
            aria-label="切换知识空间"
            @change="spaces.select(($event.target as HTMLSelectElement).value)"
          >
            <optgroup v-if="spaces.personal.length" label="个人私有空间">
              <option v-for="sp in spaces.personal" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
            </optgroup>
            <optgroup v-if="spaces.team.length" label="团队共享空间">
              <option v-for="sp in spaces.team" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
            </optgroup>
          </select>
          <ChevronDown :size="13" class="space-caret" aria-hidden="true" />
        </div>

        <nav class="ai-nav-group" aria-label="AI 配置与接入">
          <RouterLink class="nav-link" to="/app/settings?section=models" :title="`模型管理 · ${modelStatus.label}`">
            <Cpu :size="14" />
            <span class="nav-label">模型</span>
            <span class="status-dot" :class="modelStatus.cls" />
          </RouterLink>
          <RouterLink class="nav-link" to="/app/settings?section=usage" title="AI 调用指标与用量">
            <Activity :size="14" />
            <span class="nav-label">用量</span>
          </RouterLink>
          <RouterLink class="nav-link" to="/app/settings?section=tokens" title="PAT 与 MCP 接入">
            <KeyRound :size="14" />
            <span class="nav-label">MCP</span>
          </RouterLink>
        </nav>

        <button type="button" class="icon-btn" title="切换亮/暗模式" aria-label="切换亮/暗模式" @click="toggleMode">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="15" />
          <Moon v-else :size="15" />
        </button>
      </div>
    </header>

    <div class="qa-body">
      <QAPanel
        :current-space-id="spaces.currentId"
        :space-name="currentSpaceName"
        :initial-tab="initialTab"
        @open-doc="openDoc"
        @saved-note="openDoc"
        @tab-change="onTabChange"
      />
    </div>
  </div>
</template>

<style scoped>
.qa-page {
  height: 100vh;
  height: 100dvh;
  display: grid;
  grid-template-rows: 52px minmax(0, 1fr);
  background: var(--bg-canvas);
  color: var(--text-primary);
  overflow: hidden;
}
.qa-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 16px;
  background: var(--bg-chrome);
  border-bottom: 1px solid var(--border-subtle);
  min-width: 0;
}
.qa-top-left,
.qa-top-right {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.top-back {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 9px;
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  color: var(--text-secondary);
  text-decoration: none;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}
.top-back:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}
.top-divider {
  width: 1px;
  height: 16px;
  background: var(--border-subtle);
  flex-shrink: 0;
}
.brand {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.brand-mark {
  width: 22px;
  height: 22px;
  border-radius: var(--radius-xs);
  object-fit: contain;
  flex-shrink: 0;
}
.brand-title {
  font-size: 13.5px;
  font-weight: 600;
  letter-spacing: -0.01em;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.space-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  min-width: 0;
}
.space-select {
  height: 30px;
  max-width: 180px;
  padding: 0 26px 0 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  outline: none;
  appearance: none;
  -webkit-appearance: none;
  box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}
.space-select:hover { border-color: var(--border-strong); }
.space-select:focus { border-color: var(--accent-primary); box-shadow: 0 0 0 3px var(--accent-soft); }
.space-caret {
  position: absolute;
  right: 8px;
  color: var(--text-muted);
  pointer-events: none;
}
.ai-nav-group {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border-radius: var(--radius-sm);
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  flex-shrink: 0;
}
.nav-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 8px;
  border-radius: var(--radius-xs);
  color: var(--text-secondary);
  text-decoration: none;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  transition: background-color 0.12s ease, color 0.12s ease, box-shadow 0.12s ease;
}
.nav-link:hover {
  background: var(--bg-surface);
  color: var(--text-primary);
  box-shadow: var(--shadow-xs);
}
.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}
.status-dot.dot-ok { background: var(--accent-success); box-shadow: 0 0 5px var(--accent-success); }
.status-dot.dot-warn { background: var(--accent-warning); box-shadow: 0 0 5px var(--accent-warning); }
.status-dot.dot-muted { background: var(--text-muted); }
.icon-btn {
  width: 30px;
  height: 30px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}
.icon-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}
.qa-body {
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
@media (max-width: 760px) {
  .qa-top { padding: 0 10px; gap: 6px; }
  .back-label, .nav-label, .top-divider { display: none; }
  .top-back { width: 30px; padding: 0; justify-content: center; }
  .brand-title { font-size: 13px; }
  .space-select { max-width: 120px; padding-left: 8px; }
  .nav-link { padding: 0 6px; }
}
@media (max-width: 480px) {
  .brand-title { display: none; }
  .space-select { max-width: 108px; }
}
</style>
