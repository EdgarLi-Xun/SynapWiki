<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import TreeBranch from './TreeBranch.vue'

export type TreeNode = {
  id: string
  parent_id: string | null
  title: string
  slug?: string
  is_folder: boolean
  doc_type: string
  status: string
  sort_order: number
}

export type MovePayload = {
  id: string
  parent_id: string | null
  sort_order: number
}

const props = defineProps<{ nodes: TreeNode[]; currentId?: string }>()
const emit = defineEmits<{
  select: [id: string]
  create: [payload: { parent_id?: string; is_folder: boolean }]
  rename: [id: string]
  remove: [id: string]
  move: [payload: MovePayload]
}>()

const expandedIds = ref<Set<string>>(new Set())
const menuState = ref<{ node: TreeNode; x: number; y: number } | null>(null)

function sortNodes(list: TreeNode[]) {
  return [...list].sort((a, b) => {
    if ((a.sort_order ?? 0) !== (b.sort_order ?? 0)) {
      return (a.sort_order ?? 0) - (b.sort_order ?? 0)
    }
    if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1
    return a.title.localeCompare(b.title)
  })
}

watch(
  () => props.nodes,
  (list) => {
    const next = new Set(expandedIds.value)
    let changed = false
    for (const n of list) {
      if (n.is_folder && !next.has(n.id) && expandedIds.value.size === 0) {
        next.add(n.id)
        changed = true
      }
    }
    if (changed) expandedIds.value = next
  },
  { immediate: true },
)

function roots() {
  return sortNodes(props.nodes.filter((node) => !node.parent_id))
}

function toggleExpand(id: string) {
  const next = new Set(expandedIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expandedIds.value = next
}

function openMenu(payload: { node: TreeNode; x: number; y: number }) {
  menuState.value = payload
}

function closeMenu() {
  menuState.value = null
}

function onRootDrop(event: DragEvent) {
  const id = event.dataTransfer?.getData('text/plain')
  if (!id) return
  const rootSiblings = roots().filter((n) => n.id !== id)
  emit('move', { id, parent_id: null, sort_order: rootSiblings.length * 10 })
}

function menuAction(action: 'doc' | 'folder' | 'rename' | 'remove') {
  const target = menuState.value?.node
  closeMenu()
  if (!target) return
  if (action === 'doc') {
    const next = new Set(expandedIds.value)
    next.add(target.id)
    expandedIds.value = next
    emit('create', { parent_id: target.id, is_folder: false })
  }
  if (action === 'folder') {
    const next = new Set(expandedIds.value)
    next.add(target.id)
    expandedIds.value = next
    emit('create', { parent_id: target.id, is_folder: true })
  }
  if (action === 'rename') emit('rename', target.id)
  if (action === 'remove') emit('remove', target.id)
}

onMounted(() => window.addEventListener('click', closeMenu))
onBeforeUnmount(() => window.removeEventListener('click', closeMenu))
</script>

<template>
  <div class="tree" @dragover.prevent @drop="onRootDrop">
    <div v-if="!nodes.length" class="empty">
      <p>当前视图暂无文档</p>
      <div class="empty-actions">
        <button type="button" @click="emit('create', { is_folder: true })">新建文件夹</button>
        <button type="button" @click="emit('create', { is_folder: false })">新建文档</button>
      </div>
    </div>
    <TreeBranch
      v-for="node in roots()"
      :key="node.id"
      :node="node"
      :nodes="nodes"
      :current-id="currentId"
      :expanded-ids="expandedIds"
      :depth="0"
      @select="emit('select', $event)"
      @toggle="toggleExpand"
      @create="emit('create', $event)"
      @rename="emit('rename', $event)"
      @remove="emit('remove', $event)"
      @move="emit('move', $event)"
      @context="openMenu"
    />

    <div
      v-if="menuState"
      class="context-menu"
      :style="{ left: `${menuState.x}px`, top: `${menuState.y}px` }"
      @click.stop
    >
      <button v-if="menuState.node.is_folder" type="button" @click="menuAction('doc')">新建子文档</button>
      <button v-if="menuState.node.is_folder" type="button" @click="menuAction('folder')">新建子文件夹</button>
      <button type="button" @click="menuAction('rename')">重命名</button>
      <button type="button" class="danger" @click="menuAction('remove')">删除</button>
    </div>
  </div>
</template>

<style scoped>
.tree { display: grid; gap: 2px; min-height: 120px; align-content: start; }
.empty { color: var(--text-muted); font-size: 13px; padding: 12px 8px; border: 1px dashed var(--border-subtle); border-radius: 8px; display: grid; gap: 8px; }
.empty p { margin: 0; }
.empty-actions { display: flex; gap: 8px; }
.empty button { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--accent-primary); border-radius: 6px; padding: 4px 8px; cursor: pointer; font-size: 12px; }
.context-menu {
  position: fixed;
  z-index: 60;
  min-width: 140px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  padding: 4px;
  display: grid;
  gap: 2px;
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.35);
}
.context-menu button {
  border: 0;
  background: transparent;
  color: var(--text-primary);
  text-align: left;
  padding: 6px 10px;
  border-radius: 6px;
  cursor: pointer;
  font-size: 13px;
}
.context-menu button:hover { background: var(--bg-elevated); }
.context-menu button.danger { color: #f87171; }
</style>
