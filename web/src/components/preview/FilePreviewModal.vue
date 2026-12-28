<script setup lang="ts">
/**
 * 全屏附件预览弹窗。站内与公开站均使用原生 Esc 关闭，避免依赖主 SPA 弹窗层。
 */
import { onBeforeUnmount, watch } from 'vue'
import FilePreviewer from './FilePreviewer.vue'
import { formatFileSize } from './fileTypes'
import { pt } from './previewI18n'

const props = defineProps<{
  open: boolean
  url: string
  filename: string
  contentType?: string
  sizeBytes?: number
  nativeEscape?: boolean
}>()
const emit = defineEmits<{ close: [] }>()

function onKey(event: KeyboardEvent) {
  if (props.open && event.key === 'Escape') emit('close')
}
watch(() => props.open, (open) => {
  if (open) window.addEventListener('keydown', onKey)
  else window.removeEventListener('keydown', onKey)
}, { immediate: true })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="mask" @click.self="emit('close')">
      <div class="modal" role="dialog" aria-modal="true">
        <header>
          <div>
            <strong>{{ filename }}</strong>
            <span class="badge">{{ contentType || 'file' }}</span>
            <span class="muted">{{ formatFileSize(sizeBytes) }}</span>
          </div>
          <div class="actions">
            <a :href="url + (url.includes('?') ? '&' : '?') + 'download=1'">{{ pt('download') }}</a>
            <button type="button" @click="emit('close')">{{ pt('close') }}</button>
          </div>
        </header>
        <FilePreviewer :url="url" :filename="filename" :content-type="contentType" :size-bytes="sizeBytes" />
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: rgba(2, 6, 23, 0.72); z-index: 140; display: grid; place-items: center; padding: 12px; }
.modal { width: min(1100px, 100%); max-height: 94vh; overflow: auto; background: var(--bg-surface, #161d2b); color: var(--text-primary, #e2e8f0); border: 1px solid var(--border-subtle, #2a3548); border-radius: 14px; padding: 14px; display: grid; gap: 12px; }
header { display: flex; justify-content: space-between; gap: 12px; flex-wrap: wrap; align-items: center; }
.badge { margin-left: 8px; font-size: 11px; padding: 2px 6px; border-radius: 999px; background: var(--bg-elevated, #1e293b); }
.muted { margin-left: 8px; color: var(--text-muted, #94a3b8); font-size: 12px; }
.actions { display: flex; gap: 8px; }
.actions a, .actions button { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 4px 10px; text-decoration: none; cursor: pointer; }
</style>
