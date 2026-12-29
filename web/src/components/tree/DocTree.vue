<script setup lang="ts">
// 组件职责：文档树容器组件，管理根节点排序渲染、文件夹展开集合、根区域拖拽放置与全局右键上下文菜单。
// 引入 Vue 响应式与生命周期工具
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
// 引入国际化 composable
import { useI18n } from 'vue-i18n'
// 引入操作与空态图标
import { FilePlus2, FolderOpen, FolderPlus, Network, PencilLine, Trash2, Workflow } from 'lucide-vue-next'
// 引入当前区域设置读取函数，用于本地化标题排序
import { getCurrentLocale } from '../../i18n'
// 引入递归树分支组件
import TreeBranch from './TreeBranch.vue'
// 引入全局 Escape 层管理 hook，使右键菜单按 Esc 时优先关闭
import { useEscapeLayer } from '../ui/dialog'

/**
 * 文档树节点数据结构，描述文件夹或文档在树中的元信息与排序位置。
 */
export type TreeNode = {
  /** 节点唯一标识 */
  id: string
  /** 父节点 ID；为 null 时表示顶层根节点 */
  parent_id: string | null
  /** 节点显示标题 */
  title: string
  /** 可选的 URL slug 标识 */
  slug?: string
  /** 是否为文件夹节点；true 为文件夹，false 为文档 */
  is_folder: boolean
  /** 文档类型标识（如 rfc、faq、blog 或普通文档） */
  doc_type: string
  /** 文档状态值 */
  status: string
  /** 同级排序权重，数值越小越靠前 */
  sort_order: number
}

/**
 * 节点拖拽移动事件载荷，向父级传递目标父节点与排序权重。
 */
export type MovePayload = {
  /** 被移动节点 ID */
  id: string
  /** 目标父节点 ID；为 null 表示移动到根层级 */
  parent_id: string | null
  /** 目标位置排序权重 */
  sort_order: number
}

/** 组件输入属性：nodes 为全量扁平节点列表，currentId 为当前选中节点 ID（可选） */
const props = defineProps<{ nodes: TreeNode[]; currentId?: string }>()
/** 组件派发事件：节点选中、新建文档或文件夹、重命名、删除、拖拽移动 */
const emit = defineEmits<{
  /** 选中某个文档节点，载荷为节点 ID */
  select: [id: string]
  /** 请求新建节点，载荷包含可选父节点 ID、是否文件夹标志及可选图表类型 */
  create: [payload: { parent_id?: string; is_folder: boolean; doc_type?: 'mindmap' | 'flowchart' }]
  /** 请求重命名指定节点，载荷为节点 ID */
  rename: [id: string]
  /** 请求删除指定节点，载荷为节点 ID */
  remove: [id: string]
  /** 请求移动节点到目标父级与排序位置 */
  move: [payload: MovePayload]
}>()

// 国际化翻译函数
const { t } = useI18n()
// 当前处于展开状态的文件夹 ID 集合，使用不可变替换以触发视图更新
const expandedIds = ref<Set<string>>(new Set())
// 右键菜单当前状态（目标节点与视口坐标）；为 null 时表示菜单关闭
const menuState = ref<{ node: TreeNode; x: number; y: number } | null>(null)

/**
 * 对节点列表进行本地副本排序：先按 sort_order 升序，再让文件夹排在文档之前，最后按当前语言环境比较标题。
 */
function sortNodes(list: TreeNode[]) {
  // 拷贝数组避免原地修改外部传入的响应式数据
  return [...list].sort((a, b) => {
    // 优先比较 sort_order，缺失值按 0 处理
    if ((a.sort_order ?? 0) !== (b.sort_order ?? 0)) {
      return (a.sort_order ?? 0) - (b.sort_order ?? 0)
    }
    // sort_order 相同时，文件夹排在普通文档前面
    if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1
    // 同类型节点按当前界面语言区域比较标题字典序
    return a.title.localeCompare(b.title, getCurrentLocale())
  })
}

// 监听节点列表变化：当尚未记录任何展开项时，默认展开当前列表中的全部文件夹
watch(
  () => props.nodes,
  (list) => {
    // 复制现有展开集合以便批量修改
    const next = new Set(expandedIds.value)
    // 标记本次是否有新增展开节点
    let changed = false
    // 遍历所有节点查找待默认展开的文件夹
    for (const n of list) {
      // 仅在原集合为空时默认展开所有文件夹，避免覆盖用户手动折叠状态
      if (n.is_folder && !next.has(n.id) && expandedIds.value.size === 0) {
        // 将文件夹 ID 加入展开集合
        next.add(n.id)
        // 标记集合已变更
        changed = true
      }
    }
    // 若有新增项则整体替换 ref 值以触发响应式更新
    if (changed) expandedIds.value = next
  },
  // 初始化时立即执行一次，确保首次加载即可展开文件夹
  { immediate: true },
)

/**
 * 筛选并排序所有没有父节点的顶层根节点。
 */
function roots() {
  // 过滤 parent_id 为空值的节点后调用统一排序函数
  return sortNodes(props.nodes.filter((node) => !node.parent_id))
}

/**
 * 切换指定文件夹节点的展开/折叠状态。
 */
function toggleExpand(id: string) {
  // 基于当前集合创建副本
  const next = new Set(expandedIds.value)
  // 已展开则移除，未展开则加入
  if (next.has(id)) next.delete(id)
  else next.add(id)
  // 替换集合引用以通知子树重渲染
  expandedIds.value = next
}

/**
 * 打开指定节点的右键上下文菜单并记录视口定位坐标。
 */
function openMenu(payload: { node: TreeNode; x: number; y: number }) {
  // 保存目标节点与菜单弹出坐标
  menuState.value = payload
}

/**
 * 关闭当前打开的右键上下文菜单。
 */
function closeMenu() {
  // 清空菜单状态以卸载菜单节点
  menuState.value = null
}

/**
 * 计算右键菜单的 fixed 定位样式，防止菜单超出视口右边界或下边界。
 */
const menuStyle = computed(() => {
  // 菜单关闭时不返回内联样式
  if (!menuState.value) return undefined
  // 与视口四边保留的最小安全边距（px）
  const margin = 8
  // 菜单预估宽度（px）
  const estWidth = 160
  // 菜单预估高度（px）：文件夹比文档多出新建子项，高度更高
  const estHeight = menuState.value.node.is_folder ? 232 : 92
  // 计算允许的最大 left 与 top，避免小视口下出现负偏移
  const maxX = Math.max(margin, window.innerWidth - estWidth - margin)
  const maxY = Math.max(margin, window.innerHeight - estHeight - margin)
  // 将原始点击坐标钳制在 [margin, max] 范围内
  return {
    left: `${Math.min(Math.max(margin, menuState.value.x), maxX)}px`,
    top: `${Math.min(Math.max(margin, menuState.value.y), maxY)}px`,
  }
})

// 注册 Escape 键关闭层（优先级 60，与菜单 z-index 一致），仅在菜单打开时激活
useEscapeLayer(() => Boolean(menuState.value), closeMenu, 60)

/**
 * 处理节点拖拽放置到文档树空白根区域，将被拖拽节点移动到根层级末尾。
 */
function onRootDrop(event: DragEvent) {
  // 从拖拽数据中读取被移动节点 ID
  const id = event.dataTransfer?.getData('text/plain')
  // 无有效节点 ID 时直接忽略
  if (!id) return
  // 过滤排除自身后的现有根节点列表
  const rootSiblings = roots().filter((n) => n.id !== id)
  // 派发 move 事件，将节点挂载到根层并以间隔 10 赋予末尾排序值
  emit('move', { id, parent_id: null, sort_order: rootSiblings.length * 10 })
}

/**
 * 执行右键上下文菜单中的具体动作（新建子文档、新建子文件夹、重命名、删除）。
 */
function menuAction(action: 'doc' | 'mindmap' | 'flowchart' | 'folder' | 'rename' | 'remove') {
  // 在关闭菜单前先缓存目标节点引用
  const target = menuState.value?.node
  // 立即关闭菜单避免 UI 残留
  closeMenu()
  // 目标节点缺失时直接退出
  if (!target) return
  // 新建子文档/子脑图/子流程图/子文件夹：先确保目标文件夹处于展开态，再派发 create 事件
  if (action === 'doc' || action === 'mindmap' || action === 'flowchart' || action === 'folder') {
    const next = new Set(expandedIds.value)
    next.add(target.id)
    expandedIds.value = next
    if (action === 'folder') {
      emit('create', { parent_id: target.id, is_folder: true })
    } else if (action === 'mindmap' || action === 'flowchart') {
      emit('create', { parent_id: target.id, is_folder: false, doc_type: action })
    } else {
      emit('create', { parent_id: target.id, is_folder: false })
    }
  }
  // 重命名目标节点
  if (action === 'rename') emit('rename', target.id)
  // 删除目标节点
  if (action === 'remove') emit('remove', target.id)
}

// 挂载后注册全局监听：点击任意位置、任意容器滚动（捕获阶段）或窗口缩放时自动关闭菜单
onMounted(() => {
  window.addEventListener('click', closeMenu)
  window.addEventListener('scroll', closeMenu, true)
  window.addEventListener('resize', closeMenu)
})
// 卸载前清理对应的全局事件监听，防止内存泄漏
onBeforeUnmount(() => {
  window.removeEventListener('click', closeMenu)
  window.removeEventListener('scroll', closeMenu, true)
  window.removeEventListener('resize', closeMenu)
})
</script>

<template>
  <!-- 文档树根容器，支持将节点拖拽放置到空白处移回根层级 -->
  <div class="tree" @dragover.prevent @drop="onRootDrop">
    <!-- 空态提示：无任何节点时展示引导卡片与快速创建按钮 -->
    <div v-if="!nodes.length" class="empty">
      <!-- 空态图标徽标 -->
      <div class="empty-icon"><FolderOpen :size="18" /></div>
      <p>{{ t('workspace.tree.empty') }}</p>
      <!-- 空态快捷创建按钮组：新建文档 / 新建文件夹 -->
      <div class="empty-actions">
        <button type="button" class="empty-btn primary" @click="emit('create', { is_folder: false })">
          <FilePlus2 :size="13" />
          {{ t('workspace.tree.newDoc') }}
        </button>
        <button type="button" class="empty-btn" @click="emit('create', { is_folder: true })">
          <FolderPlus :size="13" />
          {{ t('workspace.tree.folder') }}
        </button>
      </div>
    </div>
    <!-- 顶层根节点递归分支列表，透传选中、展开、CRUD、移动与右键事件 -->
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

    <!-- 右键上下文菜单：挂载到 body 避免被侧栏滚动容器裁剪 -->
    <Teleport to="body">
      <div
        v-if="menuState"
        class="context-menu"
        role="menu"
        :style="menuStyle"
        @click.stop
        @contextmenu.prevent
      >
        <!-- 文件夹专属菜单项：新建子文档 -->
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('doc')">
          <FilePlus2 :size="14" />
          {{ t('workspace.tree.newChildDoc') }}
        </button>
        <!-- 文件夹专属菜单项：新建脑图 -->
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('mindmap')">
          <Network :size="14" />
          {{ t('workspace.tree.newChildMindmap') }}
        </button>
        <!-- 文件夹专属菜单项：新建流程图 -->
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('flowchart')">
          <Workflow :size="14" />
          {{ t('workspace.tree.newChildFlowchart') }}
        </button>
        <!-- 文件夹专属菜单项：新建子文件夹 -->
        <button v-if="menuState.node.is_folder" type="button" role="menuitem" @click="menuAction('folder')">
          <FolderPlus :size="14" />
          {{ t('workspace.tree.newChildFolder') }}
        </button>
        <!-- 通用菜单项：重命名 -->
        <button type="button" role="menuitem" @click="menuAction('rename')">
          <PencilLine :size="14" />
          {{ t('workspace.tree.rename') }}
        </button>
        <!-- 菜单分割线，区分常规操作与危险删除操作 -->
        <div class="menu-divider" />
        <!-- 危险操作菜单项：删除节点 -->
        <button type="button" role="menuitem" class="danger" @click="menuAction('remove')">
          <Trash2 :size="14" />
          {{ t('common.actions.delete') }}
        </button>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
/* 树根容器：保留最小高度以承接空白处拖拽放置 */
.tree { display: grid; gap: 2px; min-height: 120px; align-content: start; }
/* 空态引导卡片：虚线边框与居中排布 */
.empty {
  color: var(--text-muted); font-size: 12.5px; padding: 18px 12px; margin-top: 4px;
  border: 1px dashed var(--border-strong); border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--bg-surface) 65%, transparent);
  display: grid; gap: 8px; justify-items: center; text-align: center;
}
/* 空态图标正方形底框 */
.empty-icon {
  width: 34px; height: 34px; border-radius: var(--radius-sm);
  display: grid; place-items: center;
  background: var(--bg-elevated); color: var(--text-muted);
}
/* 空态说明文案 */
.empty p { margin: 0; font-size: 12px; }
/* 空态快捷按钮行 */
.empty-actions { display: flex; gap: 6px; width: 100%; justify-content: center; margin-top: 2px; }
/* 空态通用按钮样式 */
.empty-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 5px;
  border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-secondary);
  border-radius: var(--radius-xs); padding: 5px 10px; cursor: pointer; font-size: 12px; font-weight: 500;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
/* 空态通用按钮悬停高亮 */
.empty-btn:hover { background: var(--bg-elevated); color: var(--text-primary); border-color: var(--border-strong); }
/* 空态主按钮（新建文档）强调样式 */
.empty-btn.primary {
  border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent);
  background: var(--accent-soft); color: var(--accent-primary);
}
/* 空态主按钮悬停实心主色 */
.empty-btn.primary:hover {
  background: var(--accent-primary); border-color: var(--accent-primary); color: #fff;
}
/* 浮层右键上下文菜单容器，层级与 Escape 监听优先级保持一致 */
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
/* 菜单项按钮基础布局与过渡 */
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
/* 菜单项悬停背景 */
.context-menu button:hover { background: var(--bg-elevated); }
/* 菜单项分割线 */
.menu-divider { height: 1px; background: var(--border-subtle); margin: 3px 6px; }
/* 危险操作菜单项（删除）文本色 */
.context-menu button.danger { color: var(--accent-danger); }
/* 危险操作菜单项悬停底色 */
.context-menu button.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
</style>
