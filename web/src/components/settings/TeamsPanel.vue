<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ExternalLink, Lock, Pencil, Plus, RefreshCw, Trash2, UserPlus, Users } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'
import { useSpaceStore, type SpaceItem } from '../../stores/space'
import { confirmDialog } from '../ui/dialog'

type SpaceMember = {
  space_id: string
  user_id: string
  role: 'admin' | 'editor' | 'viewer'
  joined_at: string
  username: string
  display_name: string
  email: string
  is_owner: boolean
}

type CandidateUser = {
  id: string
  username: string
  display_name: string
  email: string
  global_role: string
}

const auth = useAuthStore()
const spaces = useSpaceStore()
const router = useRouter()

const loading = ref(false)
const err = ref('')
const notice = ref('')

const createOpen = ref(false)
const creating = ref(false)
const slugTouched = ref(false)
const createForm = ref({
  name: '',
  slug: '',
  description: '',
  visibility: 'internal',
  default_view: 'tech_doc',
})

const editingId = ref<string | null>(null)
const savingEdit = ref(false)
const editForm = ref({
  name: '',
  description: '',
  visibility: 'internal',
  default_view: 'tech_doc',
})

const expandedSpaceId = ref<string | null>(null)
const memberLoading = ref(false)
const memberError = ref('')
const members = ref<SpaceMember[]>([])
const candidates = ref<CandidateUser[]>([])
const addUserId = ref('')
const addRole = ref<'admin' | 'editor' | 'viewer'>('editor')
const addingMember = ref(false)
const updatingMemberId = ref<string | null>(null)

const visibilityLabels: Record<string, string> = {
  private: '仅受邀成员',
  internal: '团队内可见',
  link: '链接可见',
  public: '公开访问',
}

const viewLabels: Record<string, string> = {
  tech_doc: '技术文档',
  rfc: 'RFC',
  faq: 'FAQ',
  blog: '博客',
  roadmap: '路线图',
}

const memberRoleLabels: Record<string, string> = {
  admin: '空间管理员',
  editor: '编辑者',
  viewer: '只读访客',
}

function suggestSlug(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
}

function onCreateNameInput() {
  if (!slugTouched.value) {
    createForm.value.slug = suggestSlug(createForm.value.name)
  }
}

async function loadSpaces() {
  loading.value = true
  err.value = ''
  try {
    await spaces.load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载空间列表失败'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingId.value = null
  slugTouched.value = false
  createForm.value = {
    name: '',
    slug: '',
    description: '',
    visibility: 'internal',
    default_view: 'tech_doc',
  }
  createOpen.value = true
  err.value = ''
  notice.value = ''
}

async function submitCreate() {
  const name = createForm.value.name.trim()
  const slug = createForm.value.slug.trim()
  if (!name || !slug) {
    err.value = '请填写空间名称与英文标识（slug）'
    return
  }
  creating.value = true
  err.value = ''
  notice.value = ''
  try {
    const created = await spaces.createTeam(name, slug, {
      description: createForm.value.description.trim(),
      visibility: createForm.value.visibility,
      default_view: createForm.value.default_view,
    })
    createOpen.value = false
    notice.value = `已创建团队空间「${created.name}」`
    await openMembers(created)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建团队空间失败'
  } finally {
    creating.value = false
  }
}

function toggleEdit(sp: SpaceItem) {
  err.value = ''
  notice.value = ''
  if (editingId.value === sp.id) {
    editingId.value = null
    return
  }
  createOpen.value = false
  editingId.value = sp.id
  editForm.value = {
    name: sp.name,
    description: sp.description ?? '',
    visibility: sp.visibility,
    default_view: sp.default_view,
  }
}

async function submitEdit(sp: SpaceItem) {
  const name = editForm.value.name.trim()
  if (!name) {
    err.value = '空间名称不能为空'
    return
  }
  savingEdit.value = true
  err.value = ''
  notice.value = ''
  try {
    const payload: Record<string, string> = {
      name,
      description: editForm.value.description.trim(),
      default_view: editForm.value.default_view,
    }
    if (sp.space_type === 'team') {
      payload.visibility = editForm.value.visibility
    }
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    editingId.value = null
    notice.value = `已更新空间「${name}」设置`
    await spaces.load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '更新空间设置失败'
  } finally {
    savingEdit.value = false
  }
}

async function loadMembersData(sp: SpaceItem) {
  memberLoading.value = true
  memberError.value = ''
  try {
    const list = await api<SpaceMember[]>(`/api/v1/spaces/${sp.id}/members`)
    members.value = list
    if (sp.can_manage_members) {
      const cands = await api<CandidateUser[]>(`/api/v1/spaces/${sp.id}/candidate-users`)
      candidates.value = cands
      if (!cands.some((c) => c.id === addUserId.value)) {
        addUserId.value = cands[0]?.id ?? ''
      }
    } else {
      candidates.value = []
      addUserId.value = ''
    }
  } catch (e) {
    memberError.value = e instanceof ApiClientError ? e.message : '加载成员列表失败'
    members.value = []
    candidates.value = []
  } finally {
    memberLoading.value = false
  }
}

async function openMembers(sp: SpaceItem) {
  if (expandedSpaceId.value === sp.id) {
    expandedSpaceId.value = null
    return
  }
  expandedSpaceId.value = sp.id
  addRole.value = 'editor'
  await loadMembersData(sp)
}

async function submitAddMember(sp: SpaceItem) {
  if (!addUserId.value) return
  addingMember.value = true
  memberError.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/spaces/${sp.id}/members`, {
      method: 'POST',
      body: JSON.stringify({ user_id: addUserId.value, role: addRole.value }),
    })
    notice.value = `已添加成员到「${sp.name}」`
    await loadMembersData(sp)
  } catch (e) {
    memberError.value = e instanceof ApiClientError ? e.message : '添加成员失败'
  } finally {
    addingMember.value = false
  }
}

async function changeMemberRole(sp: SpaceItem, member: SpaceMember, nextRole: 'admin' | 'editor' | 'viewer', target?: HTMLSelectElement) {
  if (member.role === nextRole) return
  updatingMemberId.value = member.user_id
  memberError.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/spaces/${sp.id}/members/${member.user_id}`, {
      method: 'PATCH',
      body: JSON.stringify({ role: nextRole }),
    })
    notice.value = `已将「${member.display_name}」角色调整为${memberRoleLabels[nextRole]}`
    await loadMembersData(sp)
  } catch (e) {
    if (target) target.value = member.role
    memberError.value = e instanceof ApiClientError ? e.message : '更新成员角色失败'
    await loadMembersData(sp)
  } finally {
    updatingMemberId.value = null
  }
}

async function removeMember(sp: SpaceItem, member: SpaceMember) {
  const confirmed = await confirmDialog({
    title: '移除空间成员',
    message: `确认将「${member.display_name}（@${member.username}）」移出空间「${sp.name}」？`,
    detail: '移除后该成员将不再能访问仅成员可见的团队文档。',
    confirmText: '确认移除',
    tone: 'danger',
  })
  if (!confirmed) return
  updatingMemberId.value = member.user_id
  memberError.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/spaces/${sp.id}/members/${member.user_id}`, { method: 'DELETE' })
    notice.value = `已将「${member.display_name}」移出「${sp.name}」`
    await loadMembersData(sp)
  } catch (e) {
    memberError.value = e instanceof ApiClientError ? e.message : '移除成员失败'
  } finally {
    updatingMemberId.value = null
  }
}

function enterSpace(sp: SpaceItem) {
  spaces.select(sp.id)
  void router.push('/app')
}

onMounted(() => void loadSpaces())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>团队与空间管理</h1>
        <p class="muted">创建与配置团队共享空间并维护成员权限。个人私有空间严格隔离，仅本人可见且严禁添加他人。</p>
      </div>
      <div class="head-actions">
        <button type="button" class="ghost" @click="loadSpaces">
          <RefreshCw :size="14" />
          刷新
        </button>
        <button type="button" class="primary" @click="openCreate">
          <Plus :size="15" />
          新建团队空间
        </button>
      </div>
    </div>

    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <section v-if="createOpen" class="card">
      <div class="card-title"><strong>新建团队共享空间</strong></div>
      <form class="form" @submit.prevent="submitCreate">
        <div class="form-grid">
          <label>
            空间名称
            <input v-model="createForm.name" required maxlength="80" placeholder="例如：核心交易架构" @input="onCreateNameInput" />
          </label>
          <label>
            空间标识（slug）
            <input v-model="createForm.slug" required maxlength="64" placeholder="例如：core-trading" @input="slugTouched = true" />
          </label>
        </div>
        <label>
          空间简介（可选）
          <input v-model="createForm.description" maxlength="200" placeholder="简短说明该空间沉淀的知识范围" />
        </label>
        <div class="form-grid">
          <label>
            可见性
            <select v-model="createForm.visibility">
              <option value="internal">团队内可见（全部登录成员可读）</option>
              <option value="private">仅受邀成员可见</option>
              <option value="link">链接可见（工作台仍限成员）</option>
              <option value="public">公开访问</option>
            </select>
          </label>
          <label>
            默认视图
            <select v-model="createForm.default_view">
              <option value="tech_doc">技术文档</option>
              <option value="rfc">RFC</option>
              <option value="faq">FAQ</option>
              <option value="blog">博客</option>
              <option value="roadmap">路线图</option>
            </select>
          </label>
        </div>
        <div class="actions">
          <button type="button" class="ghost" @click="createOpen = false">取消</button>
          <button type="submit" class="primary" :disabled="creating">{{ creating ? '创建中…' : '创建空间' }}</button>
        </div>
      </form>
    </section>

    <section class="section-block">
      <div class="section-head">
        <h2>团队共享空间</h2>
        <span class="count-pill">{{ spaces.team.length }} 个</span>
      </div>
      <div v-if="loading" class="muted">加载中…</div>
      <div v-else-if="!spaces.team.length" class="card muted">
        暂无可访问的团队共享空间。点击「新建团队空间」开始协作。
      </div>
      <div v-else class="space-list">
        <article v-for="sp in spaces.team" :key="sp.id" class="card space-card">
          <div class="space-head">
            <div class="space-info">
              <div class="title-line">
                <strong>{{ sp.name }}</strong>
                <code class="slug">{{ sp.slug }}</code>
                <span class="pill">{{ visibilityLabels[sp.visibility] || sp.visibility }}</span>
                <span class="pill">{{ viewLabels[sp.default_view] || sp.default_view }}</span>
                <span class="pill" :class="sp.can_manage ? 'accent' : ''">{{ sp.can_manage ? '可管理' : '只读' }}</span>
              </div>
              <p v-if="sp.description" class="desc">{{ sp.description }}</p>
            </div>
            <div class="card-actions">
              <button type="button" class="ghost" @click="enterSpace(sp)">
                <ExternalLink :size="14" />
                进入
              </button>
              <button v-if="sp.can_manage" type="button" class="ghost" :class="{ active: editingId === sp.id }" @click="toggleEdit(sp)">
                <Pencil :size="14" />
                {{ editingId === sp.id ? '收起' : '编辑' }}
              </button>
              <button type="button" class="ghost" :class="{ active: expandedSpaceId === sp.id }" @click="openMembers(sp)">
                <Users :size="14" />
                {{ expandedSpaceId === sp.id ? '收起成员' : '成员管理' }}
              </button>
            </div>
          </div>

          <form v-if="editingId === sp.id && sp.can_manage" class="sub-panel form" @submit.prevent="submitEdit(sp)">
            <div class="form-grid">
              <label>
                空间名称
                <input v-model="editForm.name" required maxlength="80" />
              </label>
              <label>
                简介
                <input v-model="editForm.description" maxlength="200" placeholder="可选" />
              </label>
            </div>
            <div class="form-grid">
              <label>
                可见性
                <select v-model="editForm.visibility">
                  <option value="internal">团队内可见</option>
                  <option value="private">仅受邀成员可见</option>
                  <option value="link">链接可见</option>
                  <option value="public">公开访问</option>
                </select>
              </label>
              <label>
                默认视图
                <select v-model="editForm.default_view">
                  <option value="tech_doc">技术文档</option>
                  <option value="rfc">RFC</option>
                  <option value="faq">FAQ</option>
                  <option value="blog">博客</option>
                  <option value="roadmap">路线图</option>
                </select>
              </label>
            </div>
            <div class="actions">
              <button type="button" class="ghost" @click="editingId = null">取消</button>
              <button type="submit" class="primary" :disabled="savingEdit">{{ savingEdit ? '保存中…' : '保存设置' }}</button>
            </div>
          </form>

          <div v-if="expandedSpaceId === sp.id" class="sub-panel">
            <div class="member-head">
              <strong>空间成员</strong>
              <span v-if="!memberLoading" class="muted">{{ members.length }} 人</span>
            </div>
            <p v-if="memberError" class="err-banner">{{ memberError }}</p>

            <form v-if="sp.can_manage_members" class="add-member-bar" @submit.prevent="submitAddMember(sp)">
              <select v-if="candidates.length" v-model="addUserId" class="grow" aria-label="选择要添加的用户">
                <option v-for="u in candidates" :key="u.id" :value="u.id">
                  {{ u.display_name }}（@{{ u.username }} · {{ u.email }}）
                </option>
              </select>
              <span v-else class="muted grow">
                全部现有用户均已加入该空间。
                <RouterLink v-if="auth.isAdmin" class="inline-link" to="/app/settings?section=users">去邀请新成员</RouterLink>
              </span>
              <select v-if="candidates.length" v-model="addRole" aria-label="选择成员角色">
                <option value="editor">编辑者</option>
                <option value="admin">空间管理员</option>
                <option value="viewer">只读访客</option>
              </select>
              <button v-if="candidates.length" type="submit" class="primary" :disabled="addingMember || !addUserId">
                <UserPlus :size="14" />
                {{ addingMember ? '添加中…' : '添加成员' }}
              </button>
            </form>

            <div v-if="memberLoading" class="muted">正在加载成员…</div>
            <p v-else-if="!members.length" class="muted">暂无显式成员记录。</p>
            <div v-else class="member-list">
              <div v-for="m in members" :key="m.user_id" class="member-row">
                <div class="member-info">
                  <div class="title-line">
                    <strong>{{ m.display_name }}</strong>
                    <span class="muted">@{{ m.username }}</span>
                    <span v-if="m.is_owner" class="pill owner">拥有者</span>
                  </div>
                  <span class="meta">{{ m.email }} · 加入于 {{ new Date(m.joined_at).toLocaleDateString() }}</span>
                </div>
                <div class="member-actions">
                  <select
                    v-if="sp.can_manage_members && !m.is_owner"
                    :value="m.role"
                    :disabled="updatingMemberId === m.user_id"
                    aria-label="调整成员角色"
                    @change="changeMemberRole(sp, m, ($event.target as HTMLSelectElement).value as 'admin' | 'editor' | 'viewer', $event.target as HTMLSelectElement)"
                  >
                    <option value="admin">空间管理员</option>
                    <option value="editor">编辑者</option>
                    <option value="viewer">只读访客</option>
                  </select>
                  <span v-else class="pill">{{ memberRoleLabels[m.role] || m.role }}</span>
                  <button
                    v-if="sp.can_manage_members && !m.is_owner"
                    type="button"
                    class="ghost danger"
                    :disabled="updatingMemberId === m.user_id"
                    @click="removeMember(sp, m)"
                  >
                    <Trash2 :size="14" />
                    移除
                  </button>
                </div>
              </div>
            </div>
          </div>
        </article>
      </div>
    </section>

    <section class="section-block">
      <div class="section-head">
        <h2>个人私有空间</h2>
        <span class="count-pill">{{ spaces.personal.length }} 个</span>
      </div>
      <div v-if="!spaces.personal.length && !loading" class="card muted">暂无个人私有空间。</div>
      <div v-else class="space-list">
        <article v-for="sp in spaces.personal" :key="sp.id" class="card space-card">
          <div class="space-head">
            <div class="space-info">
              <div class="title-line">
                <Lock :size="14" class="lock-icon" />
                <strong>{{ sp.name }}</strong>
                <code class="slug">{{ sp.slug }}</code>
                <span class="pill">{{ viewLabels[sp.default_view] || sp.default_view }}</span>
                <span class="pill isolated">仅本人可见 · 严禁添加成员</span>
              </div>
              <p v-if="sp.description" class="desc">{{ sp.description }}</p>
            </div>
            <div class="card-actions">
              <button type="button" class="ghost" @click="enterSpace(sp)">
                <ExternalLink :size="14" />
                进入
              </button>
              <button type="button" class="ghost" :class="{ active: editingId === sp.id }" @click="toggleEdit(sp)">
                <Pencil :size="14" />
                {{ editingId === sp.id ? '收起' : '编辑' }}
              </button>
            </div>
          </div>

          <form v-if="editingId === sp.id" class="sub-panel form" @submit.prevent="submitEdit(sp)">
            <div class="form-grid">
              <label>
                空间名称
                <input v-model="editForm.name" required maxlength="80" />
              </label>
              <label>
                默认视图
                <select v-model="editForm.default_view">
                  <option value="tech_doc">技术文档</option>
                  <option value="rfc">RFC</option>
                  <option value="faq">FAQ</option>
                  <option value="blog">博客</option>
                  <option value="roadmap">路线图</option>
                </select>
              </label>
            </div>
            <label>
              简介
              <input v-model="editForm.description" maxlength="200" placeholder="可选" />
            </label>
            <div class="actions">
              <button type="button" class="ghost" @click="editingId = null">取消</button>
              <button type="submit" class="primary" :disabled="savingEdit">{{ savingEdit ? '保存中…' : '保存设置' }}</button>
            </div>
          </form>
        </article>
      </div>
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 18px; }
.head-row, .section-head, .space-head, .member-head, .member-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.head-actions, .card-actions, .member-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
h2 { margin: 0; font-size: 15px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.section-block { display: grid; gap: 10px; }
.count-pill { font-size: 11px; color: var(--text-muted); background: var(--bg-elevated); border-radius: 999px; padding: 2px 8px; }
.space-list { display: grid; gap: 10px; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
.card-title strong { font-size: 14px; }
.space-info, .member-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
.title-line { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.lock-icon { color: var(--text-muted); flex-shrink: 0; }
.slug { font-size: 11.5px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 4px; padding: 1px 6px; color: var(--text-secondary); }
.desc { margin: 0; font-size: 12.5px; color: var(--text-secondary); }
.meta { font-size: 12px; color: var(--text-muted); }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); white-space: nowrap; }
.pill.accent { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.pill.owner { background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.pill.isolated { background: var(--accent-warning-soft); color: var(--accent-warning); }
.sub-panel { border-top: 1px solid var(--border-subtle); padding-top: 12px; display: grid; gap: 10px; }
.form { display: grid; gap: 12px; }
.form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
input, select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
input:focus, select:focus { outline: none; border-color: var(--accent-primary); }
.add-member-bar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
.grow { flex: 1; min-width: 200px; }
.inline-link { color: var(--accent-primary); text-decoration: none; font-weight: 500; margin-left: 4px; }
.inline-link:hover { text-decoration: underline; }
.member-list { display: grid; gap: 8px; }
.member-row { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 9px; padding: 10px 12px; }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; white-space: nowrap; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.active { border-color: var(--border-strong); background: var(--bg-elevated); }
.ghost.danger { color: var(--accent-danger); }
@media (max-width: 640px) {
  .form-grid { grid-template-columns: 1fr; }
  .add-member-bar { flex-direction: column; align-items: stretch; }
  .grow { min-width: 0; width: 100%; }
}
</style>
