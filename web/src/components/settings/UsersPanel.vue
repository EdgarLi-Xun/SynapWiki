<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Check, Copy, Link2, Pencil, RefreshCw, Search, Trash2, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'
import { confirmDialog } from '../ui/dialog'

type ManagedUser = {
  id: string
  email: string
  username: string
  display_name: string
  global_role: 'admin' | 'member' | 'viewer'
  created_at: string
}

type InviteItem = {
  id: string
  token_prefix: string
  role: 'member' | 'viewer'
  created_by: string
  creator_name: string
  expires_at: string
  consumed_at: string | null
  consumed_by: string | null
  consumer_name: string | null
  status: 'active' | 'consumed' | 'expired'
  created_at: string
}

type CreatedInvite = {
  id: string
  token: string
  role: string
  expires_at: string
  invite_url: string
}

const auth = useAuthStore()

const users = ref<ManagedUser[]>([])
const invites = ref<InviteItem[]>([])
const loading = ref(false)
const err = ref('')
const notice = ref('')

const searchQuery = ref('')
const inviteFilter = ref<'all' | 'active' | 'consumed' | 'expired'>('all')
const inviteRole = ref<'member' | 'viewer'>('member')
const inviteExpiry = ref('168h')
const creatingInvite = ref(false)
const latestInvite = ref<{ url: string; token: string; expiresAt: string; role: string } | null>(null)

const editingUserId = ref<string | null>(null)
const editDisplayName = ref('')
const updatingUserId = ref<string | null>(null)
const revokingInviteId = ref<string | null>(null)

const roleLabels: Record<string, string> = {
  admin: '管理员',
  member: '成员',
  viewer: '访客',
}

const inviteStatusLabels: Record<string, string> = {
  active: '有效',
  consumed: '已使用',
  expired: '已过期',
}

const adminCount = computed(() => users.value.filter((u) => u.global_role === 'admin').length)
const activeInviteCount = computed(() => invites.value.filter((i) => i.status === 'active').length)

const filteredUsers = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return users.value
  return users.value.filter(
    (u) =>
      u.display_name.toLowerCase().includes(q) ||
      u.username.toLowerCase().includes(q) ||
      u.email.toLowerCase().includes(q),
  )
})

const filteredInvites = computed(() => {
  if (inviteFilter.value === 'all') return invites.value
  return invites.value.filter((i) => i.status === inviteFilter.value)
})

async function loadAll() {
  if (!auth.isAdmin) return
  loading.value = true
  err.value = ''
  try {
    const [uList, iList] = await Promise.all([
      api<ManagedUser[]>('/api/v1/users'),
      api<InviteItem[]>('/api/v1/auth/invites'),
    ])
    users.value = uList
    invites.value = iList
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载用户与邀请数据失败'
  } finally {
    loading.value = false
  }
}

async function copyText(text: string, label: string) {
  notice.value = ''
  err.value = ''
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    notice.value = `已复制${label}`
  } catch {
    err.value = `复制失败，请手动选中复制${label}`
  }
}

async function createInvite() {
  creatingInvite.value = true
  err.value = ''
  notice.value = ''
  try {
    const res = await api<CreatedInvite>('/api/v1/auth/invites', {
      method: 'POST',
      body: JSON.stringify({ role: inviteRole.value, expires_in: inviteExpiry.value }),
    })
    latestInvite.value = {
      url: `${window.location.origin}${res.invite_url}`,
      token: res.token,
      expiresAt: res.expires_at,
      role: res.role,
    }
    notice.value = '已生成新的邀请链接，请及时复制发送给受邀成员。'
    invites.value = await api<InviteItem[]>('/api/v1/auth/invites')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '生成邀请链接失败'
  } finally {
    creatingInvite.value = false
  }
}

async function revokeInvite(item: InviteItem) {
  const confirmed = await confirmDialog({
    title: '撤销邀请链接',
    message: `确认撤销前缀为「${item.token_prefix}」的邀请链接？`,
    detail: '撤销后该链接将立即失效，无法用于注册。',
    confirmText: '确认撤销',
    tone: 'danger',
  })
  if (!confirmed) return
  revokingInviteId.value = item.id
  err.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/auth/invites/${item.id}`, { method: 'DELETE' })
    notice.value = '已撤销邀请链接'
    invites.value = await api<InviteItem[]>('/api/v1/auth/invites')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '撤销邀请失败'
  } finally {
    revokingInviteId.value = null
  }
}

function startEditName(user: ManagedUser) {
  editingUserId.value = user.id
  editDisplayName.value = user.display_name
}

function cancelEditName() {
  editingUserId.value = null
  editDisplayName.value = ''
}

async function saveDisplayName(user: ManagedUser) {
  const next = editDisplayName.value.trim()
  if (!next) {
    err.value = '显示名不能为空'
    return
  }
  updatingUserId.value = user.id
  err.value = ''
  notice.value = ''
  try {
    const updated = await api<ManagedUser>(`/api/v1/users/${user.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ display_name: next }),
    })
    users.value = users.value.map((item) => (item.id === user.id ? updated : item))
    if (auth.user?.id === user.id) {
      await auth.fetchMe()
    }
    cancelEditName()
    notice.value = `已更新「${updated.display_name}」的显示名`
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '更新显示名失败'
  } finally {
    updatingUserId.value = null
  }
}

async function changeRole(user: ManagedUser, nextRole: 'admin' | 'member' | 'viewer', target?: HTMLSelectElement) {
  if (user.global_role === nextRole) return
  if (user.id === auth.user?.id && nextRole !== 'admin') {
    const confirmed = await confirmDialog({
      title: '确认调整自己的角色',
      message: `确认将当前账号角色从「管理员」调整为「${roleLabels[nextRole]}」？`,
      detail: '生效后你将失去全局系统设置与用户管理权限。',
      confirmText: '确认调整',
      tone: 'warning',
    })
    if (!confirmed) {
      if (target) target.value = user.global_role
      return
    }
  }
  updatingUserId.value = user.id
  err.value = ''
  notice.value = ''
  try {
    const updated = await api<ManagedUser>(`/api/v1/users/${user.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ global_role: nextRole }),
    })
    users.value = users.value.map((item) => (item.id === user.id ? updated : item))
    notice.value = `已将「${updated.display_name}」全局角色更新为${roleLabels[nextRole]}（会话刷新后完整生效）`
    if (auth.user?.id === user.id) {
      await auth.fetchMe()
    }
  } catch (e) {
    if (target) target.value = user.global_role
    err.value = e instanceof ApiClientError ? e.message : '修改角色失败'
  } finally {
    updatingUserId.value = null
  }
}

onMounted(() => void loadAll())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>用户与邀请管理</h1>
        <p class="muted">管理全局用户角色与注册邀请链接。全局角色变更立即落库，目标用户的访问令牌刷新后（默认 15 分钟内）完整生效。</p>
      </div>
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="loadAll">
        <RefreshCw :size="14" />
        刷新
      </button>
    </div>

    <p v-if="!auth.isAdmin" class="info-banner">当前账号不是全局管理员，仅管理员可查看用户列表、调整角色与管理邀请链接。</p>

    <template v-else>
      <p v-if="err" class="err-banner">{{ err }}</p>
      <p v-if="notice" class="ok-banner">{{ notice }}</p>

      <section class="stats-grid" aria-label="用户与邀请概览">
        <div class="stat-card">
          <span class="stat-label">系统用户</span>
          <strong class="stat-val">{{ users.length }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">管理员</span>
          <strong class="stat-val">{{ adminCount }}</strong>
        </div>
        <div class="stat-card">
          <span class="stat-label">有效邀请</span>
          <strong class="stat-val">{{ activeInviteCount }}</strong>
        </div>
      </section>

      <section class="card">
        <strong>邀请新成员</strong>
        <form class="invite-form" @submit.prevent="createInvite">
          <label>
            注册后角色
            <select v-model="inviteRole">
              <option value="member">成员（可创建与编辑团队文档）</option>
              <option value="viewer">访客（默认只读）</option>
            </select>
          </label>
          <label>
            有效期
            <select v-model="inviteExpiry">
              <option value="24h">24 小时</option>
              <option value="168h">7 天</option>
              <option value="720h">30 天</option>
            </select>
          </label>
          <button type="submit" class="primary" :disabled="creatingInvite">
            <Link2 :size="14" />
            {{ creatingInvite ? '生成中…' : '生成邀请链接' }}
          </button>
        </form>

        <div v-if="latestInvite" class="generated-box">
          <div class="gen-head">
            <strong>新生成的邀请（{{ roleLabels[latestInvite.role] || latestInvite.role }} · 有效期至 {{ new Date(latestInvite.expiresAt).toLocaleString() }}）</strong>
          </div>
          <div class="copy-row">
            <code>{{ latestInvite.url }}</code>
            <button type="button" class="ghost" @click="copyText(latestInvite.url, '邀请链接')">
              <Copy :size="14" />
              复制链接
            </button>
            <button type="button" class="ghost" @click="copyText(latestInvite.token, '邀请码')">
              <Copy :size="14" />
              复制邀请码
            </button>
          </div>
        </div>
      </section>

      <section class="card">
        <div class="section-head">
          <strong>邀请记录</strong>
          <div class="filter-bar">
            <button
              v-for="tab in (['all', 'active', 'consumed', 'expired'] as const)"
              :key="tab"
              type="button"
              class="filter-pill"
              :class="{ active: inviteFilter === tab }"
              @click="inviteFilter = tab"
            >
              {{ tab === 'all' ? '全部' : inviteStatusLabels[tab] }}
            </button>
          </div>
        </div>
        <div v-if="loading" class="muted">加载中…</div>
        <p v-else-if="!filteredInvites.length" class="muted">暂无符合条件的邀请记录。</p>
        <div v-else class="item-list">
          <div v-for="item in filteredInvites" :key="item.id" class="list-row">
            <div class="row-info">
              <div class="title-line">
                <code>{{ item.token_prefix }}…</code>
                <span class="pill">{{ roleLabels[item.role] || item.role }}</span>
                <span class="pill" :class="`status-${item.status}`">{{ inviteStatusLabels[item.status] }}</span>
              </div>
              <span class="meta">
                由 {{ item.creator_name }} 创建于 {{ new Date(item.created_at).toLocaleString() }} ·
                过期时间 {{ new Date(item.expires_at).toLocaleString() }}
                <template v-if="item.consumer_name"> · 使用人 {{ item.consumer_name }}</template>
              </span>
            </div>
            <button
              v-if="item.status === 'active'"
              type="button"
              class="ghost danger"
              :disabled="revokingInviteId === item.id"
              @click="revokeInvite(item)"
            >
              <Trash2 :size="14" />
              撤销
            </button>
          </div>
        </div>
      </section>

      <section class="card">
        <div class="section-head">
          <strong>系统用户</strong>
          <label class="search-box">
            <Search :size="14" />
            <input v-model="searchQuery" placeholder="按显示名 / 用户名 / 邮箱筛选" />
          </label>
        </div>
        <div v-if="loading" class="muted">加载中…</div>
        <p v-else-if="!filteredUsers.length" class="muted">没有匹配的用户。</p>
        <div v-else class="item-list">
          <div v-for="u in filteredUsers" :key="u.id" class="list-row">
            <div class="row-info">
              <div v-if="editingUserId === u.id" class="inline-edit">
                <input v-model="editDisplayName" maxlength="80" aria-label="修改显示名" @keyup.enter="saveDisplayName(u)" />
                <button type="button" class="ghost" :disabled="updatingUserId === u.id" @click="saveDisplayName(u)">
                  <Check :size="14" />
                  保存
                </button>
                <button type="button" class="ghost" @click="cancelEditName">
                  <X :size="14" />
                  取消
                </button>
              </div>
              <div v-else class="title-line">
                <strong>{{ u.display_name }}</strong>
                <span class="muted">@{{ u.username }}</span>
                <span v-if="u.id === auth.user?.id" class="pill self">当前用户</span>
                <button type="button" class="icon-btn" title="修改显示名" aria-label="修改显示名" @click="startEditName(u)">
                  <Pencil :size="13" />
                </button>
              </div>
              <span class="meta">{{ u.email }} · 注册于 {{ new Date(u.created_at).toLocaleDateString() }}</span>
            </div>
            <div class="row-actions">
              <select
                :value="u.global_role"
                :disabled="updatingUserId === u.id"
                aria-label="修改全局角色"
                @change="changeRole(u, ($event.target as HTMLSelectElement).value as 'admin' | 'member' | 'viewer', $event.target as HTMLSelectElement)"
              >
                <option value="admin">管理员</option>
                <option value="member">成员</option>
                <option value="viewer">访客</option>
              </select>
            </div>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .section-head, .list-row, .copy-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.stats-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.stat-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px 14px; display: grid; gap: 4px; }
.stat-label { font-size: 12px; color: var(--text-muted); }
.stat-val { font-size: 22px; font-variant-numeric: tabular-nums; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
.invite-form { display: flex; flex-wrap: wrap; gap: 12px; align-items: flex-end; }
.invite-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); min-width: 210px; flex: 1; }
input, select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
input:focus, select:focus { outline: none; border-color: var(--accent-primary); }
.generated-box { border: 1px solid var(--accent-success); background: var(--accent-success-soft); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.gen-head strong { font-size: 12.5px; color: var(--accent-success); }
.copy-row code { flex: 1; min-width: 200px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 7px 10px; font-size: 12px; word-break: break-all; }
.filter-bar { display: flex; flex-wrap: wrap; gap: 6px; }
.filter-pill { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-secondary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
.filter-pill.active { border-color: var(--border-strong); background: var(--bg-elevated); color: var(--text-primary); font-weight: 600; }
.search-box { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 8px; padding: 0 10px; color: var(--text-muted); min-width: 240px; }
.search-box:focus-within { border-color: var(--accent-primary); }
.search-box input { border: 0; padding: 6px 0; background: transparent; width: 100%; }
.item-list { display: grid; gap: 8px; }
.list-row { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 9px; padding: 10px 12px; }
.row-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
.row-actions, .inline-edit { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.title-line { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.title-line code { font-size: 12px; background: var(--bg-surface); border: 1px solid var(--border-subtle); padding: 1px 6px; border-radius: 4px; }
.meta { font-size: 12px; color: var(--text-muted); }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); white-space: nowrap; }
.pill.self { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.pill.status-active { background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.pill.status-consumed { background: var(--accent-soft); color: var(--accent-primary); }
.pill.status-expired { background: var(--bg-elevated); color: var(--text-muted); }
.icon-btn { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: 3px; border-radius: 5px; display: inline-flex; align-items: center; }
.icon-btn:hover { color: var(--text-primary); background: var(--bg-elevated); }
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: var(--accent-danger); }
@media (max-width: 640px) {
  .stats-grid { grid-template-columns: 1fr; }
  .invite-form label { min-width: 0; width: 100%; }
  .search-box { width: 100%; min-width: 0; }
}
</style>
