<script setup lang="ts">
/**
 * 可视化脑图编辑器。
 * 支持画布直接点选/双击改名、添加子节点（Tab）、添加同级节点（Enter）、删除节点（Delete），
 * 并提供可折叠的右侧大纲树/Markdown 源码双向实时联动面板。
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Code2, CornerDownRight, GitBranchPlus, ListTree, PanelRight, Plus, Trash2 } from 'lucide-vue-next'
import MindmapCanvas from './MindmapCanvas.vue'
import {
  DEFAULT_MINDMAP_MD,
  addMindmapChild,
  addMindmapSibling,
  deleteMindmapNode,
  findMindmapNode,
  parseMindmapMarkdown,
  serializeMindmapTree,
  updateMindmapNodeText,
  type MindmapTreeNode,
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

const frontmatter = ref<Frontmatter>({})
const body = ref('')
const tree = ref<MindmapTreeNode>(parseMindmapMarkdown(DEFAULT_MINDMAP_MD))
const selectedId = ref<string>(tree.value.id)
const nodeTextDraft = ref<string>(tree.value.text)
const sideOpen = ref(true)
const sideTab = ref<'outline' | 'markdown'>('outline')
let syncing = false

function loadFromProps(raw: string) {
  syncing = true
  if (props.preserveFrontmatter) {
    const split = splitFrontmatter(raw || '')
    frontmatter.value = split.frontmatter
    body.value = split.body.trim() ? split.body : DEFAULT_MINDMAP_MD
  } else {
    frontmatter.value = {}
    body.value = (raw || '').trim() ? raw : DEFAULT_MINDMAP_MD
  }
  const parsed = parseMindmapMarkdown(body.value)
  tree.value = parsed
  if (!findMindmapNode(parsed, selectedId.value)) {
    selectedId.value = parsed.id
  }
  nodeTextDraft.value = findMindmapNode(parsed, selectedId.value)?.text || parsed.text
  syncing = false
}

loadFromProps(props.modelValue)

watch(
  () => props.modelValue,
  (val) => {
    if (syncing) return
    const nextBody = props.preserveFrontmatter ? splitFrontmatter(val || '').body : (val || '')
    if (nextBody === body.value) return
    loadFromProps(val || '')
  },
)

const selectedNode = computed(() => findMindmapNode(tree.value, selectedId.value) || tree.value)

function emitBody(nextBody: string) {
  syncing = true
  body.value = nextBody
  const out = props.preserveFrontmatter ? joinFrontmatter(frontmatter.value, nextBody) : nextBody
  emit('update:modelValue', out)
  syncing = false
}

function commitTree(nextTree: MindmapTreeNode, focusId?: string) {
  tree.value = nextTree
  if (focusId) {
    selectedId.value = focusId
  }
  const active = findMindmapNode(nextTree, selectedId.value) || nextTree
  selectedId.value = active.id
  nodeTextDraft.value = active.text
  emitBody(serializeMindmapTree(nextTree))
}

function selectNode(id: string) {
  const node = findMindmapNode(tree.value, id)
  if (!node) return
  selectedId.value = node.id
  nodeTextDraft.value = node.text
}

function findNodeIdByText(node: MindmapTreeNode, text: string): string | null {
  if (node.text.trim() === text.trim()) return node.id
  for (const child of node.children) {
    const found = findNodeIdByText(child, text)
    if (found) return found
  }
  return null
}

function handleCanvasNodeClick(text: string) {
  const id = findNodeIdByText(tree.value, text)
  if (id) selectNode(id)
}

function handleCanvasNodeDblclick(text: string) {
  const id = findNodeIdByText(tree.value, text)
  if (id) selectNode(id)
  const renamed = window.prompt(t('workspace.diagram.renameNodePrompt'), selectedNode.value.text)
  if (renamed && renamed.trim()) {
    commitTree(updateMindmapNodeText(tree.value, selectedNode.value.id, renamed.trim()), selectedNode.value.id)
  }
}

function applyNodeRename() {
  const trimmed = nodeTextDraft.value.trim()
  if (!trimmed || trimmed === selectedNode.value.text) return
  commitTree(updateMindmapNodeText(tree.value, selectedNode.value.id, trimmed), selectedNode.value.id)
}

function addChild() {
  const { tree: next, createdId } = addMindmapChild(tree.value, selectedNode.value.id, t('workspace.diagram.newNode'))
  commitTree(next, createdId)
}

function addSibling() {
  const { tree: next, createdId } = addMindmapSibling(tree.value, selectedNode.value.id, t('workspace.diagram.newNode'))
  commitTree(next, createdId)
}

function removeNode() {
  if (selectedNode.value.id === tree.value.id) return
  const { tree: next, nextSelectedId } = deleteMindmapNode(tree.value, selectedNode.value.id)
  commitTree(next, nextSelectedId)
}

function onMarkdownInput(evt: Event) {
  const next = (evt.target as HTMLTextAreaElement).value
  emitBody(next)
  const parsed = parseMindmapMarkdown(next)
  tree.value = parsed
  if (!findMindmapNode(parsed, selectedId.value)) {
    selectedId.value = parsed.id
    nodeTextDraft.value = parsed.text
  }
}

function handleKeydown(evt: KeyboardEvent) {
  const tag = (evt.target as HTMLElement | null)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA') return
  if (evt.key === 'Tab') {
    evt.preventDefault()
    addChild()
  } else if (evt.key === 'Enter') {
    evt.preventDefault()
    addSibling()
  } else if (evt.key === 'Delete' || evt.key === 'Backspace') {
    if (selectedNode.value.id !== tree.value.id) {
      evt.preventDefault()
      removeNode()
    }
  }
}

type FlatOutlineItem = { id: string; text: string; depth: number; isRoot: boolean }
const flatOutline = computed<FlatOutlineItem[]>(() => {
  const out: FlatOutlineItem[] = []
  const walk = (node: MindmapTreeNode, depth: number) => {
    out.push({ id: node.id, text: node.text, depth, isRoot: depth === 0 })
    for (const child of node.children) walk(child, depth + 1)
  }
  walk(tree.value, 0)
  return out
})
</script>

<template>
  <div class="mm-editor" :style="{ height }" tabindex="0" @keydown="handleKeydown">
    <div class="mm-editor-bar">
      <div class="mm-bar-group">
        <input
          v-model="nodeTextDraft"
          class="mm-node-input"
          :placeholder="t('workspace.diagram.nodeTextPlaceholder')"
          @blur="applyNodeRename"
          @keydown.enter.prevent="applyNodeRename"
        />
        <button type="button" class="mm-act" :title="t('workspace.diagram.addChild')" @click="addChild">
          <CornerDownRight :size="14" /> {{ t('workspace.diagram.addChild') }}
        </button>
        <button type="button" class="mm-act" :title="t('workspace.diagram.addSibling')" @click="addSibling">
          <Plus :size="14" /> {{ t('workspace.diagram.addSibling') }}
        </button>
        <button
          type="button"
          class="mm-act danger"
          :disabled="selectedNode.id === tree.id"
          :title="t('workspace.diagram.deleteNode')"
          @click="removeNode"
        >
          <Trash2 :size="14" />
        </button>
      </div>
      <div class="mm-bar-group">
        <span class="mm-hint">{{ t('workspace.diagram.mindmapShortcutHint') }}</span>
        <button type="button" class="mm-act" :class="{ active: sideOpen }" @click="sideOpen = !sideOpen">
          <PanelRight :size="14" /> {{ t('workspace.diagram.outlinePanel') }}
        </button>
      </div>
    </div>

    <div class="mm-editor-body" :class="{ 'with-side': sideOpen }">
      <div class="mm-stage">
        <MindmapCanvas
          :source="body"
          :dark="theme.resolvedMode !== 'light'"
          height="100%"
          @node-click="handleCanvasNodeClick"
          @node-dblclick="handleCanvasNodeDblclick"
        />
      </div>

      <aside v-if="sideOpen" class="mm-side">
        <div class="mm-side-tabs">
          <button type="button" :class="{ active: sideTab === 'outline' }" @click="sideTab = 'outline'">
            <ListTree :size="13" /> {{ t('workspace.diagram.outlineTab') }}
          </button>
          <button type="button" :class="{ active: sideTab === 'markdown' }" @click="sideTab = 'markdown'">
            <Code2 :size="13" /> Markdown
          </button>
        </div>

        <div v-if="sideTab === 'outline'" class="mm-outline-list">
          <button
            v-for="item in flatOutline"
            :key="item.id"
            type="button"
            class="mm-outline-item"
            :class="{ active: item.id === selectedId, root: item.isRoot }"
            :style="{ paddingLeft: `${10 + item.depth * 14}px` }"
            @click="selectNode(item.id)"
          >
            <GitBranchPlus :size="12" class="mm-outline-ico" />
            <span class="mm-outline-text">{{ item.text }}</span>
          </button>
        </div>

        <textarea
          v-else
          class="mm-source-area"
          :value="body"
          spellcheck="false"
          @input="onMarkdownInput"
        />
      </aside>
    </div>
  </div>
</template>

<style scoped>
.mm-editor {
  display: flex;
  flex-direction: column;
  min-height: 460px;
  border: 1px solid var(--border-subtle);
  border-radius: 12px;
  background: var(--bg-surface);
  overflow: hidden;
  outline: none;
}
.mm-editor-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}
.mm-bar-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.mm-node-input {
  width: 210px;
  max-width: 100%;
  padding: 5px 9px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 13px;
}
.mm-act {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 9px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12.5px;
  cursor: pointer;
}
.mm-act:hover:not(:disabled) {
  background: var(--bg-elevated);
}
.mm-act.active {
  border-color: var(--accent-primary);
  color: var(--accent-primary);
}
.mm-act.danger:hover:not(:disabled) {
  color: #ef4444;
  border-color: #ef4444;
}
.mm-act:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.mm-hint {
  font-size: 11.5px;
  color: var(--text-muted);
}
.mm-editor-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 1fr;
}
.mm-editor-body.with-side {
  grid-template-columns: minmax(0, 1fr) 280px;
}
.mm-stage {
  min-width: 0;
  min-height: 360px;
  padding: 10px;
}
.mm-side {
  display: flex;
  flex-direction: column;
  min-height: 0;
  border-left: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
}
.mm-side-tabs {
  display: flex;
  border-bottom: 1px solid var(--border-subtle);
  padding: 4px 6px 0;
  gap: 4px;
}
.mm-side-tabs button {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--text-muted);
  padding: 6px 8px;
  font-size: 12px;
  cursor: pointer;
}
.mm-side-tabs button.active {
  color: var(--text-primary);
  border-bottom-color: var(--accent-primary);
}
.mm-outline-list {
  flex: 1;
  overflow-y: auto;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.mm-outline-item {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-primary);
  padding: 5px 8px;
  text-align: left;
  font-size: 12.5px;
  cursor: pointer;
}
.mm-outline-item:hover {
  background: var(--bg-elevated);
}
.mm-outline-item.active {
  background: color-mix(in srgb, var(--accent-primary) 16%, transparent);
  color: var(--accent-primary);
  font-weight: 600;
}
.mm-outline-item.root {
  font-weight: 700;
}
.mm-outline-ico {
  flex-shrink: 0;
  opacity: 0.65;
}
.mm-outline-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.mm-source-area {
  flex: 1;
  width: 100%;
  min-height: 260px;
  border: 0;
  resize: none;
  padding: 10px;
  background: transparent;
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.6;
  outline: none;
}
@media (max-width: 820px) {
  .mm-editor-body.with-side {
    grid-template-columns: 1fr;
    grid-template-rows: minmax(320px, 1fr) 220px;
  }
  .mm-side {
    border-left: 0;
    border-top: 1px solid var(--border-subtle);
  }
  .mm-hint {
    display: none;
  }
}
</style>
