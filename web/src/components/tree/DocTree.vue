<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { FilePlus2, FolderOpen, FolderPlus, PencilLine, Trash2 } from 'lucide-vue-next'
import TreeBranch from './TreeBranch.vue'
import { useEscapeLayer } from '../ui/dialog'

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

const menuStyle = computed(() => {
  if (!menuState.value) return undefined
  const margin = 8
  const estWidth = 160
  const estHeight = menuState.value.node.is_folder ? 164 : 92
  const maxX = Math.max(margin, window.innerWidth - estWidth - margin)
  const maxY = Math.max(margin, window.innerHeight - estHeight - margin)
  return {
    left: `${Math.min(Math.max(margin, menuState.value.x), maxX)}px`,
    top: `${Math.min(Math.max(margin, menuState.value.y), maxY)}px`,
  }
})

useEscapeLayer(() => Boolean(menuState.value), closeMenu, 60)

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

onMounted(() => {
  window.addEventListener('click', closeMenu)
  window.addEventListener('scroll', closeMenu, true)
  window.addEventListener('resize', closeMenu)
})
onBeforeUnmount(() => {
  window.removeEventListener('click', closeMenu)
  window.removeEventListener('scroll', closeMenu, true)
  window.removeEventListener('resize', closeMenu)
})
</script>

<template>
  <div class="tree" @dragover.prevent @drop="onRootDrop">
    <div v-if="!nodes.length" class="empty">
      <div class="empty-icon"><FolderOpen :size="18" /></div>
      <p>当前视图暂无文档</p>
      <div class="empty-actions">
        <button type="button" class="empty-btn primary" @click="emit('create', { is_folder: false })">
          <FilePlus2 :size="13" />
          新建文档
        </button>
        <button type="button" class="empty-btn" @click="emit('create', { is_folder: true })">
          <FolderPlus :size="13" />
          文件夹
        </button>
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

    <Teleport to="body">
      <div
        v-if="menuState"
        class="context-menu"
        role="menu"
        :style="menuStyle"
        @click.stop
        @contextmenu.prevent
      >
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('doc')">
          <FilePlus2 :size="14" />
          新建子文档
        </button>
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('folder')">
          <FolderPlus :size="14" />
          新建子文件夹
        </button>
        <button type="button" role="menuitem" @click="menuAction('rename')">
          <PencilLine :size="14" />
          重命名
        </button>
        <div class="menu-divider" />
        <button type="button" role="menuitem" class="danger" @click="menuAction('remove')">
          <Trash2 :size="14" />
          删除
        </button>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.tree { display: grid; gap: 2px; min-height: 120px; align-content: start; }
.empty {
  color: var(--text-muted); font-size: 12.5px; padding: 18px 12px; margin-top: 4px;
  border: 1px dashed var(--border-strong); border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--bg-surface) 65%, transparent);
  display: grid; gap: 8px; justify-items: center; text-align: center;
}
.empty-icon {
  width: 34px; height: 34px; border-radius: var(--radius-sm);
  display: grid; place-items: center;
  background: var(--bg-elevated); color: var(--text-muted);
}
.empty p { margin: 0; font-size: 12px; }
.empty-actions { display: flex; gap: 6px; width: 100%; justify-content: center; margin-top: 2px; }
.empty-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 5px;
  border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-secondary);
  border-radius: var(--radius-xs); padding: 5px 10px; cursor: pointer; font-size: 12px; font-weight: 500;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.empty-btn:hover { background: var(--bg-elevated); color: var(--text-primary); border-color: var(--border-strong); }
.empty-btn.primary {
  border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent);
  background: var(--accent-soft); color: var(--accent-primary);
}
.empty-btn.primary:hover {
  background: var(--accent-primary); border-color: var(--accent-primary); color: #fff;
}
.context-menu {
  position: fixed;
  z-index: 60;
  min-width: 152px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  padding: 5px;
  display: grid;
  gap: 2px;
  box-shadow: var(--shadow-md);
}
.context-menu button {
  display: flex;
  align-items: center;
  gap: 8px;
  border: 0;
  background: transparent;
  color: var(--text-primary);
  text-align: left;
  padding: 7px 10px;
  border-radius: 7px;
  cursor: pointer;
  font-size: 13px;
  transition: background-color 0.12s ease, color 0.12s ease;
}
.context-menu button:hover { background: var(--bg-elevated); }
.menu-divider { height: 1px; background: var(--border-subtle); margin: 3px 6px; }
.context-menu button.danger { color: var(--accent-danger); }
.context-menu button.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
</style>
