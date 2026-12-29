<script setup lang="ts">
/**
 * 嵌入式脑图/流程图可视化编辑弹窗。
 * 用于普通 Markdown 文档预览区点击「编辑」后打开全画布编辑并写回原代码块。
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, X } from 'lucide-vue-next'
import MindmapEditor from './MindmapEditor.vue'
import FlowchartEditor from './FlowchartEditor.vue'
import { useEscapeLayer } from '../ui/dialog'

const props = defineProps<{
  open: boolean
  kind: 'mindmap' | 'flowchart'
  source: string
}>()

const emit = defineEmits<{
  close: []
  save: [content: string]
}>()

const { t } = useI18n()
const draft = ref(props.source)

watch(
  () => [props.open, props.source] as const,
  ([isOpen, src]) => {
    if (isOpen) draft.value = src
  },
)

useEscapeLayer(() => props.open, () => emit('close'))

function handleSave() {
  emit('save', draft.value)
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="diag-modal-mask" @click.self="emit('close')">
      <div class="diag-modal">
        <header class="diag-modal-head">
          <strong>
            {{ kind === 'mindmap' ? t('workspace.diagram.editMindmapTitle') : t('workspace.diagram.editFlowchartTitle') }}
          </strong>
          <div class="diag-modal-actions">
            <button type="button" class="diag-btn primary" @click="handleSave">
              <Check :size="14" /> {{ t('workspace.diagram.applyToDoc') }}
            </button>
            <button type="button" class="diag-btn" @click="emit('close')">
              <X :size="14" />
            </button>
          </div>
        </header>
        <div class="diag-modal-body">
          <MindmapEditor v-if="kind === 'mindmap'" v-model="draft" height="100%" />
          <FlowchartEditor v-else v-model="draft" height="100%" />
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.diag-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 90;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(2, 6, 23, 0.65);
  backdrop-filter: blur(4px);
}
.diag-modal {
  width: min(1240px, 96vw);
  height: min(820px, 90vh);
  display: flex;
  flex-direction: column;
  border-radius: 14px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: hidden;
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.45);
}
.diag-modal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border-subtle);
}
.diag-modal-actions {
  display: flex;
  gap: 8px;
}
.diag-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 13px;
  cursor: pointer;
}
.diag-btn.primary {
  background: var(--accent-primary);
  border-color: var(--accent-primary);
  color: #ffffff;
}
.diag-modal-body {
  flex: 1;
  min-height: 0;
  padding: 12px;
}
</style>
