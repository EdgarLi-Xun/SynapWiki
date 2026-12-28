<script setup lang="ts">
/**
 * 统一附件预览分发器：图片直接走 URL，其余类型再拉取 ArrayBuffer 并懒加载查看器。
 */
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { canPreview, classifyFile, formatFileSize } from './fileTypes'
import { pt } from './previewI18n'

const props = defineProps<{
  url: string
  filename: string
  contentType?: string
  sizeBytes?: number
}>()

const PdfViewer = defineAsyncComponent(() => import('./PdfViewer.vue'))
const DocxViewer = defineAsyncComponent(() => import('./DocxViewer.vue'))
const SheetViewer = defineAsyncComponent(() => import('./SheetViewer.vue'))
const TextViewer = defineAsyncComponent(() => import('./TextViewer.vue'))

const loading = ref(true)
const error = ref('')
const buffer = ref<ArrayBuffer | null>(null)
const kind = computed(() => classifyFile(props.filename, props.contentType || ''))
const downloadUrl = computed(() => props.url.includes('?') ? `${props.url}&download=1` : `${props.url}?download=1`)

async function load() {
  loading.value = true
  error.value = ''
  buffer.value = null
  if (kind.value === 'image') {
    loading.value = false
    return
  }
  if (!canPreview(props.filename, props.contentType || '')) {
    loading.value = false
    return
  }
  try {
    const res = await fetch(props.url, { credentials: 'include' })
    if (!res.ok) throw new Error(String(res.status))
    buffer.value = await res.arrayBuffer()
  } catch {
    error.value = pt('loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(() => { void load() })
watch(() => props.url, () => { void load() })
</script>

<template>
  <div class="file-previewer">
    <p v-if="loading" class="muted">{{ pt('loading') }}</p>
    <p v-else-if="error" class="err">{{ error }} <a :href="downloadUrl">{{ pt('download') }}</a></p>
    <img v-else-if="kind === 'image'" :src="url" :alt="filename" class="image" />
    <PdfViewer v-else-if="kind === 'pdf' && buffer" :data="buffer" :filename="filename" :download-url="downloadUrl" />
    <DocxViewer v-else-if="kind === 'docx' && buffer" :data="buffer" :download-url="downloadUrl" />
    <SheetViewer v-else-if="kind === 'sheet' && buffer" :data="buffer" :filename="filename" :download-url="downloadUrl" />
    <TextViewer v-else-if="kind === 'text' && buffer" :data="buffer" :download-url="downloadUrl" />
    <div v-else class="fallback">
      <strong>{{ filename }}</strong>
      <span class="muted">{{ contentType }} · {{ formatFileSize(sizeBytes) }}</span>
      <p>{{ kind === 'legacy-office' ? pt('legacyHint') : kind === 'pptx' ? pt('pptxHint') : pt('unsupported') }}</p>
      <a :href="downloadUrl">{{ pt('download') }}</a>
    </div>
  </div>
</template>

<style scoped>
.file-previewer { min-width: 0; }
.image { max-width: 100%; border-radius: 8px; }
.fallback { display: grid; gap: 8px; padding: 12px; border: 1px solid var(--border-subtle, #2a3548); border-radius: 8px; background: var(--bg-surface, #161d2b); }
.fallback a { color: var(--accent-primary, #3b82f6); }
.muted { color: var(--text-muted, #94a3b8); font-size: 13px; }
.err { color: #f87171; }
</style>
