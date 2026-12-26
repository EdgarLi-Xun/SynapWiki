<!-- 全局弹窗宿主组件：渲染由 dialog.ts 调度的确认框与输入框，并提供焦点锁定、焦点还原与 Escape 关闭。 -->
<script setup lang="ts">
/**
 * 全局弹窗宿主组件脚本。
 * 监听 activeDialog 状态变化，管理图标映射、输入校验、Tab 焦点陷阱、打开时自动聚焦与关闭后焦点还原。
 */
import { computed, nextTick, ref, watch } from 'vue'
import { AlertTriangle, Info, PencilLine, SlidersHorizontal, Trash2, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import {
  activeDialog,
  resolveActiveConfirm,
  resolveActivePrompt,
  useEscapeLayer,
} from './dialog'

/** 国际化翻译函数。 */
const { t } = useI18n()
/** 弹窗主体容器引用，用于限制 Tab 焦点环范围。 */
const panelRef = ref<HTMLElement | null>(null)
/** Prompt 模式输入框引用，用于打开与校验失败时自动聚焦并全选。 */
const inputRef = ref<HTMLInputElement | null>(null)
/** 取消按钮引用，危险确认框打开时优先聚焦此按钮以防误触。 */
const cancelBtnRef = ref<HTMLButtonElement | null>(null)
/** 确认按钮引用，非危险确认框打开时默认聚焦。 */
const confirmBtnRef = ref<HTMLButtonElement | null>(null)
/** Prompt 模式下的当前输入值。 */
const inputValue = ref('')
/** Prompt 模式下校验失败时展示的错误提示文本。 */
const validationError = ref('')
/** 打开弹窗前页面原本聚焦的元素，用于在弹窗关闭后恢复焦点。 */
let previousFocus: HTMLElement | null = null

/** 根据当前弹窗条目的 icon 字段解析对应的 Lucide 图标组件。 */
const iconComponent = computed(() => {
  switch (activeDialog.value?.icon) {
    case 'trash':
      return Trash2
    case 'warning':
      return AlertTriangle
    case 'edit':
      return PencilLine
    case 'sliders':
      return SlidersHorizontal
    default:
      return Info
  }
})

/** 处理取消/关闭/遮罩点击/Escape 操作，按弹窗类型结算取消结果。 */
function handleCancel() {
  // 读取当前弹窗实例，若已关闭则直接返回
  const current = activeDialog.value
  if (!current) return
  // confirm 结算 false，prompt 结算 null
  if (current.kind === 'confirm') resolveActiveConfirm(false)
  else resolveActivePrompt(null)
}

/** 处理确认/表单提交操作：confirm 直接返回 true，prompt 先执行校验再提交值。 */
function handleConfirm() {
  // 读取当前弹窗实例，若已关闭则直接返回
  const current = activeDialog.value
  if (!current) return
  // confirm 类型直接结算为已确认
  if (current.kind === 'confirm') {
    resolveActiveConfirm(true)
    return
  }
  // prompt 类型执行可选校验器获取错误文本
  const error = current.validate ? current.validate(inputValue.value) : null
  if (error) {
    // 展示校验错误并在 DOM 更新后重新聚焦选中输入框以便修改
    validationError.value = error
    void nextTick(() => {
      inputRef.value?.focus()
      inputRef.value?.select()
    })
    return
  }
  // 校验通过则结算用户输入的字符串
  resolveActivePrompt(inputValue.value)
}

/**
 * 弹窗面板内的键盘事件处理器：实现 Tab / Shift+Tab 焦点陷阱，防止焦点逃逸到背景页面。
 * @param event 原生键盘事件
 */
function onPanelKeydown(event: KeyboardEvent) {
  // 仅拦截 Tab 键且需确保面板 DOM 已挂载
  if (event.key !== 'Tab' || !panelRef.value) return
  // 查询弹窗内部所有可用且可聚焦的按钮、输入框及非负 tabindex 元素
  const focusables = Array.from(
    panelRef.value.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
  // 无可聚焦元素时不拦截
  if (!focusables.length) return
  // 记录首尾可聚焦节点
  const first = focusables[0]
  const last = focusables[focusables.length - 1]
  // 反向 Tab 且焦点已在首元素时循环跳转至末元素
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    // 正向 Tab 且焦点已在末元素时循环跳转至首元素
    event.preventDefault()
    first.focus()
  }
}

// 以高优先级 140 注册到全局 Escape 关闭栈（高于普通下拉菜单与抽屉）
useEscapeLayer(() => Boolean(activeDialog.value), handleCancel, 140)

// 监听激活弹窗变化，同步表单状态、保存/恢复焦点及设置初始焦点
watch(
  activeDialog,
  async (entry, prev) => {
    // 每次切换或关闭时清空上一次的校验错误
    validationError.value = ''
    // 从关闭态首次打开时记录触发前聚焦的 DOM 元素
    if (entry && !prev) {
      previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    }
    // 队列全部关闭时尝试把焦点归还给先前仍连接在文档上的元素
    if (!entry) {
      const target = previousFocus
      previousFocus = null
      if (target && target.isConnected) {
        await nextTick()
        target.focus()
      }
      return
    }
    // prompt 模式填入初始默认值，confirm 模式重置为空
    inputValue.value = entry.kind === 'prompt' ? entry.defaultValue : ''
    // 等待弹窗 DOM 渲染完成再聚焦目标控件
    await nextTick()
    if (entry.kind === 'prompt') {
      // 输入弹窗聚焦输入框并全选默认值方便直接覆盖输入
      inputRef.value?.focus()
      inputRef.value?.select()
    } else if (entry.tone === 'danger') {
      // 危险确认弹窗默认聚焦取消按钮，降低误按回车删除风险
      cancelBtnRef.value?.focus()
    } else {
      // 常规/警告确认弹窗默认聚焦确认按钮
      confirmBtnRef.value?.focus()
    }
  },
  { flush: 'post' },
)
</script>

<template>
  <!-- 通过 Teleport 挂载至 body 根节点，避免受父级层叠上下文或 overflow 裁剪 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div
        v-if="activeDialog"
        class="dialog-mask"
        @click.self="handleCancel"
      >
        <!-- 弹窗主体卡片：按 id 重建以确保动画与状态隔离，按类型设置 ARIA role 与关联标签 -->
        <div
          :key="activeDialog.id"
          ref="panelRef"
          class="dialog-panel"
          :class="`tone-${activeDialog.tone}`"
          :role="activeDialog.kind === 'confirm' ? 'alertdialog' : 'dialog'"
          aria-modal="true"
          :aria-labelledby="`sw-dialog-title-${activeDialog.id}`"
          :aria-describedby="activeDialog.message ? `sw-dialog-desc-${activeDialog.id}` : undefined"
          @keydown="onPanelKeydown"
        >
          <!-- 弹窗头部：语义图标、标题/描述文本以及右上角关闭按钮 -->
          <div class="dialog-head">
            <div class="dialog-icon" :class="`tone-${activeDialog.tone}`" aria-hidden="true">
              <component :is="iconComponent" :size="18" />
            </div>
            <div class="dialog-head-text">
              <h2 :id="`sw-dialog-title-${activeDialog.id}`" class="dialog-title">
                {{ activeDialog.title }}
              </h2>
              <p
                v-if="activeDialog.message"
                :id="`sw-dialog-desc-${activeDialog.id}`"
                class="dialog-message"
              >
                {{ activeDialog.message }}
              </p>
            </div>
            <button
              type="button"
              class="dialog-close"
              :aria-label="t('common.dialog.close')"
              @click="handleCancel"
            >
              <X :size="16" />
            </button>
          </div>

          <!-- 确认弹窗可选补充详情框 -->
          <p v-if="activeDialog.kind === 'confirm' && activeDialog.detail" class="dialog-detail">
            {{ activeDialog.detail }}
          </p>

          <!-- Prompt 输入表单分支或 Confirm 底部操作按钮分支 -->
          <form
            v-if="activeDialog.kind === 'prompt'"
            class="dialog-form"
            novalidate
            @submit.prevent="handleConfirm"
          >
            <label v-if="activeDialog.label" :for="`sw-dialog-input-${activeDialog.id}`" class="dialog-label">
              {{ activeDialog.label }}
            </label>
            <input
              :id="`sw-dialog-input-${activeDialog.id}`"
              ref="inputRef"
              v-model="inputValue"
              class="dialog-input"
              :type="activeDialog.inputType"
              :min="activeDialog.min"
              :max="activeDialog.max"
              :step="activeDialog.step"
              :placeholder="activeDialog.placeholder"
              @input="validationError = ''"
            />
            <!-- 输入校验错误优先展示，否则展示辅助 hint -->
            <p v-if="validationError" class="dialog-error" role="alert">{{ validationError }}</p>
            <p v-else-if="activeDialog.hint" class="dialog-hint">{{ activeDialog.hint }}</p>

            <!-- Prompt 表单按钮组 -->
            <div class="dialog-actions">
              <button
                ref="cancelBtnRef"
                type="button"
                class="btn-cancel"
                @click="handleCancel"
              >
                {{ activeDialog.cancelText }}
              </button>
              <button
                ref="confirmBtnRef"
                type="submit"
                class="btn-confirm"
                :class="`tone-${activeDialog.tone}`"
              >
                {{ activeDialog.confirmText }}
              </button>
            </div>
          </form>

          <div v-else class="dialog-actions">
            <button
              ref="cancelBtnRef"
              type="button"
              class="btn-cancel"
              @click="handleCancel"
            >
              {{ activeDialog.cancelText }}
            </button>
            <button
              ref="confirmBtnRef"
              type="button"
              class="btn-confirm"
              :class="`tone-${activeDialog.tone}`"
              @click="handleConfirm"
            >
              {{ activeDialog.confirmText }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 全屏半透明遮罩与背景模糊层 */
.dialog-mask {
  position: fixed;
  inset: 0;
  z-index: 140;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}

/* 弹窗主体卡片容器 */
.dialog-panel {
  width: min(432px, 100%);
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 16px;
  padding: 20px 20px 18px;
  box-shadow: var(--shadow-lg);
  display: grid;
  gap: 14px;
}

/* 危险色调弹窗强调边框 */
.dialog-panel.tone-danger {
  border-color: color-mix(in srgb, var(--accent-danger) 35%, var(--border-subtle));
}

/* 警告色调弹窗强调边框 */
.dialog-panel.tone-warning {
  border-color: color-mix(in srgb, var(--accent-warning) 40%, var(--border-subtle));
}

/* 头部横向布局：图标 + 文案 + 关闭按钮 */
.dialog-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

/* 语义图标方形徽章 */
.dialog-icon {
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: 10px;
  display: grid;
  place-items: center;
  background: var(--accent-soft);
  color: var(--accent-primary);
}

/* 危险语义图标配色 */
.dialog-icon.tone-danger {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 警告语义图标配色 */
.dialog-icon.tone-warning {
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
}

/* 头部标题与描述文字区 */
.dialog-head-text {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 4px;
  padding-top: 1px;
}

/* 弹窗标题样式 */
.dialog-title {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  line-height: 1.35;
  color: var(--text-primary);
}

/* 弹窗说明消息样式 */
.dialog-message {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--text-secondary);
  word-break: break-word;
}

/* 确认框可选详情信息块 */
.dialog-detail {
  margin: 0;
  padding: 9px 12px;
  border-radius: 10px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-muted);
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
}

/* 右上角关闭图标按钮 */
.dialog-close {
  width: 28px;
  height: 28px;
  flex-shrink: 0;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  margin: -3px -4px 0 0;
  transition: background-color 0.14s ease, color 0.14s ease;
}

/* 关闭按钮悬停态 */
.dialog-close:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

/* 输入表单垂直网格布局 */
.dialog-form {
  display: grid;
  gap: 8px;
}

/* 输入框标签样式 */
.dialog-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
}

/* 输入框基础外观与过渡 */
.dialog-input {
  width: 100%;
  border: 1px solid var(--border-strong);
  border-radius: 9px;
  background: var(--bg-canvas);
  color: var(--text-primary);
  padding: 9px 12px;
  font-size: 13.5px;
  font-family: inherit;
  outline: none;
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}

/* 输入框聚焦高亮外环 */
.dialog-input:focus {
  border-color: var(--accent-primary);
  box-shadow: 0 0 0 3px var(--accent-soft);
}

/* 输入辅助提示文本 */
.dialog-hint {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

/* 输入校验错误提示文本 */
.dialog-error {
  margin: 0;
  font-size: 12px;
  color: var(--accent-danger);
}

/* 底部右对齐操作按钮区 */
.dialog-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 6px;
}

/* 取消与确认按钮共享尺寸和交互动画 */
.btn-cancel,
.btn-confirm {
  height: 34px;
  padding: 0 15px;
  border-radius: 9px;
  font-size: 13px;
  font-weight: 500;
  font-family: inherit;
  cursor: pointer;
  transition: filter 0.14s ease, background-color 0.14s ease, border-color 0.14s ease, transform 0.1s ease;
}

/* 按钮按下轻微缩放反馈 */
.btn-cancel:active,
.btn-confirm:active {
  transform: scale(0.98);
}

/* 取消按钮边框与底色 */
.btn-cancel {
  border: 1px solid var(--border-strong);
  background: var(--bg-canvas);
  color: var(--text-primary);
}

/* 取消按钮悬停态 */
.btn-cancel:hover {
  background: var(--bg-elevated);
}

/* 确认按钮默认主色样式 */
.btn-confirm {
  border: 1px solid transparent;
  background: var(--accent-primary);
  color: #ffffff;
}

/* 危险操作确认按钮红底样式 */
.btn-confirm.tone-danger {
  background: var(--accent-danger);
  color: #ffffff;
}

/* 警告操作确认按钮配色 */
.btn-confirm.tone-warning {
  background: var(--btn-warning-bg);
  color: var(--btn-warning-text);
}

/* 确认按钮悬停提亮 */
.btn-confirm:hover {
  filter: brightness(1.06);
}

/* 键盘焦点可见轮廓，保证无障碍可操作性 */
.btn-cancel:focus-visible,
.btn-confirm:focus-visible,
.dialog-close:focus-visible {
  outline: 2px solid var(--accent-primary);
  outline-offset: 2px;
}
</style>
