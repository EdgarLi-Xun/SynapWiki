<script setup lang="ts">
// 组件职责：文档树递归分支组件，负责渲染单个节点行、处理拖拽排序与入目录放置、悬停行内操作及递归展开子节点。
// 引入 Vue 计算属性与响应式引用
import { computed, ref } from 'vue'
// 引入国际化 composable
import { useI18n } from 'vue-i18n'
// 引入当前区域设置获取函数与默认节点标题本地化映射
import { displayNodeTitle, getCurrentLocale } from '../../i18n'
// 引入折叠箭头、文档类型与行内操作图标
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
  Network,
  Newspaper,
  Trash2,
  Workflow,
} from 'lucide-vue-next'
// 引入父组件导出的节点移动载荷与树节点类型
import type { MovePayload, TreeNode } from './DocTree.vue'

/**
 * 组件输入属性定义：描述当前渲染节点、全量树节点、选中状态、展开集合及嵌套深度。
 */
const props = defineProps<{
  /** 当前分支对应的节点数据 */
  node: TreeNode
  /** 全量扁平节点列表，用于查询子节点与同级排序兄弟 */
  nodes: TreeNode[]
  /** 当前激活选中的文档 ID（可选） */
  currentId?: string
  /** 当前处于展开状态的文件夹 ID 集合 */
  expandedIds: Set<string>
  /** 当前节点的递归嵌套层级，从 0 开始用于计算左侧缩进 */
  depth: number
}>()

/**
 * 组件派发事件定义：向上透传选中、折叠切换、创建、重命名、删除、移动与右键菜单事件。
 */
const emit = defineEmits<{
  /** 选中当前文档节点 */
  select: [id: string]
  /** 切换文件夹展开或折叠状态 */
  toggle: [id: string]
  /** 在指定父文件夹下新建文档或文件夹 */
  create: [payload: { parent_id?: string; is_folder: boolean; doc_type?: 'mindmap' | 'flowchart' }]
  /** 请求重命名指定节点 */
  rename: [id: string]
  /** 请求删除指定节点 */
  remove: [id: string]
  /** 请求移动拖拽节点至目标位置 */
  move: [payload: MovePayload]
  /** 请求打开右键上下文菜单 */
  context: [payload: { node: TreeNode; x: number; y: number }]
}>()

// 国际化翻译函数
const { t } = useI18n()
// 当前拖拽悬停的放置方位指示：before（上方）、inside（放入文件夹）、after（下方）或 null（无）
const dropPos = ref<'before' | 'inside' | 'after' | null>(null)

// 判断当前节点是否位于已展开集合中
const isExpanded = computed(() => props.expandedIds.has(props.node.id))

// 计算并排序当前节点的直接子节点：sort_order 升序 -> 文件夹优先 -> 本地化标题字典序
const children = computed(() =>
  props.nodes
    // 筛选父 ID 等于当前节点 ID 的直接子节点
    .filter((item) => item.parent_id === props.node.id)
    // 对子节点列表进行多级排序
    .sort((a, b) => {
      // 优先比较 sort_order，缺失值按 0 处理
      if ((a.sort_order ?? 0) !== (b.sort_order ?? 0)) {
        return (a.sort_order ?? 0) - (b.sort_order ?? 0)
      }
      // 排序权重相同时，文件夹排在普通文档前面
      if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1
      // 同类型按当前语言环境比较标题
      return a.title.localeCompare(b.title, getCurrentLocale())
    }),
)

// 根据节点是否为文件夹、展开态及 doc_type 解析对应图标组件
const iconComponent = computed(() => {
  // 文件夹节点按展开状态区分开合图标
  if (props.node.is_folder) return isExpanded.value ? FolderOpen : Folder
  // RFC 文档图标
  if (props.node.doc_type === 'rfc') return FileCode2
  // FAQ 文档图标
  if (props.node.doc_type === 'faq') return HelpCircle
  // Blog 文档图标
  if (props.node.doc_type === 'blog') return Newspaper
  // 脑图文档图标
  if (props.node.doc_type === 'mindmap') return Network
  // 流程图文档图标
  if (props.node.doc_type === 'flowchart') return Workflow
  // 其余文档类型统一使用默认文档图标
  return FileText
})

/**
 * 拖拽经过节点行时阻止默认行为与冒泡，并根据指针纵向位置比例判定放置模式。
 */
function onDragOver(event: DragEvent) {
  // 阻止浏览器默认拒绝放置行为
  event.preventDefault()
  // 阻止事件冒泡至根容器触发全局拖拽态干扰
  event.stopPropagation()
  // 读取当前节点行相对视口的几何矩形
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  // 计算鼠标在行高内的纵向比例（分母至少为 1 防止除零）
  const ratio = (event.clientY - rect.top) / Math.max(rect.height, 1)
  // 文件夹中部 25%~75% 区域判定为移入文件夹内部
  if (props.node.is_folder && ratio > 0.25 && ratio < 0.75) {
    dropPos.value = 'inside'
  // 上半区判定为插入到当前节点之前
  } else if (ratio < 0.5) {
    dropPos.value = 'before'
  // 下半区判定为插入到当前节点之后
  } else {
    dropPos.value = 'after'
  }
}

/**
 * 拖拽离开当前节点行时清除放置指示高亮。
 */
function onDragLeave() {
  // 清空落点方位状态
  dropPos.value = null
}

/**
 * 计算拖拽节点插入到目标兄弟列表指定位置（before / after）时的新 sort_order 权重。
 */
function computeOrderForSibling(dragId: string, parentId: string | null, pos: 'before' | 'after') {
  // 筛选目标父级下除自身外的兄弟节点并按权重与标题排序
  const siblings = props.nodes
    .filter((item) => item.parent_id === parentId && item.id !== dragId)
    .sort((a, b) => (a.sort_order ?? 0) - (b.sort_order ?? 0) || a.title.localeCompare(b.title, getCurrentLocale()))
  // 定位当前悬停参考节点在兄弟列表中的索引
  const idx = siblings.findIndex((item) => item.id === props.node.id)
  // 未找到参考节点时退化为末尾权重
  if (idx < 0) return siblings.length * 10
  // 根据放置方位计算目标插入下标
  const insertAt = pos === 'before' ? idx : idx + 1
  // 插入到首位时取首节点权重减 10
  if (insertAt === 0) return (siblings[0]?.sort_order ?? 10) - 10
  // 插入到末尾时取尾节点权重加 10
  if (insertAt >= siblings.length) return (siblings[siblings.length - 1]?.sort_order ?? 0) + 10
  // 插入中间时读取前后相邻节点的权重（缺失值按索引*10 兜底）
  const prev = siblings[insertAt - 1].sort_order ?? (insertAt - 1) * 10
  const next = siblings[insertAt].sort_order ?? insertAt * 10
  // 前后间距大于 1 时取整数中值避免重排其他兄弟节点
  if (next - prev > 1) return Math.floor((prev + next) / 2)
  // 相邻无空隙时返回后继节点权重交由后端处理顺移
  return next
}

/**
 * 处理节点放置事件：解析拖拽源 ID 与落点模式，并向父级派发 move 事件。
 */
function onDrop(event: DragEvent) {
  // 阻止浏览器默认放置处理（如打开链接或文本）
  event.preventDefault()
  // 阻止冒泡，避免同时触发根容器的 onRootDrop
  event.stopPropagation()
  // 获取当前落点方位；若为空则文件夹默认 inside、文档默认 after
  const pos = dropPos.value ?? (props.node.is_folder ? 'inside' : 'after')
  // 立即清理放置视觉指示
  dropPos.value = null
  // 读取被拖拽节点 ID
  const dragId = event.dataTransfer?.getData('text/plain')
  // 无有效 ID 或拖到自身时直接忽略
  if (!dragId || dragId === props.node.id) return

  // 放置到文件夹内部：追加为该文件夹的最后一个子节点
  if (pos === 'inside' && props.node.is_folder) {
    // 统计排除自身后的已有直接子节点数
    const childCount = props.nodes.filter((item) => item.parent_id === props.node.id && item.id !== dragId).length
    // 派发移动至当前文件夹内部的事件
    emit('move', { id: dragId, parent_id: props.node.id, sort_order: childCount * 10 })
    return
  }
  // 放置到同级前后：保持与当前参考节点相同的 parent_id
  const parentId = props.node.parent_id
  // 计算目标排序权重并派发 move 事件
  emit('move', {
    id: dragId,
    parent_id: parentId,
    sort_order: computeOrderForSibling(dragId, parentId, pos === 'before' ? 'before' : 'after'),
  })
}

/**
 * 处理点击节点行行为：文件夹切换展开态，文档节点触发选中。
 */
function onClickRow() {
  // 点击文件夹行时切换折叠状态并返回
  if (props.node.is_folder) {
    emit('toggle', props.node.id)
    return
  }
  // 点击普通文档行时选中该文档
  emit('select', props.node.id)
}

/**
 * 处理节点行右键菜单事件：拦截浏览器原生菜单并通知父级在光标处打开自定义菜单。
 */
function onContextMenu(event: MouseEvent) {
  // 禁止弹出浏览器默认右键菜单
  event.preventDefault()
  // 向父级派发菜单节点与鼠标视口坐标
  emit('context', { node: props.node, x: event.clientX, y: event.clientY })
}

/**
 * 点击行内“更多”按钮时，在按钮左下角下方 4px 处打开与右键一致的上下文菜单。
 */
function openMore(event: MouseEvent) {
  // 读取“更多”按钮在视口中的位置矩形
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  // 派发上下文菜单事件并定位到按钮正下方
  emit('context', { node: props.node, x: rect.left, y: rect.bottom + 4 })
}
</script>

<template>
  <!-- 单个树分支容器：包含当前节点行与其展开的子节点列表 -->
  <div class="branch">
    <!-- 节点交互行：根据 depth 计算左缩进，并支持拖拽排序、点击与右键菜单 -->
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
      <!-- 折叠指示箭头（仅文件夹可点击切换），非文件夹使用等宽占位保持对齐 -->
      <span v-if="node.is_folder" class="caret" @click.stop="emit('toggle', node.id)">
        <ChevronDown v-if="isExpanded" :size="14" />
        <ChevronRight v-else :size="14" />
      </span>
      <span v-else class="caret-placeholder" />
      <!-- 节点类型图标 -->
      <component :is="iconComponent" :size="14" class="node-icon" />
      <!-- 节点标题，超长单行省略并通过 title 提示全文 -->
      <span class="title" :title="displayNodeTitle(node.title)">{{ displayNodeTitle(node.title) }}</span>
      <!-- 悬停或选中时显示的行内快捷操作栏 -->
      <span class="row-actions">
        <!-- 文件夹专属快捷按钮：新建子文档 -->
        <button
          v-if="node.is_folder"
          type="button"
          :title="t('workspace.tree.newChildDoc')"
          @click.stop="emit('create', { parent_id: node.id, is_folder: false })"
        >
          <FilePlus2 :size="13" />
        </button>
        <!-- 删除当前节点按钮 -->
        <button
          type="button"
          class="danger"
          :title="t('common.actions.delete')"
          :aria-label="t('common.actions.delete')"
          @click.stop="emit('remove', node.id)"
        >
          <Trash2 :size="13" />
        </button>
        <!-- 更多操作按钮：触发与右键相同的上下文菜单 -->
        <button type="button" :title="t('workspace.tree.moreActions')" @click.stop="openMore">
          <MoreHorizontal :size="13" />
        </button>
      </span>
    </div>
    <!-- 文件夹展开时递归渲染所有直接子节点分支，并透传树级事件 -->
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
/* 分支纵向排列容器 */
.branch { display: grid; gap: 1px; }
/* 树节点行基础布局、字体与过渡动画 */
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
/* 节点行悬停高亮 */
.node:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 当前选中文档行高亮与加粗 */
.node.active { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
/* 选中节点行左侧竖向强调指示条 */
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
/* 选中态下图标随主色高亮 */
.node.active .node-icon { color: var(--accent-primary); }
/* 拖拽进入文件夹内部时的边框与半透明背景提示 */
.node.drop-inside { border-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 14%, transparent); }
/* 拖拽插入到节点前/后时的横向插入参考线 */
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
/* 上方插入线定位 */
.node.drop-before::before { top: -1px; }
/* 下方插入线定位 */
.node.drop-after::after { bottom: -1px; }
/* 折叠箭头与占位元素等宽设置，保证树列对齐 */
.caret, .caret-placeholder { width: 14px; display: inline-flex; justify-content: center; flex-shrink: 0; color: var(--text-muted); }
/* 节点图标禁止收缩并保持弱化灰阶 */
.node-icon { flex-shrink: 0; color: var(--text-muted); }
/* 节点标题自适应宽度并单行省略溢出 */
.title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 行内快捷操作栏默认隐藏 */
.row-actions { display: none; gap: 2px; align-items: center; }
/* 悬停或选中时显示行内快捷操作栏 */
.node:hover .row-actions, .node.active .row-actions { display: flex; }
/* 行内操作按钮基础样式 */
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
/* 行内常规操作按钮悬停态 */
.row-actions button:hover { color: var(--text-primary); background: var(--bg-canvas); }
/* 行内删除按钮悬停危险色反馈 */
.row-actions button.danger:hover { color: var(--accent-danger); background: var(--accent-danger-soft); }
</style>
