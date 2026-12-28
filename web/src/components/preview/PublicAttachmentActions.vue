<script setup lang="ts">
/**
 * 公开附件区的预览按钮与全屏弹窗，供 public-preview 入口挂载。
 */
import { ref } from 'vue'
import FilePreviewModal from './FilePreviewModal.vue'
import { pt } from './previewI18n'

defineProps<{
  url: string
  filename: string
  contentType?: string
  sizeBytes?: number
}>()
const open = ref(false)
</script>

<template>
  <span class="pub-preview-actions">
    <button type="button" class="pub-preview-btn" @click="open = true">{{ pt('preview') }}</button>
    <FilePreviewModal
      :open="open"
      :url="url"
      :filename="filename"
      :content-type="contentType"
      :size-bytes="sizeBytes"
      native-escape
      @close="open = false"
    />
  </span>
</template>
