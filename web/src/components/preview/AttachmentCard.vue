<script setup lang="ts">
/**
 * 正文中的交互式附件卡片：默认折叠，避免一次加载多个大文件。
 */
import { ref } from 'vue'
import FilePreviewer from './FilePreviewer.vue'
import FilePreviewModal from './FilePreviewModal.vue'
import { classifyFile, formatFileSize } from './fileTypes'
import { pt } from './previewI18n'

const props = defineProps<{
  url: string
  filename: string
  contentType?: string
  sizeBytes?: number
  nativeEscape?: boolean
}>()

const expanded = ref(false)
const modalOpen = ref(false)
const downloadUrl = `${props.url}${props.url.includes('?') ? '&' : '?'}download=1`
</script>

<template>
  <div class="attach-card">
    <div class="head">
      <div>
        <strong>{{ filename }}</strong>
        <span class="badge">{{ classifyFile(filename, contentType) }}</span>
        <span class="muted">{{ formatFileSize(sizeBytes) }}</span>
      </div>
      <div class="actions">
        <button type="button" @click="expanded = !expanded">{{ expanded ? pt('collapse') : pt('expand') }}</button>
        <button type="button" @click="modalOpen = true">{{ pt('fullscreen') }}</button>
        <a :href="downloadUrl">{{ pt('download') }}</a>
      </div>
    </div>
    <FilePreviewer v-if="expanded" :url="url" :filename="filename" :content-type="contentType" :size-bytes="sizeBytes" />
    <FilePreviewModal :open="modalOpen" :url="url" :filename="filename" :content-type="contentType" :size-bytes="sizeBytes" :native-escape="nativeEscape" @close="modalOpen = false" />
  </div>
</template>

<style scoped>
.attach-card { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-surface, #161d2b); border-radius: 10px; padding: 10px 12px; margin: 12px 0; display: grid; gap: 8px; }
.head { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; align-items: center; }
.badge { margin-left: 8px; font-size: 11px; padding: 1px 6px; border-radius: 999px; background: var(--bg-elevated, #1e293b); }
.muted { margin-left: 8px; color: var(--text-muted, #94a3b8); font-size: 12px; }
.actions { display: flex; flex-wrap: wrap; gap: 6px; }
.actions button, .actions a { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 3px 8px; font-size: 12px; text-decoration: none; cursor: pointer; }
</style>
