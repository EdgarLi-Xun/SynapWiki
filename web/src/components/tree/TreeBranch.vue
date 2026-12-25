<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  ChevronDown,
  ChevronRight,
  FileCode2,
  FilePlus2,
  FileText,
  Folder,
  FolderOpen,
  HelpCircle,
  MoreHorizontal,
  Newspaper,
  Trash2,
} from 'lucide-vue-next'
import type { MovePayload, TreeNode } from './DocTree.vue'

const props = defineProps<{
  node: TreeNode
  nodes: TreeNode[]
  currentId?: string
  expandedIds: Set<string>
  depth: number
}>()

const emit = defineEmits<{
  select: [id: string]
  toggle: [id: string]
  create: [payload: { parent_id?: string; is_folder: boolean }]
  rename: [id: string]
  remove: [id: string]
  move: [payload: MovePayload]
  context: [payload: { node: TreeNode; x: number; y: number }]
}>()

const dropPos = ref<'before' | 'inside' | 'after' | null>(null)

const isExpanded = computed(() => props.expandedIds.has(props.node.id))

const children = computed(() =>
  props.nodes
    .filter((item) => item.parent_id === props.node.id)
    .sort((a, b) => {
      if ((a.sort_order ?? 0) !== (b.sort_order ?? 0)) {
        return (a.sort_order ?? 0) - (b.sort_order ?? 0)
      }
      if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1
      return a.title.localeCompare(b.title)
    }),
)

const iconComponent = computed(() => {
  if (props.node.is_folder) return isExpanded.value ? FolderOpen : Folder
  if (props.node.doc_type === 'rfc') return FileCode2
  if (props.node.doc_type === 'faq') return HelpCircle
  if (props.node.doc_type === 'blog') return Newspaper
  return FileText
})

function onDragOver(event: DragEvent) {
  event.preventDefault()
  event.stopPropagation()
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  const ratio = (event.clientY - rect.top) / Math.max(rect.height, 1)
  if (props.node.is_folder && ratio > 0.25 && ratio < 0.75) {
    dropPos.value = 'inside'
  } else if (ratio < 0.5) {
    dropPos.value = 'before'
  } else {
    dropPos.value = 'after'
  }
}

function onDragLeave() {
  dropPos.value = null
}

function computeOrderForSibling(dragId: string, parentId: string | null, pos: 'before' | 'after') {
  const siblings = props.nodes
    .filter((item) => item.parent_id === parentId && item.id !== dragId)
    .sort((a, b) => (a.sort_order ?? 0) - (b.sort_order ?? 0) || a.title.localeCompare(b.title))
  const idx = siblings.findIndex((item) => item.id === props.node.id)
  if (idx < 0) return siblings.length * 10
  const insertAt = pos === 'before' ? idx : idx + 1
  if (insertAt === 0) return (siblings[0]?.sort_order ?? 10) - 10
  if (insertAt >= siblings.length) return (siblings[siblings.length - 1]?.sort_order ?? 0) + 10
  const prev = siblings[insertAt - 1].sort_order ?? (insertAt - 1) * 10
  const next = siblings[insertAt].sort_order ?? insertAt * 10
  if (next - prev > 1) return Math.floor((prev + next) / 2)
  return next
}

function onDrop(event: DragEvent) {
  event.preventDefault()
  event.stopPropagation()
  const pos = dropPos.value ?? (props.node.is_folder ? 'inside' : 'after')
  dropPos.value = null
  const dragId = event.dataTransfer?.getData('text/plain')
  if (!dragId || dragId === props.node.id) return

  if (pos === 'inside' && props.node.is_folder) {
    const childCount = props.nodes.filter((item) => item.parent_id === props.node.id && item.id !== dragId).length
    emit('move', { id: dragId, parent_id: props.node.id, sort_order: childCount * 10 })
    return
  }
  const parentId = props.node.parent_id
  emit('move', {
    id: dragId,
    parent_id: parentId,
    sort_order: computeOrderForSibling(dragId, parentId, pos === 'before' ? 'before' : 'after'),
  })
}

function onClickRow() {
  if (props.node.is_folder) {
    emit('toggle', props.node.id)
    return
  }
  emit('select', props.node.id)
}

function onContextMenu(event: MouseEvent) {
  event.preventDefault()
  emit('context', { node: props.node, x: event.clientX, y: event.clientY })
}

function openMore(event: MouseEvent) {
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  emit('context', { node: props.node, x: rect.left, y: rect.bottom + 4 })
}
</script>

<template>
  <div class="branch">
    <div
      class="node"
      :class="{
        active: currentId === node.id,
        'drop-before': dropPos === 'before',
        'drop-after': dropPos === 'after',
        'drop-inside': dropPos === 'inside',
      }"
      :style="{ paddingLeft: `${8 + depth * 14}px` }"
      draggable="true"
      @dragstart="$event.dataTransfer?.setData('text/plain', node.id)"
      @dragover="onDragOver"
      @dragleave="onDragLeave"
      @drop="onDrop"
      @click="onClickRow"
      @contextmenu="onContextMenu"
    >
      <span v-if="node.is_folder" class="caret" @click.stop="emit('toggle', node.id)">
        <ChevronDown v-if="isExpanded" :size="14" />
        <ChevronRight v-else :size="14" />
      </span>
      <span v-else class="caret-placeholder" />
      <component :is="iconComponent" :size="14" class="node-icon" />
      <span class="title" :title="node.title">{{ node.title }}</span>
      <span class="row-actions">
        <button
          v-if="node.is_folder"
          type="button"
          title="新建子文档"
          @click.stop="emit('create', { parent_id: node.id, is_folder: false })"
        >
          <FilePlus2 :size="13" />
        </button>
        <button
          type="button"
          class="danger"
          title="删除"
          aria-label="删除"
          @click.stop="emit('remove', node.id)"
        >
          <Trash2 :size="13" />
        </button>
        <button type="button" title="更多操作" @click.stop="openMore">
          <MoreHorizontal :size="13" />
        </button>
      </span>
    </div>
    <template v-if="node.is_folder && isExpanded">
      <TreeBranch
        v-for="child in children"
        :key="child.id"
        :node="child"
        :nodes="nodes"
        :current-id="currentId"
        :expanded-ids="expandedIds"
        :depth="depth + 1"
        @select="emit('select', $event)"
        @toggle="emit('toggle', $event)"
        @create="emit('create', $event)"
        @rename="emit('rename', $event)"
        @remove="emit('remove', $event)"
        @move="emit('move', $event)"
        @context="emit('context', $event)"
      />
    </template>
  </div>
</template>

<style scoped>
.branch { display: grid; gap: 1px; }
.node {
  position: relative;
  display: flex;
  gap: 5px;
  align-items: center;
  padding: 5px 6px;
  border-radius: var(--radius-sm);
  cursor: pointer;
  font-size: 12px;
  color: var(--text-secondary);
  border: 1px solid transparent;
  transition: background-color 0.12s ease, color 0.12s ease;
}
.node:hover { background: var(--bg-elevated); color: var(--text-primary); }
.node.active { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.node.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 5px;
  bottom: 5px;
  width: 2.5px;
  border-radius: 0 2px 2px 0;
  background: var(--accent-primary);
}
.node.active .node-icon { color: var(--accent-primary); }
.node.drop-inside { border-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 14%, transparent); }
.node.drop-before::before,
.node.drop-after::after {
  content: '';
  position: absolute;
  left: 8px;
  right: 8px;
  height: 2px;
  background: var(--accent-primary);
  border-radius: 2px;
}
.node.drop-before::before { top: -1px; }
.node.drop-after::after { bottom: -1px; }
.caret, .caret-placeholder { width: 14px; display: inline-flex; justify-content: center; flex-shrink: 0; color: var(--text-muted); }
.node-icon { flex-shrink: 0; color: var(--text-muted); }
.title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.row-actions { display: none; gap: 2px; align-items: center; }
.node:hover .row-actions, .node.active .row-actions { display: flex; }
.row-actions button {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  padding: 2px;
  border-radius: 4px;
  display: inline-flex;
  align-items: center;
}
.row-actions button:hover { color: var(--text-primary); background: var(--bg-canvas); }
.row-actions button.danger:hover { color: var(--accent-danger); background: var(--accent-danger-soft); }
</style>
