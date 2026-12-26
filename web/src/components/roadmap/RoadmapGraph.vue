<script setup lang="ts">
/**
 * @component RoadmapGraph
 * @description 路线图节点依赖拓扑图组件，基于 VueFlow 渲染节点与前置依赖连线，并在节点拖拽结束时将最新坐标持久化至后端。
 */
// 导入 Vue 计算属性 API
import { computed } from 'vue'
// 导入 VueFlow 画布组件与节点、边、拖拽事件类型
import { VueFlow, type Node, type Edge, type NodeDragEvent } from '@vue-flow/core'
// 导入 VueFlow 基础布局样式
import '@vue-flow/core/dist/style.css'
// 导入 VueFlow 默认主题样式
import '@vue-flow/core/dist/theme-default.css'
// 导入统一 API 请求客户端
import { api } from '../../lib/api'

/** 路线图节点入参数据结构 */
type GraphNodeInput = {
  /** 节点唯一标识 */
  id: string
  /** 节点展示标题 */
  title: string
  /** 节点难度标识 */
  difficulty: string
  /** 节点学习进度状态 */
  progress_status: string
  /** 前置依赖节点 ID 列表 */
  prerequisite_ids?: string[]
  /** 持久化保存的画布坐标，为空时采用默认网格排布 */
  graph_pos?: { x: number; y: number } | null
}

/** 组件入参定义 */
const props = defineProps<{
  /** 当前路线图唯一标识 */
  roadmapId: string
  /** 待渲染的路线图节点列表 */
  nodes: GraphNodeInput[]
  /** 进度状态到当前语言文案的映射；缺省时回退原始状态码 */
  statusLabels?: Record<string, string>
}>()

// 计算转换后的 VueFlow 节点数组
const flowNodes = computed<Node[]>(() =>
  // 遍历入参节点并按下标生成画布节点配置
  props.nodes.map((n, idx) => ({
    // 使用业务节点 ID 作为画布节点标识
    id: n.id,
    // 优先使用有效持久化坐标，否则按三列网格计算初始位置
    position: n.graph_pos && typeof n.graph_pos.x === 'number'
      ? { x: n.graph_pos.x, y: n.graph_pos.y }
      : { x: (idx % 3) * 240 + 20, y: Math.floor(idx / 3) * 110 + 20 },
    // 拼接节点标题与当前语言的进度状态作为展示文案
    data: { label: `${n.title} [${props.statusLabels?.[n.progress_status] || n.progress_status}]` },
  })),
)

// 计算转换后的 VueFlow 前置依赖连线数组
const flowEdges = computed<Edge[]>(() => {
  // 构建当前节点 ID 集合用于过滤悬空依赖引用
  const valid = new Set(props.nodes.map((n) => n.id))
  // 初始化目标边列表
  const edges: Edge[] = []
  // 遍历每个节点的前置依赖列表
  for (const n of props.nodes) {
    // 遍历当前节点关联的所有前置节点 ID
    for (const pre of n.prerequisite_ids || []) {
      // 仅在前置节点存在于当前图时生成动画连线
      if (valid.has(pre)) {
        edges.push({ id: `${pre}-${n.id}`, source: pre, target: n.id, animated: true })
      }
    }
  }
  // 返回有效连线集合
  return edges
})

/**
 * 节点拖拽停止回调，将节点取整后的坐标异步持久化到服务端
 * @param evt VueFlow 节点拖拽事件对象
 */
function onNodeDragStop(evt: NodeDragEvent) {
  // 读取本次完成拖拽的目标节点
  const n = evt.node
  // 调用后端节点位置保存接口，并对坐标取整后静默忽略网络异常
  void api(`/api/v1/roadmaps/${props.roadmapId}/nodes/${n.id}/pos`, {
    method: 'PUT',
    body: JSON.stringify({ x: Math.round(n.position.x), y: Math.round(n.position.y) }),
  }).catch(() => {})
}
</script>

<template>
  <!-- 路线图拓扑画布容器 -->
  <div class="graph-box">
    <!-- VueFlow 图谱视图：初始化时自动适应视口，拖拽结束回写坐标 -->
    <VueFlow :nodes="flowNodes" :edges="flowEdges" fit-view-on-init @node-drag-stop="onNodeDragStop" />
  </div>
</template>

<style scoped>
/* 拓扑图固定高度画布外框与裁剪样式 */
.graph-box { height: 420px; width: 100%; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); overflow: hidden; }
</style>