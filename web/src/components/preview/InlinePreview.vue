<script setup lang="ts">
/**
 * 行内附件链接旁的快捷预览按钮，点击后打开全屏预览弹窗。
 */
import { ref } from 'vue'
import FilePreviewModal from './FilePreviewModal.vue'
import { pt } from './previewI18n'

defineProps<{
  url: string
  filename: string
  contentType?: string
  sizeBytes?: number
  nativeEscape?: boolean
}>()
const open = ref(false)
</script>

<template>
  <span class="inline-preview">
    <button type="button" @click="open = true">{{ pt('preview') }}</button>
    <FilePreviewModal :open="open" :url="url" :filename="filename" :content-type="contentType" :size-bytes="sizeBytes" :native-escape="nativeEscape" @close="open = false" />
  </span>
</template>

<style scoped>
.inline-preview button { margin-left: 4px; border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--accent-primary, #3b82f6); border-radius: 6px; padding: 0 6px; font-size: 12px; cursor: pointer; }
</style>
