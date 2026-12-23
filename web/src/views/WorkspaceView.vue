<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  BookOpen,
  Bot,
  FolderTree,
  HelpCircle,
  Map,
  Moon,
  Search,
  Sun,
} from 'lucide-vue-next'
import { useAuthStore } from '../stores/auth'
import { useSpaceStore } from '../stores/space'
import { useThemeStore, type ThemePreset } from '../stores/theme'
import { api } from '../lib/api'

const auth = useAuthStore()
const spaces = useSpaceStore()
const theme = useThemeStore()
const router = useRouter()
const qaOpen = ref(true)
const inviteUrl = ref('')
const presets: ThemePreset[] = ['midnight', 'emerald', 'slate', 'paper']

const views = [
  { id: 'rfc', label: '技术方案 RFC / ADR', icon: BookOpen },
  { id: 'tech_doc', label: '工程手册 Tech Docs', icon: FolderTree },
  { id: 'faq', label: '排障 FAQ / Troubleshooting', icon: HelpCircle },
  { id: 'blog', label: '技术博客 Blog', icon: BookOpen },
  { id: 'roadmap', label: '学习路线图 Roadmap & 打卡', icon: Map },
]

const currentName = computed(() => spaces.current?.name ?? '未选择空间')

onMounted(async () => {
  await spaces.load()
})

async function logout() {
  await auth.logout()
  await router.push('/login')
}

async function changePreset(preset: ThemePreset) {
  theme.setPreset(preset)
  if (auth.isAuthenticated) {
    await theme.syncToServer()
  }
}

async function createInvite() {
  const data = await api<{ invite_url: string; token: string }>('/api/v1/auth/invites', {
    method: 'POST',
    body: JSON.stringify({ role: 'member', expires_in: '168h' }),
  })
  inviteUrl.value = `${window.location.origin}${data.invite_url}`
}
</script>

<template>
  <div class="shell">
    <header class="topbar">
      <strong class="logo">SynapWiki</strong>
      <label class="search">
        <Search :size="16" />
        <input placeholder="全局搜索与混合检索 (Ctrl + K)" disabled />
        <kbd>⌘K</kbd>
      </label>
      <div class="top-actions">
        <span class="badge">模型待配置</span>
        <button type="button" class="icon" @click="theme.mode = theme.resolvedMode === 'dark' ? 'light' : 'dark'">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="16" />
          <Moon v-else :size="16" />
        </button>
        <div class="presets">
          <button
            v-for="preset in presets"
            :key="preset"
            type="button"
            :class="{ active: theme.preset === preset }"
            @click="changePreset(preset)"
          >
            {{ preset }}
          </button>
        </div>
        <span class="user">{{ auth.user?.display_name }}</span>
        <button type="button" class="ghost" @click="logout">退出</button>
      </div>
    </header>

    <div class="crumb">
      <span>{{ currentName }}</span>
      <span>›</span>
      <span>工作台</span>
      <span class="spacer" />
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="createInvite">生成邀请链接</button>
      <span v-if="inviteUrl" class="invite">{{ inviteUrl }}</span>
    </div>

    <div class="body" :class="{ 'qa-collapsed': !qaOpen }">
      <aside class="sidebar">
        <p class="muted">空间</p>
        <button
          v-for="item in spaces.personal"
          :key="item.id"
          type="button"
          class="space"
          :class="{ active: item.id === spaces.currentId }"
          @click="spaces.select(item.id)"
        >
          {{ item.name }} · 个人
        </button>
        <button
          v-for="item in spaces.team"
          :key="item.id"
          type="button"
          class="space"
          :class="{ active: item.id === spaces.currentId }"
          @click="spaces.select(item.id)"
        >
          {{ item.name }} · 团队
        </button>

        <p class="muted">知识视图</p>
        <button v-for="view in views" :key="view.id" type="button" class="view">
          <component :is="view.icon" :size="14" />
          {{ view.label }}
        </button>

        <p class="muted">目录树</p>
        <div class="placeholder">目录树将在 Phase 1.2 接入</div>
        <div class="footer muted">存储与备份状态将在后续阶段接入</div>
      </aside>

      <section class="main">
        <h1>{{ currentName }}</h1>
        <p class="muted">Phase 1.1 主壳已就绪。文档编辑、检索与问答将在后续阶段接入。</p>
      </section>

      <aside v-if="qaOpen" class="qa">
        <div class="qa-head">
          <Bot :size="16" />
          <strong>AI 问答</strong>
          <button type="button" class="ghost" @click="qaOpen = false">收起</button>
        </div>
        <p class="muted">问答抽屉将在 Phase 1.4 接入。</p>
      </aside>
      <button v-else type="button" class="qa-toggle" @click="qaOpen = true">AI</button>
    </div>
  </div>
</template>

<style scoped>
.shell { min-height: 100vh; display: grid; grid-template-rows: 56px 40px 1fr; background: var(--bg-canvas); color: var(--text-primary); }
.topbar, .crumb { display: flex; align-items: center; gap: 12px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-surface); }
.logo { min-width: 120px; }
.search { flex: 1; display: flex; align-items: center; gap: 8px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 999px; padding: 6px 12px; color: var(--text-muted); }
.search input { flex: 1; border: 0; background: transparent; color: var(--text-primary); outline: none; }
.top-actions, .presets { display: flex; align-items: center; gap: 8px; }
.badge { background: color-mix(in srgb, var(--accent-success) 20%, transparent); color: var(--accent-success); border-radius: 999px; padding: 4px 10px; font-size: 12px; }
.body { display: grid; grid-template-columns: 260px 1fr 320px; min-height: 0; }
.body.qa-collapsed { grid-template-columns: 260px 1fr 48px; }
.sidebar, .qa, .main { padding: 16px; }
.sidebar, .qa { background: var(--bg-surface); }
.sidebar { border-right: 1px solid var(--border-subtle); display: grid; align-content: start; gap: 8px; }
.qa { border-left: 1px solid var(--border-subtle); }
.space, .view, .ghost, .icon, .presets button, .qa-toggle { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; cursor: pointer; text-align: left; }
.view { display: flex; align-items: center; gap: 8px; }
.space.active, .presets button.active { border-color: var(--accent-primary); }
.muted, .placeholder, .footer { color: var(--text-muted); }
.footer { margin-top: 16px; font-size: 12px; }
.qa-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; }
.qa-toggle { margin: 16px 8px; }
.invite { font-size: 12px; color: var(--accent-primary); overflow: hidden; text-overflow: ellipsis; }
.spacer { flex: 1; }
@media (max-width: 960px) {
  .body, .body.qa-collapsed { grid-template-columns: 1fr; }
  .sidebar, .qa { display: none; }
}
</style>
