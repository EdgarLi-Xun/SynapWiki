<script setup lang="ts">
/**
 * 文档附件栏：列出当前文档附件，支持预览、插入正文、下载、删除与继续上传。
 */
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../../lib/api'
import { confirmDialog } from '../ui/dialog'
import FilePreviewModal from './FilePreviewModal.vue'
import { classifyFile, formatFileSize } from './fileTypes'

type AttachmentItem = {
  id: string
  filename: string
  content_type: string
  size_bytes: number
  url: string
  created_at?: string
}

const props = defineProps<{ docId: string; spaceId: string; canWrite?: boolean }>()
const emit = defineEmits<{ insert: [markdown: string]; changed: [] }>()
const { t } = useI18n()
const items = ref<AttachmentItem[]>([])
const preview = ref<AttachmentItem | null>(null)
const inputRef = ref<HTMLInputElement | null>(null)
const busy = ref(false)
const error = ref('')
const accept = '.pdf,.docx,.xlsx,.csv,.pptx,.doc,.xls,.ppt,.txt,.md,.json,.yaml,.yml,.xml,.log,.png,.jpg,.jpeg,.gif,.webp'

async function load() {
  if (!props.docId) {
    items.value = []
    return
  }
  error.value = ''
  try {
    items.value = await api<AttachmentItem[]>(`/api/v1/documents/${props.docId}/attachments`)
  } catch (err) {
    items.value = []
    error.value = err instanceof Error ? err.message : t('workspace.attachments.loadFailed')
  }
}

async function upload(file: File) {
  busy.value = true
  try {
    const form = new FormData()
    form.set('file', file)
    form.set('space_id', props.spaceId)
    form.set('document_id', props.docId)
    await api('/api/v1/assets', { method: 'POST', body: form })
    await load()
    emit('changed')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('workspace.attachments.uploadFailed')
  } finally {
    busy.value = false
  }
}

async function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) await upload(file)
}

async function remove(item: AttachmentItem) {
  const ok = await confirmDialog({
    title: t('workspace.attachments.deleteTitle'),
    message: t('workspace.attachments.deleteMessage', { name: item.filename }),
    tone: 'danger',
  })
  if (!ok) return
  try {
    await api(`/api/v1/assets/${item.id}`, { method: 'DELETE' })
    await load()
    emit('changed')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('workspace.attachments.deleteFailed')
  }
}

onMounted(() => { void load() })
watch(() => props.docId, () => { void load() })
defineExpose({ reload: load })
</script>

<template>
  <section class="attach-bar">
    <header>
      <strong>{{ t('workspace.attachments.title') }}</strong>
      <button v-if="canWrite !== false" type="button" :disabled="busy" @click="inputRef?.click()">{{ t('workspace.attachments.upload') }}</button>
      <input ref="inputRef" type="file" hidden :accept="accept" @change="onPick" />
    </header>
    <p v-if="error" class="err">{{ error }}</p>
    <p v-if="!items.length" class="muted">{{ t('workspace.attachments.empty') }}</p>
    <ul v-else>
      <li v-for="item in items" :key="item.id">
        <div>
          <strong>{{ item.filename }}</strong>
          <span class="muted">{{ classifyFile(item.filename, item.content_type) }} · {{ formatFileSize(item.size_bytes) }}</span>
        </div>
        <div class="actions">
          <button type="button" @click="preview = item">{{ t('workspace.attachments.preview') }}</button>
          <button type="button" @click="emit('insert', `[${item.filename}](${item.url})`)">{{ t('workspace.attachments.insert') }}</button>
          <a :href="`${item.url}?download=1`">{{ t('workspace.attachments.download') }}</a>
          <button v-if="canWrite !== false" type="button" @click="remove(item)">{{ t('workspace.attachments.delete') }}</button>
        </div>
      </li>
    </ul>
    <FilePreviewModal
      v-if="preview"
      :open="Boolean(preview)"
      :url="preview.url"
      :filename="preview.filename"
      :content-type="preview.content_type"
      :size-bytes="preview.size_bytes"
      @close="preview = null"
    />
  </section>
</template>

<style scoped>
.attach-bar { margin: 16px 0; padding: 12px; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-surface); display: grid; gap: 8px; }
header { display: flex; justify-content: space-between; gap: 8px; align-items: center; }
ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; }
li { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; padding: 8px; border: 1px solid var(--border-subtle); border-radius: 8px; }
.actions { display: flex; flex-wrap: wrap; gap: 6px; }
button, a { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 8px; font-size: 12px; text-decoration: none; cursor: pointer; }
.muted { color: var(--text-muted); font-size: 12px; margin-left: 8px; }
.err { color: #f87171; font-size: 12px; margin: 0; }
</style>
