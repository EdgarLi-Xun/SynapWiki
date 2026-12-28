<script setup lang="ts">
/**
 * 基于 docx-preview 的 Word 预览器，使用浅色纸张容器保证暗色主题下仍可读。
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { pt } from './previewI18n'

const props = defineProps<{ data: ArrayBuffer; downloadUrl: string }>()
const host = ref<HTMLDivElement | null>(null)
const loading = ref(true)
const error = ref('')
const scale = ref(1)
const baseWidth = ref(0)
const baseHeight = ref(0)
let resizeObserver: ResizeObserver | null = null

function measureBase() {
  if (!host.value) return
  baseWidth.value = host.value.scrollWidth
  baseHeight.value = host.value.scrollHeight
}

const spacerStyle = computed(() => {
  if (!baseWidth.value || !baseHeight.value) return undefined
  return {
    width: `${Math.ceil(baseWidth.value * scale.value)}px`,
    height: `${Math.ceil(baseHeight.value * scale.value)}px`,
  }
})

const scaleBoxStyle = computed(() => ({
  width: baseWidth.value ? `${baseWidth.value}px` : undefined,
  transform: `scale(${scale.value})`,
}))

async function renderDocx() {
  if (!host.value) return
  loading.value = true
  error.value = ''
  baseWidth.value = 0
  baseHeight.value = 0
  host.value.innerHTML = ''
  try {
    const { renderAsync } = await import('docx-preview')
    await renderAsync(props.data.slice(0), host.value, undefined, { inWrapper: true, breakPages: true })
    await nextTick()
    measureBase()
  } catch {
    error.value = pt('loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  if (host.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => measureBase())
    resizeObserver.observe(host.value)
  }
  void renderDocx()
})
watch(() => props.data, () => { void renderDocx() })
onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
})
</script>

<template>
  <div class="docx-viewer">
    <div class="toolbar">
      <button type="button" @click="scale = Math.max(0.5, scale - 0.1)">{{ pt('zoomOut') }}</button>
      <button type="button" @click="scale = Math.min(2, scale + 0.1)">{{ pt('zoomIn') }}</button>
      <a :href="downloadUrl">{{ pt('download') }}</a>
    </div>
    <p v-if="loading" class="muted">{{ pt('loading') }}</p>
    <p v-else-if="error" class="err">{{ error }} <a :href="downloadUrl">{{ pt('download') }}</a></p>
    <div class="paper-wrap">
      <div class="scale-spacer" :style="spacerStyle">
        <div class="scale-box" :style="scaleBoxStyle">
          <div ref="host" class="paper" />
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.docx-viewer { display: grid; gap: 8px; min-width: 0; }
.toolbar { display: flex; flex-wrap: wrap; gap: 6px; }
.toolbar button, .toolbar a { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 4px 8px; font-size: 12px; text-decoration: none; }
.paper-wrap { overflow: auto; max-height: 72vh; background: #e5e7eb; border-radius: 8px; padding: 12px; }
.scale-spacer { position: relative; }
.scale-box { transform-origin: top left; }
.paper { background: #fff; color: #111827; min-height: 240px; }
.muted { color: var(--text-muted, #94a3b8); }
.err { color: #f87171; }
</style>
