<script setup lang="ts">
/**
 * 交互式脑图渲染画布（基于 markmap-lib + markmap-view）。
 * 支持缩放、平移、自适应居中、折叠展开、全屏、导出 SVG/PNG 以及点击/双击节点回调。
 */
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Download, Maximize2, Minimize2, RotateCcw, ZoomIn, ZoomOut } from 'lucide-vue-next'
import { downloadSvgAsPng, downloadSvgFile } from '../../lib/diagram'

const props = withDefaults(
  defineProps<{
    source: string
    height?: string
    interactive?: boolean
    showToolbar?: boolean
    dark?: boolean
  }>(),
  {
    height: '380px',
    interactive: true,
    showToolbar: true,
    dark: true,
  },
)

const emit = defineEmits<{
  nodeClick: [text: string]
  nodeDblclick: [text: string]
}>()

const wrapRef = ref<HTMLElement | null>(null)
const svgRef = ref<SVGSVGElement | null>(null)
const fullscreen = ref(false)
const renderError = ref('')

type MarkmapInstance = {
  setData: (root: unknown) => Promise<void> | void
  fit: () => Promise<void> | void
  rescale: (scale: number) => Promise<void> | void
  destroy: () => void
}

let mm: MarkmapInstance | null = null
let resizeObserver: ResizeObserver | null = null
let seq = 0

function extractNodeText(target: EventTarget | null): string | null {
  if (!(target instanceof Element)) return null
  const nodeEl = target.closest('g.markmap-node')
  if (!nodeEl) return null
  const fo = nodeEl.querySelector('foreignObject')
  const txt = (fo?.textContent || nodeEl.textContent || '').trim()
  return txt || null
}

function handleSvgClick(evt: MouseEvent) {
  const txt = extractNodeText(evt.target)
  if (txt) emit('nodeClick', txt)
}

function handleSvgDblclick(evt: MouseEvent) {
  const txt = extractNodeText(evt.target)
  if (txt) {
    evt.stopPropagation()
    emit('nodeDblclick', txt)
  }
}

async function renderMindmap() {
  const currentSeq = ++seq
  const svg = svgRef.value
  if (!svg) return
  renderError.value = ''
  try {
    const [{ Transformer }, { Markmap }] = await Promise.all([
      import('markmap-lib'),
      import('markmap-view'),
    ])
    if (currentSeq !== seq) return
    const transformer = new Transformer()
    const content = (props.source || '').trim() || '# 中心主题'
    const { root } = transformer.transform(content)
    if (!mm) {
      mm = Markmap.create(svg, {
        duration: 240,
        zoom: props.interactive,
        pan: props.interactive,
        paddingX: 16,
        spacingHorizontal: 72,
        spacingVertical: 8,
        autoFit: true,
      }) as unknown as MarkmapInstance
    }
    await mm.setData(root)
    await mm.fit()
  } catch (err) {
    renderError.value = err instanceof Error ? err.message : 'Failed to render mindmap'
  }
}

function zoomIn() {
  void mm?.rescale(1.2)
}

function zoomOut() {
  void mm?.rescale(0.82)
}

function fitView() {
  void mm?.fit()
}

function toggleFullscreen() {
  fullscreen.value = !fullscreen.value
  window.setTimeout(() => void mm?.fit(), 60)
}

function serializeSvg(): string | null {
  const svg = svgRef.value
  if (!svg) return null
  const clone = svg.cloneNode(true) as SVGSVGElement
  const rect = svg.getBoundingClientRect()
  const w = Math.max(640, Math.round(rect.width || 800))
  const h = Math.max(360, Math.round(rect.height || 450))
  clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg')
  clone.setAttribute('width', String(w))
  clone.setAttribute('height', String(h))
  return new XMLSerializer().serializeToString(clone)
}

function exportSvg() {
  const markup = serializeSvg()
  if (markup) downloadSvgFile(markup, 'mindmap.svg')
}

async function exportPng() {
  const markup = serializeSvg()
  if (markup) {
    await downloadSvgAsPng(markup, 'mindmap.png', props.dark ? '#0f141e' : '#ffffff')
  }
}

onMounted(() => {
  void renderMindmap()
  if (wrapRef.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => {
      void mm?.fit()
    })
    resizeObserver.observe(wrapRef.value)
  }
})

watch(() => props.source, () => void renderMindmap())
watch(() => props.dark, () => void renderMindmap())

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
  mm?.destroy()
  mm = null
})

defineExpose({ fitView, exportSvg, exportPng })
</script>

<template>
  <div
    ref="wrapRef"
    class="mm-canvas-wrap"
    :class="{ 'is-fullscreen': fullscreen, 'is-dark': dark, 'is-light': !dark }"
    :style="fullscreen ? undefined : { height }"
  >
    <div v-if="showToolbar" class="mm-toolbar">
      <button type="button" class="mm-btn" title="Zoom in" @click="zoomIn"><ZoomIn :size="14" /></button>
      <button type="button" class="mm-btn" title="Zoom out" @click="zoomOut"><ZoomOut :size="14" /></button>
      <button type="button" class="mm-btn" title="Fit" @click="fitView"><RotateCcw :size="14" /></button>
      <button type="button" class="mm-btn" title="Export SVG" @click="exportSvg"><Download :size="14" /> SVG</button>
      <button type="button" class="mm-btn" title="Export PNG" @click="exportPng">PNG</button>
      <button type="button" class="mm-btn" title="Fullscreen" @click="toggleFullscreen">
        <Minimize2 v-if="fullscreen" :size="14" />
        <Maximize2 v-else :size="14" />
      </button>
    </div>
    <div v-if="renderError" class="mm-error">{{ renderError }}</div>
    <svg
      ref="svgRef"
      class="mm-svg"
      @click="handleSvgClick"
      @dblclick="handleSvgDblclick"
    />
  </div>
</template>

<style scoped>
.mm-canvas-wrap {
  position: relative;
  width: 100%;
  min-height: 220px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  overflow: hidden;
}
.mm-canvas-wrap.is-fullscreen {
  position: fixed;
  inset: 16px;
  z-index: 80;
  height: auto !important;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45);
}
.mm-svg {
  width: 100%;
  height: 100%;
  display: block;
  color: var(--text-primary);
}
.mm-canvas-wrap.is-dark :deep(.markmap-foreign),
.mm-canvas-wrap.is-dark :deep(.markmap-foreign div) {
  color: #e2e8f0;
}
.mm-canvas-wrap.is-light :deep(.markmap-foreign),
.mm-canvas-wrap.is-light :deep(.markmap-foreign div) {
  color: #0f172a;
}
.mm-toolbar {
  position: absolute;
  top: 10px;
  right: 10px;
  z-index: 4;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 4px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--bg-surface) 88%, transparent);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(6px);
}
.mm-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--text-primary);
  border-radius: 6px;
  padding: 4px 7px;
  font-size: 12px;
  cursor: pointer;
}
.mm-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
}
.mm-error {
  padding: 12px;
  color: #ef4444;
  font-size: 13px;
}
</style>
