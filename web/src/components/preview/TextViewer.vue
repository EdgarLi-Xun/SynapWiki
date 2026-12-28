<script setup lang="ts">
/**
 * 纯文本 / JSON / YAML 等只读预览，使用文本节点渲染，避免未消毒 HTML 注入。
 */
import { computed, ref } from 'vue'
import { pt } from './previewI18n'

const props = defineProps<{ data: ArrayBuffer; downloadUrl: string }>()
const wrap = ref(true)
const copied = ref(false)
const text = computed(() => new TextDecoder('utf-8', { fatal: false }).decode(props.data))

async function copyText() {
  await navigator.clipboard?.writeText(text.value)
  copied.value = true
  window.setTimeout(() => { copied.value = false }, 1500)
}
</script>

<template>
  <div class="text-viewer">
    <div class="toolbar">
      <button type="button" @click="copyText">{{ copied ? pt('copied') : pt('copy') }}</button>
      <button type="button" @click="wrap = !wrap">{{ wrap ? pt('unwrap') : pt('wrap') }}</button>
      <a :href="downloadUrl">{{ pt('download') }}</a>
    </div>
    <pre :class="{ wrap }">{{ text }}</pre>
  </div>
</template>

<style scoped>
.text-viewer { display: grid; gap: 8px; min-width: 0; }
.toolbar { display: flex; flex-wrap: wrap; gap: 6px; }
.toolbar button, .toolbar a { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 4px 8px; font-size: 12px; text-decoration: none; }
pre { margin: 0; padding: 12px; overflow: auto; max-height: 72vh; background: var(--bg-canvas, #0f141e); border: 1px solid var(--border-subtle, #2a3548); border-radius: 8px; font-family: ui-monospace, Consolas, monospace; font-size: 12.5px; white-space: pre; }
pre.wrap { white-space: pre-wrap; word-break: break-word; }
</style>
