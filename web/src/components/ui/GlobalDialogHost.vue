<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { AlertTriangle, Info, PencilLine, SlidersHorizontal, Trash2, X } from 'lucide-vue-next'
import {
  activeDialog,
  resolveActiveConfirm,
  resolveActivePrompt,
  useEscapeLayer,
} from './dialog'

const panelRef = ref<HTMLElement | null>(null)
const inputRef = ref<HTMLInputElement | null>(null)
const cancelBtnRef = ref<HTMLButtonElement | null>(null)
const confirmBtnRef = ref<HTMLButtonElement | null>(null)
const inputValue = ref('')
const validationError = ref('')
let previousFocus: HTMLElement | null = null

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

function handleCancel() {
  const current = activeDialog.value
  if (!current) return
  if (current.kind === 'confirm') resolveActiveConfirm(false)
  else resolveActivePrompt(null)
}

function handleConfirm() {
  const current = activeDialog.value
  if (!current) return
  if (current.kind === 'confirm') {
    resolveActiveConfirm(true)
    return
  }
  const error = current.validate ? current.validate(inputValue.value) : null
  if (error) {
    validationError.value = error
    void nextTick(() => {
      inputRef.value?.focus()
      inputRef.value?.select()
    })
    return
  }
  resolveActivePrompt(inputValue.value)
}

function onPanelKeydown(event: KeyboardEvent) {
  if (event.key !== 'Tab' || !panelRef.value) return
  const focusables = Array.from(
    panelRef.value.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
  if (!focusables.length) return
  const first = focusables[0]
  const last = focusables[focusables.length - 1]
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

useEscapeLayer(() => Boolean(activeDialog.value), handleCancel, 140)

watch(
  activeDialog,
  async (entry, prev) => {
    validationError.value = ''
    if (entry && !prev) {
      previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    }
    if (!entry) {
      const target = previousFocus
      previousFocus = null
      if (target && target.isConnected) {
        await nextTick()
        target.focus()
      }
      return
    }
    inputValue.value = entry.kind === 'prompt' ? entry.defaultValue : ''
    await nextTick()
    if (entry.kind === 'prompt') {
      inputRef.value?.focus()
      inputRef.value?.select()
    } else if (entry.tone === 'danger') {
      cancelBtnRef.value?.focus()
    } else {
      confirmBtnRef.value?.focus()
    }
  },
  { flush: 'post' },
)
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div
        v-if="activeDialog"
        class="dialog-mask"
        @click.self="handleCancel"
      >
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
              aria-label="关闭"
              @click="handleCancel"
            >
              <X :size="16" />
            </button>
          </div>

          <p v-if="activeDialog.kind === 'confirm' && activeDialog.detail" class="dialog-detail">
            {{ activeDialog.detail }}
          </p>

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
            <p v-if="validationError" class="dialog-error" role="alert">{{ validationError }}</p>
            <p v-else-if="activeDialog.hint" class="dialog-hint">{{ activeDialog.hint }}</p>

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

.dialog-panel.tone-danger {
  border-color: color-mix(in srgb, var(--accent-danger) 35%, var(--border-subtle));
}

.dialog-panel.tone-warning {
  border-color: color-mix(in srgb, var(--accent-warning) 40%, var(--border-subtle));
}

.dialog-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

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

.dialog-icon.tone-danger {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

.dialog-icon.tone-warning {
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
}

.dialog-head-text {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 4px;
  padding-top: 1px;
}

.dialog-title {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  line-height: 1.35;
  color: var(--text-primary);
}

.dialog-message {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--text-secondary);
  word-break: break-word;
}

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

.dialog-close:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.dialog-form {
  display: grid;
  gap: 8px;
}

.dialog-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
}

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

.dialog-input:focus {
  border-color: var(--accent-primary);
  box-shadow: 0 0 0 3px var(--accent-soft);
}

.dialog-hint {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

.dialog-error {
  margin: 0;
  font-size: 12px;
  color: var(--accent-danger);
}

.dialog-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 6px;
}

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

.btn-cancel:active,
.btn-confirm:active {
  transform: scale(0.98);
}

.btn-cancel {
  border: 1px solid var(--border-strong);
  background: var(--bg-canvas);
  color: var(--text-primary);
}

.btn-cancel:hover {
  background: var(--bg-elevated);
}

.btn-confirm {
  border: 1px solid transparent;
  background: var(--accent-primary);
  color: #ffffff;
}

.btn-confirm.tone-danger {
  background: var(--accent-danger);
  color: #ffffff;
}

.btn-confirm.tone-warning {
  background: var(--btn-warning-bg);
  color: var(--btn-warning-text);
}

.btn-confirm:hover {
  filter: brightness(1.06);
}

.btn-cancel:focus-visible,
.btn-confirm:focus-visible,
.dialog-close:focus-visible {
  outline: 2px solid var(--accent-primary);
  outline-offset: 2px;
}
</style>
