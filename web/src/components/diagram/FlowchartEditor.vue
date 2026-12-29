<script setup lang="ts">
/**
 * 可视化拖拽流程图编辑器（基于 @vue-flow/core）。
 * 支持新增 5 类节点、拖拽定位、端口连线、属性栏与双击编辑、自动排布、JSON 源码联动及 SVG/PNG 导出。
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  MarkerType,
  VueFlow,
  type Connection,
  type Edge,
  type EdgeMouseEvent,
  type Node,
  type NodeDragEvent,
  type NodeMouseEvent,
} from '@vue-flow/core'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import { Code2, Download, LayoutGrid, Plus, RotateCcw, Trash2 } from 'lucide-vue-next'
import FlowNode from './FlowNode.vue'
import {
  autoLayoutFlowchart,
  buildFlowchartSvg,
  createDefaultFlowchartData,
  downloadSvgAsPng,
  downloadSvgFile,
  parseFlowchartJson,
  serializeFlowchartJson,
  type FlowNodeKind,
  type FlowchartData,
  type FlowchartEdge,
  type FlowchartNode,
} from '../../lib/diagram'
import { joinFrontmatter, splitFrontmatter, type Frontmatter } from '../../lib/markdown'
import { useThemeStore } from '../../stores/theme'

const props = withDefaults(
  defineProps<{
    modelValue: string
    preserveFrontmatter?: boolean
    height?: string
  }>(),
  {
    preserveFrontmatter: false,
    height: '100%',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const { t } = useI18n()
const theme = useThemeStore()
const isDark = computed(() => theme.resolvedMode !== 'light')

const flowRef = ref<{ fitView: (opts?: { padding?: number }) => void } | null>(null)
const frontmatter = ref<Frontmatter>({})
const data = ref<FlowchartData>(createDefaultFlowchartData())
const selectedNodeId = ref<string | null>(null)
const selectedEdgeId = ref<string | null>(null)
const jsonOpen = ref(false)
const jsonDraft = ref('')
const jsonError = ref('')
let syncing = false

function loadFromProps(raw: string) {
  syncing = true
  let bodyStr = raw || ''
  if (props.preserveFrontmatter) {
    const split = splitFrontmatter(bodyStr)
    frontmatter.value = split.frontmatter
    bodyStr = split.body
  } else {
    frontmatter.value = {}
  }
  const trimmed = bodyStr.trim()
  if (!trimmed) {
    data.value = createDefaultFlowchartData()
    jsonError.value = ''
  } else {
    const res = parseFlowchartJson(trimmed)
    if (res.ok) {
      data.value = res.data
      jsonError.value = ''
    } else {
      jsonError.value = res.error
    }
  }
  jsonDraft.value = serializeFlowchartJson(data.value)
  syncing = false
}

loadFromProps(props.modelValue)

watch(
  () => props.modelValue,
  (val) => {
    if (syncing) return
    const incoming = props.preserveFrontmatter ? splitFrontmatter(val || '').body.trim() : (val || '').trim()
    if (incoming === serializeFlowchartJson(data.value).trim()) return
    loadFromProps(val || '')
  },
)

function commit(next: FlowchartData) {
  syncing = true
  data.value = next
  const serialized = serializeFlowchartJson(next)
  jsonDraft.value = serialized
  jsonError.value = ''
  const out = props.preserveFrontmatter ? joinFrontmatter(frontmatter.value, serialized) : serialized
  emit('update:modelValue', out)
  syncing = false
}

const vfNodes = computed<Node[]>(() =>
  data.value.nodes.map((n) => ({
    id: n.id,
    type: 'flow',
    position: n.position,
    data: n.data,
    selected: n.id === selectedNodeId.value,
  })),
)

const vfEdges = computed<Edge[]>(() =>
  data.value.edges.map((e) => ({
    id: e.id,
    source: e.source,
    target: e.target,
    sourceHandle: e.sourceHandle || undefined,
    targetHandle: e.targetHandle || undefined,
    label: e.label || undefined,
    animated: Boolean(e.animated),
    selected: e.id === selectedEdgeId.value,
    markerEnd: MarkerType.ArrowClosed,
    style: {
      stroke: e.id === selectedEdgeId.value ? 'var(--accent-primary)' : isDark.value ? '#64748b' : '#475569',
      strokeWidth: e.id === selectedEdgeId.value ? 2.4 : 1.8,
    },
    labelBgStyle: { fill: isDark.value ? '#161d2b' : '#ffffff', fillOpacity: 0.92 },
    labelStyle: { fill: isDark.value ? '#e2e8f0' : '#0f172a', fontSize: 11.5 },
  })),
)

const selectedNode = computed<FlowchartNode | null>(
  () => data.value.nodes.find((n) => n.id === selectedNodeId.value) || null,
)
const selectedEdge = computed<FlowchartEdge | null>(
  () => data.value.edges.find((e) => e.id === selectedEdgeId.value) || null,
)

const nodeKindOptions = computed<Array<{ kind: FlowNodeKind; label: string }>>(() => [
  { kind: 'start', label: t('workspace.diagram.nodeStart') },
  { kind: 'process', label: t('workspace.diagram.nodeProcess') },
  { kind: 'decision', label: t('workspace.diagram.nodeDecision') },
  { kind: 'data', label: t('workspace.diagram.nodeData') },
  { kind: 'note', label: t('workspace.diagram.nodeNote') },
])

function addNode(kind: FlowNodeKind) {
  const id = `n_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`
  const count = data.value.nodes.length
  const defaultLabel = nodeKindOptions.value.find((k) => k.kind === kind)?.label || kind
  const newNode: FlowchartNode = {
    id,
    type: 'flow',
    position: { x: 120 + (count % 3) * 210, y: 60 + Math.floor(count / 3) * 120 },
    data: { label: defaultLabel, kind },
  }
  const nextEdges = [...data.value.edges]
  if (selectedNodeId.value) {
    nextEdges.push({
      id: `e_${Date.now().toString(36)}`,
      source: selectedNodeId.value,
      target: id,
      label: '',
    })
  }
  selectedNodeId.value = id
  selectedEdgeId.value = null
  commit({ version: 1, nodes: [...data.value.nodes, newNode], edges: nextEdges })
}

function onNodeDragStop(evt: NodeDragEvent) {
  const moved = evt.node
  commit({
    version: 1,
    nodes: data.value.nodes.map((n) =>
      n.id === moved.id ? { ...n, position: { x: Math.round(moved.position.x), y: Math.round(moved.position.y) } } : n,
    ),
    edges: data.value.edges,
  })
}

function onConnect(conn: Connection) {
  if (!conn.source || !conn.target) return
  const exists = data.value.edges.some((e) => e.source === conn.source && e.target === conn.target)
  if (exists) return
  const id = `e_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`
  selectedEdgeId.value = id
  selectedNodeId.value = null
  commit({
    version: 1,
    nodes: data.value.nodes,
    edges: [
      ...data.value.edges,
      {
        id,
        source: conn.source,
        target: conn.target,
        sourceHandle: conn.sourceHandle || undefined,
        targetHandle: conn.targetHandle || undefined,
        label: '',
      },
    ],
  })
}

function onNodeClick(evt: NodeMouseEvent) {
  selectedNodeId.value = evt.node.id
  selectedEdgeId.value = null
}

function onNodeDoubleClick(evt: NodeMouseEvent) {
  const node = data.value.nodes.find((n) => n.id === evt.node.id)
  if (!node) return
  const nextLabel = window.prompt(t('workspace.diagram.renameNodePrompt'), node.data.label)
  if (nextLabel !== null && nextLabel.trim()) {
    updateSelectedNode({ label: nextLabel.trim() })
  }
}

function onEdgeClick(evt: EdgeMouseEvent) {
  selectedEdgeId.value = evt.edge.id
  selectedNodeId.value = null
}

function onEdgeDoubleClick(evt: EdgeMouseEvent) {
  const edge = data.value.edges.find((e) => e.id === evt.edge.id)
  if (!edge) return
  const nextLabel = window.prompt(t('workspace.diagram.edgeLabelPrompt'), edge.label || '')
  if (nextLabel !== null) {
    updateSelectedEdge({ label: nextLabel.trim() })
  }
}

function onPaneClick() {
  selectedNodeId.value = null
  selectedEdgeId.value = null
}

function updateSelectedNode(patch: { label?: string; kind?: FlowNodeKind }) {
  if (!selectedNodeId.value) return
  commit({
    version: 1,
    nodes: data.value.nodes.map((n) =>
      n.id === selectedNodeId.value ? { ...n, data: { ...n.data, ...patch } } : n,
    ),
    edges: data.value.edges,
  })
}

function updateSelectedEdge(patch: { label?: string; animated?: boolean }) {
  if (!selectedEdgeId.value) return
  commit({
    version: 1,
    nodes: data.value.nodes,
    edges: data.value.edges.map((e) => (e.id === selectedEdgeId.value ? { ...e, ...patch } : e)),
  })
}

function deleteSelected() {
  if (selectedNodeId.value) {
    const id = selectedNodeId.value
    selectedNodeId.value = null
    commit({
      version: 1,
      nodes: data.value.nodes.filter((n) => n.id !== id),
      edges: data.value.edges.filter((e) => e.source !== id && e.target !== id),
    })
    return
  }
  if (selectedEdgeId.value) {
    const id = selectedEdgeId.value
    selectedEdgeId.value = null
    commit({
      version: 1,
      nodes: data.value.nodes,
      edges: data.value.edges.filter((e) => e.id !== id),
    })
  }
}

function runAutoLayout() {
  commit(autoLayoutFlowchart(data.value))
  window.setTimeout(() => flowRef.value?.fitView({ padding: 0.2 }), 40)
}

function fitView() {
  flowRef.value?.fitView({ padding: 0.2 })
}

function applyJsonDraft() {
  const res = parseFlowchartJson(jsonDraft.value)
  if (!res.ok) {
    jsonError.value = res.error
    return
  }
  commit(res.data)
}

function exportSvg() {
  downloadSvgFile(buildFlowchartSvg(data.value, isDark.value), 'flowchart.svg')
}

async function exportPng() {
  await downloadSvgAsPng(
    buildFlowchartSvg(data.value, isDark.value),
    'flowchart.png',
    isDark.value ? '#0f141e' : '#ffffff',
  )
}

function handleKeydown(evt: KeyboardEvent) {
  const tag = (evt.target as HTMLElement | null)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
  if (evt.key === 'Delete' || evt.key === 'Backspace') {
    if (selectedNodeId.value || selectedEdgeId.value) {
      evt.preventDefault()
      deleteSelected()
    }
  }
}
</script>

<template>
  <div class="fc-editor" :style="{ height }" tabindex="0" @keydown="handleKeydown">
    <div class="fc-editor-bar">
      <div class="fc-bar-group">
        <button
          v-for="item in nodeKindOptions"
          :key="item.kind"
          type="button"
          class="fc-act"
          @click="addNode(item.kind)"
        >
          <Plus :size="13" /> {{ item.label }}
        </button>
      </div>
      <div class="fc-bar-group">
        <button type="button" class="fc-act" :title="t('workspace.diagram.autoLayout')" @click="runAutoLayout">
          <LayoutGrid :size="13" /> {{ t('workspace.diagram.autoLayout') }}
        </button>
        <button type="button" class="fc-act" title="Fit" @click="fitView"><RotateCcw :size="13" /></button>
        <button
          type="button"
          class="fc-act danger"
          :disabled="!selectedNode && !selectedEdge"
          :title="t('workspace.diagram.deleteSelected')"
          @click="deleteSelected"
        >
          <Trash2 :size="13" />
        </button>
        <button type="button" class="fc-act" :class="{ active: jsonOpen }" @click="jsonOpen = !jsonOpen">
          <Code2 :size="13" /> JSON
        </button>
        <button type="button" class="fc-act" @click="exportSvg"><Download :size="13" /> SVG</button>
        <button type="button" class="fc-act" @click="exportPng">PNG</button>
      </div>
    </div>

    <div v-if="selectedNode || selectedEdge" class="fc-prop-bar">
      <template v-if="selectedNode">
        <span class="fc-prop-tag">{{ t('workspace.diagram.selectedNode') }}</span>
        <input
          class="fc-prop-input"
          :value="selectedNode.data.label"
          @input="updateSelectedNode({ label: ($event.target as HTMLInputElement).value })"
        />
        <select
          class="fc-prop-select"
          :value="selectedNode.data.kind"
          @change="updateSelectedNode({ kind: ($event.target as HTMLSelectElement).value as FlowNodeKind })"
        >
          <option v-for="opt in nodeKindOptions" :key="opt.kind" :value="opt.kind">{{ opt.label }}</option>
        </select>
      </template>
      <template v-else-if="selectedEdge">
        <span class="fc-prop-tag">{{ t('workspace.diagram.selectedEdge') }}</span>
        <input
          class="fc-prop-input"
          :placeholder="t('workspace.diagram.edgeLabelPlaceholder')"
          :value="selectedEdge.label || ''"
          @input="updateSelectedEdge({ label: ($event.target as HTMLInputElement).value })"
        />
        <label class="fc-prop-check">
          <input
            type="checkbox"
            :checked="Boolean(selectedEdge.animated)"
            @change="updateSelectedEdge({ animated: ($event.target as HTMLInputElement).checked })"
          />
          {{ t('workspace.diagram.animatedEdge') }}
        </label>
      </template>
    </div>

    <div class="fc-editor-body" :class="{ 'with-json': jsonOpen }">
      <div class="fc-stage">
        <VueFlow
          ref="flowRef"
          :nodes="vfNodes"
          :edges="vfEdges"
          fit-view-on-init
          class="fc-flow"
          @node-drag-stop="onNodeDragStop"
          @connect="onConnect"
          @node-click="onNodeClick"
          @node-double-click="onNodeDoubleClick"
          @edge-click="onEdgeClick"
          @edge-double-click="onEdgeDoubleClick"
          @pane-click="onPaneClick"
        >
          <template #node-flow="nodeProps">
            <FlowNode :data="nodeProps.data" :selected="nodeProps.selected" />
          </template>
        </VueFlow>
      </div>

      <aside v-if="jsonOpen" class="fc-json-panel">
        <div class="fc-json-head">
          <span>Flowchart JSON</span>
          <button type="button" class="fc-act" @click="applyJsonDraft">{{ t('workspace.diagram.applyJson') }}</button>
        </div>
        <div v-if="jsonError" class="fc-json-err">{{ jsonError }}</div>
        <textarea v-model="jsonDraft" class="fc-json-area" spellcheck="false" />
      </aside>
    </div>
  </div>
</template>

<style scoped>
.fc-editor {
  display: flex;
  flex-direction: column;
  min-height: 480px;
  border: 1px solid var(--border-subtle);
  border-radius: 12px;
  background: var(--bg-surface);
  overflow: hidden;
  outline: none;
}
.fc-editor-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border-subtle);
}
.fc-bar-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.fc-act {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 5px 8px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12px;
  cursor: pointer;
}
.fc-act:hover:not(:disabled) {
  background: var(--bg-elevated);
}
.fc-act.active {
  border-color: var(--accent-primary);
  color: var(--accent-primary);
}
.fc-act.danger:hover:not(:disabled) {
  color: #ef4444;
  border-color: #ef4444;
}
.fc-act:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.fc-prop-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 6px 12px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-elevated);
  font-size: 12.5px;
}
.fc-prop-tag {
  color: var(--text-muted);
  font-weight: 600;
}
.fc-prop-input,
.fc-prop-select {
  padding: 4px 8px;
  border-radius: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12.5px;
}
.fc-prop-check {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--text-primary);
  cursor: pointer;
}
.fc-editor-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 1fr;
}
.fc-editor-body.with-json {
  grid-template-columns: minmax(0, 1fr) 300px;
}
.fc-stage {
  min-width: 0;
  min-height: 380px;
  background: radial-gradient(circle, color-mix(in srgb, var(--text-muted) 22%, transparent) 1px, transparent 1px) 0 0 / 18px 18px, var(--bg-canvas);
}
.fc-flow {
  width: 100%;
  height: 100%;
}
.fc-json-panel {
  display: flex;
  flex-direction: column;
  border-left: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
}
.fc-json-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px;
  border-bottom: 1px solid var(--border-subtle);
  font-size: 12px;
  color: var(--text-muted);
}
.fc-json-err {
  padding: 6px 10px;
  color: #ef4444;
  font-size: 12px;
  border-bottom: 1px solid var(--border-subtle);
}
.fc-json-area {
  flex: 1;
  min-height: 240px;
  border: 0;
  resize: none;
  padding: 10px;
  background: transparent;
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.5;
  outline: none;
}
@media (max-width: 820px) {
  .fc-editor-body.with-json {
    grid-template-columns: 1fr;
    grid-template-rows: minmax(320px, 1fr) 220px;
  }
  .fc-json-panel {
    border-left: 0;
    border-top: 1px solid var(--border-subtle);
  }
}
</style>
