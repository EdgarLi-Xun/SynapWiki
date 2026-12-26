<script setup lang="ts">
/**
 * 敏感信息扫描告警弹窗组件。
 * 展示本次扫描耗时与命中的风险项详情（严重度、行列位置及脱敏预览），并支持返回编辑或按配置强制绕过告警。
 */
// Vue 计算属性工具。
import { computed } from 'vue'
// 国际化文案钩子。
import { useI18n } from 'vue-i18n'
// 警告与关闭图标组件。
import { AlertTriangle, X } from 'lucide-vue-next'
// 弹窗 Esc 键层级管理钩子。
import { useEscapeLayer } from '../ui/dialog'

/**
 * 单条敏感信息命中项数据结构。
 */
export type SecretFinding = {
  /** 命中的检测规则唯一标识。 */
  rule_id: string
  /** 检测规则对应的可读标题。 */
  label: string
  /** 风险严重等级：high（高）、medium（中）、low（低）。 */
  severity: 'high' | 'medium' | 'low'
  /** 命中内容所在行号。 */
  line: number
  /** 命中内容所在列号。 */
  column: number
  /** 脱敏处理后的命中内容预览文本。 */
  masked_preview: string
}

/**
 * 敏感信息扫描结果数据结构。
 */
export type SecretScanResult = {
  /** 扫描状态：clean（无风险）或 warning（存在告警项）。 */
  state: 'clean' | 'warning'
  /** 命中的敏感信息条目列表。 */
  findings: SecretFinding[]
  /** 本次扫描耗时（单位：毫秒）。 */
  scan_ms: number
}

/**
 * 组件入参定义。
 */
const props = defineProps<{
  /** 控制弹窗显隐状态。 */
  open: boolean
  /** 自定义弹窗标题；未传时使用默认国际化标题。 */
  title?: string
  /** 扫描结果数据；为 null 时不渲染弹窗内容。 */
  result: SecretScanResult | null
  /** 是否允许用户忽略告警继续提交。 */
  allowBypass?: boolean
}>()

/**
 * 组件事件定义。
 */
const emit = defineEmits<{
  /** 关闭弹窗并返回编辑。 */
  close: []
  /** 用户确认强制绕过敏感信息告警。 */
  bypass: []
}>()

// 解构国际化翻译函数。
const { t } = useI18n()

// 仅在弹窗打开且存在扫描结果时响应 Esc 键关闭，层级 120 与遮罩 z-index 保持一致。
useEscapeLayer(() => Boolean(props.open && props.result), () => emit('close'), 120)

// 风险等级枚举值到国际化展示文案的映射表。
const sevLabel = computed<Record<string, string>>(() => ({
  // 高危风险标签。
  high: t('modals.secretScan.severity.high'),
  // 中危风险标签。
  medium: t('modals.secretScan.severity.medium'),
  // 低危风险标签。
  low: t('modals.secretScan.severity.low'),
}))
</script>

<template>
  <!-- 将敏感信息告警弹窗挂载到 body 下 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open && result" class="mask" @click.self="emit('close')">
        <!-- 告警对话框主体 -->
        <div class="modal" role="alertdialog" aria-modal="true" :aria-label="title || t('modals.secretScan.defaultTitle')">
          <!-- 弹窗头部：警告图标、标题与关闭按钮 -->
          <header>
            <div class="head-title">
              <AlertTriangle :size="18" class="warn-icon" />
              <strong>{{ title || t('modals.secretScan.defaultTitle') }}</strong>
            </div>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>
          <!-- 扫描摘要：展示耗时与命中总数 -->
          <i18n-t keypath="modals.secretScan.summary" tag="p" class="muted">
            <template #ms><strong>{{ result.scan_ms }} ms</strong></template>
            <template #count><strong>{{ result.findings.length }}</strong></template>
          </i18n-t>
          <!-- 命中风险项列表 -->
          <div class="list">
            <!-- 单条风险命中卡片：严重度徽章、规则名称、行列位置与脱敏预览 -->
            <div v-for="(f, idx) in result.findings" :key="`${f.rule_id}-${f.line}-${idx}`" class="row">
              <span class="sev" :class="f.severity">{{ sevLabel[f.severity] || f.severity }}</span>
              <div class="row-body">
                <strong>{{ f.label }}</strong>
                <span class="loc">{{ t('modals.secretScan.location', { line: f.line, column: f.column }) }}</span>
                <code>{{ f.masked_preview }}</code>
              </div>
            </div>
          </div>
          <!-- 底部操作按钮组：返回编辑与可选的强制绕过按钮 -->
          <div class="actions">
            <button type="button" class="primary" @click="emit('close')">{{ t('modals.secretScan.backToEdit') }}</button>
            <button v-if="allowBypass" type="button" class="danger-btn" @click="emit('bypass')">{{ t('modals.secretScan.bypass') }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 弹窗遮罩与居中容器，高层级确保覆盖普通业务弹窗 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 120; display: grid; place-items: center; padding: 16px; }
/* 告警卡片容器，采用警告色混合边框突出风险 */
.modal { width: min(560px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid color-mix(in srgb, var(--accent-warning) 55%, var(--border-subtle)); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
/* 弹窗头部布局与警告图标配色 */
header { display: flex; justify-content: space-between; align-items: center; }
.head-title { display: inline-flex; align-items: center; gap: 8px; }
.warn-icon { color: var(--accent-warning); }
/* 关闭图标按钮与悬停态 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 摘要说明文本 */
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
/* 命中项滚动列表与单条布局 */
.list { max-height: 260px; overflow: auto; display: grid; gap: 8px; }
.row { display: flex; gap: 10px; align-items: flex-start; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; }
.row-body { display: grid; gap: 2px; font-size: 13px; min-width: 0; }
.row-body code { font-size: 12px; color: var(--accent-warning); word-break: break-all; }
.loc { font-size: 12px; color: var(--text-muted); }
/* 风险等级徽章配色 */
.sev { font-size: 11px; padding: 2px 6px; border-radius: 4px; flex-shrink: 0; }
.sev.high { background: var(--accent-danger-soft); color: var(--accent-danger); }
.sev.medium { background: var(--accent-warning-soft); color: var(--accent-warning); }
.sev.low { background: var(--bg-elevated); color: var(--text-muted); }
/* 底部按钮栏及主按钮、危险绕过按钮样式 */
.actions { display: flex; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
.primary, .danger-btn { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.danger-btn { border: 1px solid var(--accent-danger); background: transparent; color: var(--accent-danger); }
.danger-btn:hover { background: var(--accent-danger-soft); }
</style>