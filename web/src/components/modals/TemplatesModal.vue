<script setup lang="ts">
import { ref, watch } from 'vue'
import { FileCode2, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'

type Template = {
  id: string
  name: string
  doc_type: string
  content_md: string
  built_in: boolean
}

const props = defineProps<{ open: boolean; spaceId?: string; spaceName?: string }>()
const emit = defineEmits<{ close: []; created: [docId: string] }>()

const auth = useAuthStore()
const items = ref<Template[]>([])
const branch = ref('main')
const title = ref('')
const err = ref('')
const busy = ref(false)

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

watch(() => props.open, (v) => { if (v) void load() })
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="mask" @click.self="emit('close')">
      <div class="modal">
        <header>
          <div class="h-title"><FileCode2 :size="17" /><strong>从模板新建文档</strong></div>
          <button type="button" class="icon" @click="emit('close')"><X :size="16" /></button>
        </header>
        <div class="row">
          <input v-model="title" placeholder="新文档标题（留空则使用模板名）" />
          <input v-model="branch" placeholder="分支变量（默认 main）" style="max-width:160px" />
        </div>
        <p v-if="err" class="err">{{ err }}</p>
        <div class="grid">
          <article v-for="tpl in items" :key="tpl.id" class="card">
            <strong>{{ tpl.name }}</strong>
            <span class="meta">{{ tpl.doc_type }} · {{ tpl.built_in ? '内置' : '自定义' }}</span>
            <button type="button" class="primary" :disabled="busy || !spaceId" @click="applyTemplate(tpl)">套用</button>
          </article>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.55); z-index: 100; display: grid; place-items: center; }
.modal { width: min(620px, 94vw); max-height: 80vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 18px; display: grid; gap: 12px; overflow: auto; }
header, .h-title, .row { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
.row input { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(175px, 1fr)); gap: 10px; }
.card { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 6px; }
.meta { font-size: 11px; color: var(--text-muted); }
.icon { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
.primary { border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 6px 10px; cursor: pointer; font-size: 12px; }
.err { margin: 0; color: #f87171; font-size: 12px; }
</style>