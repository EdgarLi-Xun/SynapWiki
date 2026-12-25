<script setup lang="ts">
import { ref, watch } from 'vue'
import { FileCode2, Plus, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'
import { useSpaceStore } from '../../stores/space'
import TeamSyncModal from './TeamSyncModal.vue'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

type Template = {
  id: string
  space_id?: string | null
  owner_id?: string | null
  name: string
  doc_type: string
  content_md: string
  built_in: boolean
}

const props = defineProps<{ open: boolean; spaceId?: string; spaceName?: string }>()
const emit = defineEmits<{ close: []; created: [docId: string] }>()

const auth = useAuthStore()
const spaces = useSpaceStore()
const items = ref<Template[]>([])
const syncOpen = ref(false)
const syncTpl = ref<Template | null>(null)

function canSyncTemplate(tpl: Template) {
  if (tpl.built_in || !spaces.hasWritableTeam) return false
  const owned = !tpl.owner_id || tpl.owner_id === auth.user?.id
  const personalScope = !tpl.space_id || spaces.isPersonalSpace(tpl.space_id)
  return owned && personalScope
}

function openTemplateSync(tpl: Template) {
  syncTpl.value = tpl
  syncOpen.value = true
}
const branch = ref('main')
const title = ref('')
const err = ref('')
const busy = ref(false)
const createOpen = ref(false)
const newName = ref('')
const newDocType = ref('tech_doc')
const newContent = ref('')

async function load() {
  err.value = ''
  try {
    const qs = props.spaceId ? `?space_id=${props.spaceId}` : ''
    items.value = await api<Template[]>(`/api/v1/templates${qs}`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载模板失败'
  }
}

async function applyTemplate(tpl: Template) {
  if (!props.spaceId) return
  busy.value = true
  err.value = ''
  try {
    const rendered = await api<{ content_md: string }>('/api/v1/templates/preview', {
      method: 'POST',
      body: JSON.stringify({
        content_md: tpl.content_md,
        author: auth.user?.display_name || auth.user?.username || 'author',
        space: props.spaceName || '',
        branch: branch.value.trim() || 'main',
      }),
    })
    const doc = await api<{ id: string }>(`/api/v1/spaces/${props.spaceId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: title.value.trim() || tpl.name,
        doc_type: tpl.doc_type,
        content_md: rendered.content_md,
      }),
    })
    title.value = ''
    emit('created', doc.id)
    emit('close')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '套用模板失败'
  } finally {
    busy.value = false
  }
}

async function createTemplate() {
  if (!newName.value.trim() || !newContent.value.trim()) return
  err.value = ''
  try {
    await api('/api/v1/templates', {
      method: 'POST',
      body: JSON.stringify({
        space_id: props.spaceId || null,
        name: newName.value.trim(),
        doc_type: newDocType.value,
        content_md: newContent.value,
      }),
    })
    newName.value = ''
    newContent.value = ''
    createOpen.value = false
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建模板失败'
  }
}

async function deleteTemplate(tpl: Template) {
  if (tpl.built_in) return
  const confirmed = await confirmDialog({
    title: '删除模板',
    message: `确认删除模板「${tpl.name}」？`,
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  err.value = ''
  try {
    await api(`/api/v1/templates/${tpl.id}`, { method: 'DELETE' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '删除模板失败（仅创建者可删）'
  }
}

useEscapeLayer(() => props.open && !syncOpen.value, () => emit('close'), 100)
watch(() => props.open, (v) => {
  if (v) {
    if (!spaces.team.length) void spaces.load().catch(() => {})
    void load()
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" aria-label="从模板新建文档">
          <header>
            <div class="h-title"><FileCode2 :size="17" /><strong>从模板新建文档</strong></div>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>
          <div class="row">
            <input v-model="title" placeholder="新文档标题（留空则使用模板名）" />
            <input v-model="branch" placeholder="分支变量（默认 main）" style="max-width:140px" />
            <button type="button" class="ghost" @click="createOpen = !createOpen"><Plus :size="13" />新建模板</button>
          </div>
          <form v-if="createOpen" class="create-box" @submit.prevent="createTemplate">
            <div class="row">
              <input v-model="newName" required placeholder="自定义模板名" />
              <select v-model="newDocType">
                <option value="tech_doc">技术文档</option>
                <option value="rfc">RFC / ADR</option>
                <option value="faq">排障 FAQ</option>
                <option value="blog">技术博客</option>
              </select>
            </div>
            <textarea v-model="newContent" rows="4" required placeholder="支持 {{date}} / {{author}} / {{space}} / {{branch}}" />
            <div class="row" style="justify-content:flex-end">
              <button type="button" class="ghost" @click="createOpen = false">取消</button>
              <button type="submit" class="primary">保存模板</button>
            </div>
          </form>
          <p v-if="err" class="err">{{ err }}</p>
          <div class="grid">
            <article v-for="tpl in items" :key="tpl.id" class="card">
              <div class="card-top">
                <strong>{{ tpl.name }}</strong>
                <button v-if="!tpl.built_in" type="button" class="icon danger" title="删除" aria-label="删除模板" @click="deleteTemplate(tpl)"><Trash2 :size="12" /></button>
              </div>
              <span class="meta">{{ tpl.doc_type }} · {{ tpl.built_in ? '内置' : !tpl.space_id ? '仅自己' : '自定义' }}</span>
              <div class="card-btns">
                <button type="button" class="primary" :disabled="busy || !spaceId" @click="applyTemplate(tpl)">套用</button>
                <button
                  v-if="canSyncTemplate(tpl)"
                  type="button"
                  class="ghost"
                  title="同步此模板到团队空间"
                  @click="openTemplateSync(tpl)"
                >
                  <Users :size="12" />
                  同步
                </button>
              </div>
            </article>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
  <TeamSyncModal
    :open="syncOpen"
    source-kind="template"
    :source-id="syncTpl?.id"
    :default-title="syncTpl?.name"
    @close="syncOpen = false"
    @synced="load"
  />
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: center; padding: 16px; }
.modal { width: min(620px, 100%); max-height: 82vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; overflow: auto; box-shadow: var(--shadow-lg); }
header, .h-title, .row { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
.row input, .row select, .create-box textarea { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; }
.create-box { display: grid; gap: 8px; padding: 10px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; }
.card-top { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.card-btns { display: flex; gap: 6px; align-items: center; }
.card-btns .primary { flex: 1; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(175px, 1fr)); gap: 10px; }
.card { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 6px; }
.meta { font-size: 11px; color: var(--text-muted); }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.icon.danger { width: 24px; height: 24px; color: var(--accent-danger); }
.icon.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
.ghost { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 6px 10px; cursor: pointer; font-size: 12px; }
.ghost:hover { background: var(--bg-elevated); }
.primary { border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 6px 10px; cursor: pointer; font-size: 12px; }
.err { margin: 0; color: var(--accent-danger); font-size: 12px; }
</style>