<script setup lang="ts">
import { computed } from 'vue'
import { VueFlow, type Node, type Edge, type NodeDragEvent } from '@vue-flow/core'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import { api } from '../../lib/api'

type GraphNodeInput = {
  id: string
  title: string
  difficulty: string
  progress_status: string
  prerequisite_ids?: string[]
  graph_pos?: { x: number; y: number } | null
}

const props = defineProps<{
  roadmapId: string
  nodes: GraphNodeInput[]
}>()

const flowNodes = computed<Node[]>(() =>
  props.nodes.map((n, idx) => ({
    id: n.id,
    position: n.graph_pos && typeof n.graph_pos.x === 'number'
      ? { x: n.graph_pos.x, y: n.graph_pos.y }
      : { x: (idx % 3) * 240 + 20, y: Math.floor(idx / 3) * 110 + 20 },
    data: { label: `${n.title} [${n.progress_status}]` },
  })),
)

const flowEdges = computed<Edge[]>(() => {
  const valid = new Set(props.nodes.map((n) => n.id))
  const edges: Edge[] = []
  for (const n of props.nodes) {
    for (const pre of n.prerequisite_ids || []) {
      if (valid.has(pre)) {
        edges.push({ id: `${pre}-${n.id}`, source: pre, target: n.id, animated: true })
      }
    }
  }
  return edges
})

function onNodeDragStop(evt: NodeDragEvent) {
  const n = evt.node
  void api(`/api/v1/roadmaps/${props.roadmapId}/nodes/${n.id}/pos`, {
    method: 'PUT',
    body: JSON.stringify({ x: Math.round(n.position.x), y: Math.round(n.position.y) }),
  }).catch(() => {})
}
</script>

<template>
  <div class="graph-box">
    <VueFlow :nodes="flowNodes" :edges="flowEdges" fit-view-on-init @node-drag-stop="onNodeDragStop" />
  </div>
</template>

<style scoped>
.graph-box { height: 420px; width: 100%; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); overflow: hidden; }
</style>