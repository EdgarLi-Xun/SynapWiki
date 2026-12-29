<script setup lang="ts">
/**
 * 流程图自定义节点组件（供 @vue-flow/core 使用）。
 * 按语义类型渲染开始/结束、流程步骤、条件判断、数据/文档与注释五种视觉样式，并提供四向连线端口。
 */
import { Handle, Position } from '@vue-flow/core'
import type { FlowNodeKind } from '../../lib/diagram'

defineProps<{
  data: { label: string; kind: FlowNodeKind }
  selected?: boolean
}>()
</script>

<template>
  <div class="sw-flow-node" :class="[`kind-${data.kind || 'process'}`, { selected }]">
    <Handle id="top" type="target" :position="Position.Top" class="sw-handle" />
    <Handle id="left" type="target" :position="Position.Left" class="sw-handle" />
    <div class="sw-flow-label">{{ data.label }}</div>
    <Handle id="bottom" type="source" :position="Position.Bottom" class="sw-handle" />
    <Handle id="right" type="source" :position="Position.Right" class="sw-handle" />
  </div>
</template>

<style scoped>
.sw-flow-node {
  min-width: 132px;
  max-width: 240px;
  padding: 10px 16px;
  border-radius: 10px;
  border: 1.8px solid var(--accent-primary, #3b82f6);
  background: var(--bg-surface, #161d2b);
  color: var(--text-primary, #e2e8f0);
  font-size: 13px;
  font-weight: 500;
  text-align: center;
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.14);
  transition: box-shadow 0.15s ease, border-color 0.15s ease;
}
.sw-flow-node.selected {
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent-primary, #3b82f6) 35%, transparent);
}
.sw-flow-node.kind-start {
  border-radius: 999px;
  border-color: #10b981;
  background: color-mix(in srgb, #10b981 12%, var(--bg-surface, #161d2b));
}
.sw-flow-node.kind-decision {
  border-color: #f59e0b;
  border-radius: 4px;
  clip-path: polygon(12px 0%, calc(100% - 12px) 0%, 100% 50%, calc(100% - 12px) 100%, 12px 100%, 0% 50%);
  padding: 12px 22px;
  background: color-mix(in srgb, #f59e0b 12%, var(--bg-surface, #161d2b));
}
.sw-flow-node.kind-data {
  border-color: #8b5cf6;
  transform: skewX(-8deg);
  background: color-mix(in srgb, #8b5cf6 12%, var(--bg-surface, #161d2b));
}
.sw-flow-node.kind-data .sw-flow-label {
  transform: skewX(8deg);
}
.sw-flow-node.kind-note {
  border-style: dashed;
  border-color: var(--text-muted, #94a3b8);
  border-radius: 6px;
  font-weight: 400;
}
.sw-flow-label {
  word-break: break-word;
  line-height: 1.35;
}
.sw-handle {
  width: 8px;
  height: 8px;
  border: 1.5px solid var(--bg-canvas, #0f141e);
  background: var(--accent-primary, #3b82f6);
}
</style>
