<script setup lang="ts">
import { AlertTriangle, X } from 'lucide-vue-next'
import { useEscapeLayer } from '../ui/dialog'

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

const props = defineProps<{
  open: boolean
  title?: string
  result: SecretScanResult | null
  allowBypass?: boolean
}>()

const emit = defineEmits<{
  close: []
  bypass: []
}>()

useEscapeLayer(() => Boolean(props.open && props.result), () => emit('close'), 120)

const sevLabel: Record<string, string> = {
  high: '高危',
  medium: '中危',
  low: '提示',
}
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open && result" class="mask" @click.self="emit('close')">
        <div class="modal" role="alertdialog" aria-modal="true" :aria-label="title || '敏感凭证扫描告警'">
          <header>
            <div class="head-title">
              <AlertTriangle :size="18" class="warn-icon" />
              <strong>{{ title || '敏感凭证扫描告警' }}</strong>
            </div>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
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
    </Transition>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 120; display: grid; place-items: center; padding: 16px; }
.modal { width: min(560px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid color-mix(in srgb, var(--accent-warning) 55%, var(--border-subtle)); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
header { display: flex; justify-content: space-between; align-items: center; }
.head-title { display: inline-flex; align-items: center; gap: 8px; }
.warn-icon { color: var(--accent-warning); }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.list { max-height: 260px; overflow: auto; display: grid; gap: 8px; }
.row { display: flex; gap: 10px; align-items: flex-start; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; }
.row-body { display: grid; gap: 2px; font-size: 13px; min-width: 0; }
.row-body code { font-size: 12px; color: var(--accent-warning); word-break: break-all; }
.loc { font-size: 12px; color: var(--text-muted); }
.sev { font-size: 11px; padding: 2px 6px; border-radius: 4px; flex-shrink: 0; }
.sev.high { background: var(--accent-danger-soft); color: var(--accent-danger); }
.sev.medium { background: var(--accent-warning-soft); color: var(--accent-warning); }
.sev.low { background: var(--bg-elevated); color: var(--text-muted); }
.actions { display: flex; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
.primary, .danger-btn { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.danger-btn { border: 1px solid var(--accent-danger); background: transparent; color: var(--accent-danger); }
.danger-btn:hover { background: var(--accent-danger-soft); }
</style>