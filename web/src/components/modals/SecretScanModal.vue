<script setup lang="ts">
import { AlertTriangle, X } from 'lucide-vue-next'

export type SecretFinding = {
  rule_id: string
  label: string
  severity: 'high' | 'medium' | 'low'
  line: number
  column: number
  masked_preview: string
}

export type SecretScanResult = {
  state: 'clean' | 'warning'
  findings: SecretFinding[]
  scan_ms: number
}

defineProps<{
  open: boolean
  title?: string
  result: SecretScanResult | null
  allowBypass?: boolean
}>()

const emit = defineEmits<{
  close: []
  bypass: []
}>()

const sevLabel: Record<string, string> = {
  high: '高危',
  medium: '中危',
  low: '提示',
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open && result" class="mask" @click.self="emit('close')">
      <div class="modal">
        <header>
          <div class="head-title">
            <AlertTriangle :size="18" class="warn-icon" />
            <strong>{{ title || '敏感凭证扫描告警' }}</strong>
          </div>
          <button type="button" class="icon" @click="emit('close')"><X :size="16" /></button>
        </header>
        <p class="muted">
          本地 Secret Scanning 在 <strong>{{ result.scan_ms }} ms</strong> 内检测到
          <strong>{{ result.findings.length }}</strong> 处疑似敏感信息（仅展示脱敏预览）。
        </p>
        <div class="list">
          <div v-for="(f, idx) in result.findings" :key="`${f.rule_id}-${f.line}-${idx}`" class="row">
            <span class="sev" :class="f.severity">{{ sevLabel[f.severity] || f.severity }}</span>
            <div class="row-body">
              <strong>{{ f.label }}</strong>
              <span class="loc">第 {{ f.line }} 行，第 {{ f.column }} 列</span>
              <code>{{ f.masked_preview }}</code>
            </div>
          </div>
        </div>
        <div class="actions">
          <button type="button" class="primary" @click="emit('close')">返回脱敏修改</button>
          <button v-if="allowBypass" type="button" class="danger-btn" @click="emit('bypass')">确认风险，审计放行</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.6); z-index: 120; display: grid; place-items: center; }
.modal { width: min(560px, 92vw); background: var(--bg-surface); border: 1px solid #f59e0b; border-radius: 14px; padding: 18px; display: grid; gap: 12px; }
header { display: flex; justify-content: space-between; align-items: center; }
.head-title { display: inline-flex; align-items: center; gap: 8px; }
.warn-icon { color: #f59e0b; }
.icon { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.list { max-height: 260px; overflow: auto; display: grid; gap: 8px; }
.row { display: flex; gap: 10px; align-items: flex-start; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; }
.row-body { display: grid; gap: 2px; font-size: 13px; min-width: 0; }
.row-body code { font-size: 12px; color: var(--accent-warning); word-break: break-all; }
.loc { font-size: 12px; color: var(--text-muted); }
.sev { font-size: 11px; padding: 2px 6px; border-radius: 4px; flex-shrink: 0; }
.sev.high { background: color-mix(in srgb, #f87171 20%, transparent); color: #f87171; }
.sev.medium { background: color-mix(in srgb, #f59e0b 20%, transparent); color: #f59e0b; }
.sev.low { background: var(--bg-elevated); color: var(--text-muted); }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.primary, .danger-btn { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.danger-btn { border: 1px solid #f87171; background: transparent; color: #f87171; }
</style>