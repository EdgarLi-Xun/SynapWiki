<script setup lang="ts">
/**
 * 基于 pdfjs-dist 的 PDF 预览器：Canvas + TextLayer、分页、缩放与内存释放。
 */
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { PDFDocumentLoadingTask, PDFDocumentProxy, RenderTask } from 'pdfjs-dist'
import { pt } from './previewI18n'

const props = defineProps<{
  data: ArrayBuffer
  filename?: string
  downloadUrl: string
}>()

const canvasRef = ref<HTMLCanvasElement | null>(null)
const textRef = ref<HTMLDivElement | null>(null)
const page = ref(1)
const pageCount = ref(0)
const scale = ref(1.1)
const loading = ref(true)
const error = ref('')
const jump = ref('1')

let loadingTask: PDFDocumentLoadingTask | null = null
let pdfDoc: PDFDocumentProxy | null = null
let renderTask: RenderTask | null = null
let renderSeq = 0

async function loadPdf() {
  loading.value = true
  error.value = ''
  try {
    const pdfjs = await import('pdfjs-dist')
    const worker = await import('pdfjs-dist/build/pdf.worker.min.mjs?url')
    pdfjs.GlobalWorkerOptions.workerSrc = worker.default
    renderTask?.cancel()
    await loadingTask?.destroy()
    loadingTask = pdfjs.getDocument({
      data: props.data.slice(0),
      cMapUrl: '/assets/pdfjs/cmaps/',
      cMapPacked: true,
      standardFontDataUrl: '/assets/pdfjs/standard_fonts/',
      wasmUrl: '/assets/pdfjs/wasm/',
      iccUrl: '/assets/pdfjs/iccs/',
    })
    pdfDoc = await loadingTask.promise
    pageCount.value = pdfDoc.numPages
    page.value = 1
    jump.value = '1'
    // 先刷新 Vue 微任务，确保 watch([page, scale]) 在 loading=true 时跳过，避免重复渲染
    await nextTick()
  } catch (err) {
    error.value = err instanceof Error ? err.message : pt('loadFailed')
  } finally {
    loading.value = false
  }
  if (!error.value) {
    try {
      await renderPage()
    } catch (err) {
      error.value = err instanceof Error ? err.message : pt('loadFailed')
    }
  }
}

async function renderPage() {
  if (!pdfDoc || !canvasRef.value || !textRef.value || loading.value) return
  const seq = ++renderSeq
  renderTask?.cancel()
  const pdfPage = await pdfDoc.getPage(page.value)
  if (seq !== renderSeq) return
  const viewport = pdfPage.getViewport({ scale: scale.value })
  const canvas = canvasRef.value
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const dpr = window.devicePixelRatio || 1
  canvas.width = Math.floor(viewport.width * dpr)
  canvas.height = Math.floor(viewport.height * dpr)
  canvas.style.width = `${viewport.width}px`
  canvas.style.height = `${viewport.height}px`
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  renderTask = pdfPage.render({ canvas, canvasContext: ctx, viewport })
  try {
    await renderTask.promise
  } catch (err) {
    if ((err as { name?: string })?.name === 'RenderingCancelledException') return
    throw err
  }
  if (seq !== renderSeq) return
  const textLayerDiv = textRef.value
  textLayerDiv.innerHTML = ''
  textLayerDiv.style.width = `${viewport.width}px`
  textLayerDiv.style.height = `${viewport.height}px`
  textLayerDiv.style.setProperty('--scale-factor', String(scale.value))
  try {
    const pdfjs = await import('pdfjs-dist')
    const textContent = await pdfPage.getTextContent()
    const layer = new pdfjs.TextLayer({
      textContentSource: textContent,
      container: textLayerDiv,
      viewport,
    })
    await layer.render()
  } catch {
    // 文本层失败不影响画面阅读
  }
}

function go(delta: number) {
  const next = Math.min(pageCount.value, Math.max(1, page.value + delta))
  page.value = next
  jump.value = String(next)
}

function jumpTo() {
  const n = Number(jump.value)
  if (!Number.isFinite(n)) return
  page.value = Math.min(pageCount.value, Math.max(1, Math.floor(n)))
  jump.value = String(page.value)
}

async function fitWidth() {
  const host = canvasRef.value?.closest('.stage') as HTMLElement | null
  if (!host || !pdfDoc) return
  const pdfPage = await pdfDoc.getPage(page.value)
  const base = pdfPage.getViewport({ scale: 1 })
  if (base.width > 0) scale.value = Math.max(0.5, Math.min(2, (host.clientWidth - 16) / base.width))
}

async function toggleFullscreen() {
  const host = canvasRef.value?.closest('.pdf-viewer') as HTMLElement | null
  if (!host) return
  if (document.fullscreenElement) await document.exitFullscreen()
  else await host.requestFullscreen()
}

onMounted(() => { void loadPdf() })
watch(() => props.data, () => { void loadPdf() })
watch([page, scale], () => {
  void renderPage().catch((err) => {
    error.value = err instanceof Error ? err.message : pt('loadFailed')
  })
})
onBeforeUnmount(() => {
  renderSeq += 1
  renderTask?.cancel()
  void loadingTask?.destroy()
  loadingTask = null
  pdfDoc = null
})
</script>

<template>
  <div class="pdf-viewer">
    <div class="toolbar">
      <button type="button" @click="go(-1)">{{ pt('prev') }}</button>
      <label>
        {{ pt('page') }}
        <input v-model="jump" @change="jumpTo" />
        / {{ pageCount || '-' }}
      </label>
      <button type="button" @click="go(1)">{{ pt('next') }}</button>
      <button type="button" @click="scale = Math.max(0.5, scale - 0.1)">{{ pt('zoomOut') }}</button>
      <button type="button" @click="scale = Math.min(2, scale + 0.1)">{{ pt('zoomIn') }}</button>
      <button type="button" @click="fitWidth">{{ pt('fitWidth') }}</button>
      <button type="button" @click="toggleFullscreen">{{ pt('fullscreen') }}</button>
      <a :href="downloadUrl">{{ pt('download') }}</a>
    </div>
    <p v-if="loading" class="muted">{{ pt('loading') }}</p>
    <p v-else-if="error" class="err">{{ pt('loadFailed') }}</p>
    <div v-show="!loading && !error" class="stage">
      <div class="page-wrap">
        <canvas ref="canvasRef" />
        <div ref="textRef" class="text-layer" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.pdf-viewer { display: grid; gap: 8px; min-width: 0; }
.toolbar { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.toolbar button, .toolbar a, .toolbar input { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 4px 8px; font-size: 12px; text-decoration: none; }
.toolbar input { width: 52px; }
.stage { overflow: auto; max-height: 72vh; background: var(--bg-canvas, #0f141e); border: 1px solid var(--border-subtle, #2a3548); border-radius: 8px; }
.page-wrap { position: relative; margin: 0 auto; width: fit-content; }
canvas { display: block; }
.text-layer {
  position: absolute;
  inset: 0;
  overflow: hidden;
  line-height: 1;
  text-align: initial;
  transform-origin: 0 0;
  --scale-factor: 1;
}
.text-layer :deep(span),
.text-layer :deep(br) {
  color: transparent;
  position: absolute;
  white-space: pre;
  cursor: text;
  transform-origin: 0% 0%;
}
.muted { color: var(--text-muted, #94a3b8); font-size: 13px; }
.err { color: #f87171; font-size: 13px; }
</style>
