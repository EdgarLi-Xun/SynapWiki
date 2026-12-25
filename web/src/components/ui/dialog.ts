import { onBeforeUnmount, shallowRef, watch } from 'vue'

export type DialogTone = 'default' | 'warning' | 'danger'
export type DialogIcon = 'info' | 'warning' | 'trash' | 'edit' | 'sliders'

export type ConfirmDialogOptions = {
  title?: string
  message: string
  detail?: string
  confirmText?: string
  cancelText?: string
  tone?: DialogTone
  icon?: DialogIcon
}

export type PromptDialogOptions = {
  title: string
  message?: string
  label?: string
  placeholder?: string
  defaultValue?: string
  inputType?: 'text' | 'number'
  min?: number
  max?: number
  step?: number
  hint?: string
  confirmText?: string
  cancelText?: string
  tone?: DialogTone
  icon?: DialogIcon
  validate?: (value: string) => string | null
}

type ConfirmEntry = {
  id: number
  kind: 'confirm'
  title: string
  message: string
  detail?: string
  confirmText: string
  cancelText: string
  tone: DialogTone
  icon: DialogIcon
  resolve: (value: boolean) => void
}

type PromptEntry = {
  id: number
  kind: 'prompt'
  title: string
  message?: string
  label?: string
  placeholder?: string
  defaultValue: string
  inputType: 'text' | 'number'
  min?: number
  max?: number
  step?: number
  hint?: string
  confirmText: string
  cancelText: string
  tone: DialogTone
  icon: DialogIcon
  validate?: (value: string) => string | null
  resolve: (value: string | null) => void
}

export type DialogEntry = ConfirmEntry | PromptEntry

const queue: DialogEntry[] = []
let seq = 0

export const activeDialog = shallowRef<DialogEntry | null>(null)

function enqueue(entry: DialogEntry) {
  if (!activeDialog.value) {
    activeDialog.value = entry
  } else {
    queue.push(entry)
  }
}

function advance() {
  activeDialog.value = queue.shift() ?? null
}

export function confirmDialog(options: ConfirmDialogOptions): Promise<boolean> {
  const tone = options.tone ?? 'default'
  const icon = options.icon ?? (tone === 'danger' ? 'trash' : tone === 'warning' ? 'warning' : 'info')
  return new Promise<boolean>((resolve) => {
    enqueue({
      id: ++seq,
      kind: 'confirm',
      title: options.title ?? (tone === 'danger' ? '确认危险操作' : tone === 'warning' ? '请确认操作' : '确认'),
      message: options.message,
      detail: options.detail,
      confirmText: options.confirmText ?? (tone === 'danger' ? '确认删除' : '确认'),
      cancelText: options.cancelText ?? '取消',
      tone,
      icon,
      resolve,
    })
  })
}

export function promptDialog(options: PromptDialogOptions): Promise<string | null> {
  const tone = options.tone ?? 'default'
  const icon = options.icon ?? (options.inputType === 'number' ? 'sliders' : 'edit')
  return new Promise<string | null>((resolve) => {
    enqueue({
      id: ++seq,
      kind: 'prompt',
      title: options.title,
      message: options.message,
      label: options.label,
      placeholder: options.placeholder,
      defaultValue: options.defaultValue ?? '',
      inputType: options.inputType ?? 'text',
      min: options.min,
      max: options.max,
      step: options.step,
      hint: options.hint,
      confirmText: options.confirmText ?? '确定',
      cancelText: options.cancelText ?? '取消',
      tone,
      icon,
      validate: options.validate,
      resolve,
    })
  })
}

export function resolveActiveConfirm(accepted: boolean) {
  const current = activeDialog.value
  if (!current || current.kind !== 'confirm') return
  advance()
  current.resolve(accepted)
}

export function resolveActivePrompt(value: string | null) {
  const current = activeDialog.value
  if (!current || current.kind !== 'prompt') return
  advance()
  current.resolve(value)
}

type EscapeEntry = {
  id: number
  priority: number
  close: () => void
}

const escapeStack: EscapeEntry[] = []
let escapeSeq = 0
let listeningEscape = false

function onGlobalEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented || !escapeStack.length) return
  let top = escapeStack[0]
  for (let i = 1; i < escapeStack.length; i++) {
    const candidate = escapeStack[i]
    if (candidate.priority > top.priority || (candidate.priority === top.priority && candidate.id > top.id)) {
      top = candidate
    }
  }
  event.preventDefault()
  event.stopPropagation()
  top.close()
}

function ensureEscapeListener() {
  if (listeningEscape || typeof window === 'undefined') return
  window.addEventListener('keydown', onGlobalEscape, true)
  listeningEscape = true
}

function teardownEscapeListenerIfIdle() {
  if (!listeningEscape || escapeStack.length || typeof window === 'undefined') return
  window.removeEventListener('keydown', onGlobalEscape, true)
  listeningEscape = false
}

export function useEscapeLayer(isOpen: () => boolean, close: () => void, priority = 100) {
  let activeId: number | null = null

  const remove = () => {
    if (activeId === null) return
    const idx = escapeStack.findIndex((item) => item.id === activeId)
    if (idx >= 0) escapeStack.splice(idx, 1)
    activeId = null
    teardownEscapeListenerIfIdle()
  }

  const stop = watch(
    isOpen,
    (open) => {
      if (open) {
        if (activeId === null) {
          activeId = ++escapeSeq
          escapeStack.push({ id: activeId, priority, close })
          ensureEscapeListener()
        }
      } else {
        remove()
      }
    },
    { immediate: true },
  )

  onBeforeUnmount(() => {
    stop()
    remove()
  })
}
