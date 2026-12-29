<script setup lang="ts">
/**
 * 交互式只读流程图画布（基于 @vue-flow/core）。
 * 支持拖拽平移、滚轮缩放、自适应居中、全屏、导出 SVG/PNG，并在 JSON 非法时优雅降级提示。
 */
import { computed, ref } from 'vue'
import { MarkerType, VueFlow, type Edge, type Node } from '@vue-flow/core'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import { Download, Maximize2, Minimize2, RotateCcw } from 'lucide-vue-next'
import FlowNode from './FlowNode.vue'
import {
  buildFlowchartSvg,
  downloadSvgAsPng,
  downloadSvgFile,
  parseFlowchartJson,
} from '../../lib/diagram'

const props = withDefaults(
  defineProps<{
    source: string
    height?: string
    dark?: boolean
    showToolbar?: boolean
  }>(),
  {
    height: '400px',
    dark: true,
    showToolbar: true,
  },
)

const fullscreen = ref(false)
const flowRef = ref<{ fitView: (opts?: { padding?: number }) => void } | null>(null)

const parsed = computed(() => parseFlowchartJson(props.source))

const nodes = computed<Node[]>(() => {
  if (!parsed.value.ok) return []
  return parsed.value.data.nodes.map((n) => ({
    id: n.id,
    type: 'flow',
    position: n.position,
    data: n.data,
    draggable: false,
    connectable: false,
  }))
})

const edges = computed<Edge[]>(() => {
  if (!parsed.value.ok) return []
  return parsed.value.data.edges.map((e) => ({
    id: e.id,
    source: e.source,
    target: e.target,
    sourceHandle: e.sourceHandle || undefined,
    targetHandle: e.targetHandle || undefined,
    label: e.label || undefined,
    animated: Boolean(e.animated),
    markerEnd: MarkerType.ArrowClosed,
    style: { stroke: props.dark ? '#64748b' : '#475569', strokeWidth: 1.8 },
    labelBgStyle: { fill: props.dark ? '#161d2b' : '#ffffff', fillOpacity: 0.9 },
    labelStyle: { fill: props.dark ? '#e2e8f0' : '#0f172a', fontSize: 11 },
  }))
})

function fitView() {
  flowRef.value?.fitView({ padding: 0.2 })
}

function toggleFullscreen() {
  fullscreen.value = !fullscreen.value
  window.setTimeout(() => fitView(), 60)
}

function exportSvg() {
  if (!parsed.value.ok) return
  downloadSvgFile(buildFlowchartSvg(parsed.value.data, props.dark), 'flowchart.svg')
}

async function exportPng() {
  if (!parsed.value.ok) return
  const svg = buildFlowchartSvg(parsed.value.data, props.dark)
  await downloadSvgAsPng(svg, 'flowchart.png', props.dark ? '#0f141e' : '#ffffff')
}

defineExpose({ fitView, exportSvg, exportPng })
</script>

<template>
  <div
    class="fc-canvas-wrap"
    :class="{ 'is-fullscreen': fullscreen, 'is-dark': dark }"
    :style="fullscreen ? undefined : { height }"
  >
    <div v-if="showToolbar && parsed.ok" class="fc-toolbar">
      <button type="button" class="fc-btn" title="Fit" @click="fitView"><RotateCcw :size="14" /></button>
      <button type="button" class="fc-btn" title="Export SVG" @click="exportSvg"><Download :size="14" /> SVG</button>
      <button type="button" class="fc-btn" title="Export PNG" @click="exportPng">PNG</button>
      <button type="button" class="fc-btn" title="Fullscreen" @click="toggleFullscreen">
        <Minimize2 v-if="fullscreen" :size="14" />
        <Maximize2 v-else :size="14" />
      </button>
    </div>

    <div v-if="!parsed.ok" class="fc-error">
      <strong>Flowchart JSON Error:</strong> {{ parsed.error }}
      <pre>{{ source }}</pre>
    </div>

    <VueFlow
      v-else
      ref="flowRef"
      :nodes="nodes"
      :edges="edges"
      :nodes-draggable="false"
      :nodes-connectable="false"
      :elements-selectable="false"
      fit-view-on-init
      class="fc-flow"
    >
      <template #node-flow="nodeProps">
        <FlowNode :data="nodeProps.data" :selected="nodeProps.selected" />
      </template>
    </VueFlow>
  </div>
</template>

<style scoped>
.fc-canvas-wrap {
  position: relative;
  width: 100%;
  min-height: 240px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: radial-gradient(circle, color-mix(in srgb, var(--text-muted) 22%, transparent) 1px, transparent 1px) 0 0 / 18px 18px, var(--bg-canvas);
  overflow: hidden;
}
.fc-canvas-wrap.is-fullscreen {
  position: fixed;
  inset: 16px;
  z-index: 80;
  height: auto !important;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45);
}
.fc-flow {
  width: 100%;
  height: 100%;
}
.fc-toolbar {
  position: absolute;
  top: 10px;
  right: 10px;
  z-index: 5;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 4px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--bg-surface) 88%, transparent);
  border: 1px solid var(--border-subtle);
  backdrop-filter: blur(6px);
}
.fc-btn {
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
.fc-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
}
.fc-error {
  padding: 12px;
  color: #ef4444;
  font-size: 12.5px;
  overflow: auto;
  height: 100%;
}
.fc-error pre {
  margin-top: 8px;
  color: var(--text-muted);
  font-size: 12px;
}
</style>
