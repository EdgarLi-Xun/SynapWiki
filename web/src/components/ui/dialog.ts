/**
 * 全局命令式弹窗队列与 Escape 键分层管理模块。
 * 对外提供 Promise 化的 confirmDialog / promptDialog 接口，供任意模块唤起确认框或输入框；
 * 同时维护全局 Escape 键监听器与优先级栈，确保最顶层浮层优先响应取消按键。
 */
import { onBeforeUnmount, shallowRef, watch } from 'vue'
import { tr } from '../../i18n'

/** 弹窗语义色调类型：默认、警告或危险操作。 */
export type DialogTone = 'default' | 'warning' | 'danger'

/** 弹窗头部图标类型枚举。 */
export type DialogIcon = 'info' | 'warning' | 'trash' | 'edit' | 'sliders'

/** 命令式确认弹窗（confirmDialog）的配置选项。 */
export type ConfirmDialogOptions = {
  /** 可选的弹窗标题；缺省时按 tone 自动取 i18n 默认标题。 */
  title?: string
  /** 必填的主提示消息文本。 */
  message: string
  /** 可选的补充说明详情文本。 */
  detail?: string
  /** 可选的确认按钮文案；缺省时按 tone 取默认确认/删除文案。 */
  confirmText?: string
  /** 可选的取消按钮文案；缺省取通用取消文案。 */
  cancelText?: string
  /** 可选的语义色调，默认 "default"。 */
  tone?: DialogTone
  /** 可选的图标标识；缺省按 tone 自动匹配。 */
  icon?: DialogIcon
}

/** 命令式输入弹窗（promptDialog）的配置选项。 */
export type PromptDialogOptions = {
  /** 必填的弹窗标题。 */
  title: string
  /** 可选的副提示说明文本。 */
  message?: string
  /** 可选的输入框标签文案。 */
  label?: string
  /** 可选的输入框占位符文本。 */
  placeholder?: string
  /** 可选的输入框初始默认值。 */
  defaultValue?: string
  /** 可选的输入框类型，默认 "text"。 */
  inputType?: 'text' | 'number'
  /** 数字输入时的最小值约束。 */
  min?: number
  /** 数字输入时的最大值约束。 */
  max?: number
  /** 数字输入时的步进值。 */
  step?: number
  /** 可选的输入框下方辅助提示文案。 */
  hint?: string
  /** 可选的确认按钮文案；缺省取通用确定文案。 */
  confirmText?: string
  /** 可选的取消按钮文案；缺省取通用取消文案。 */
  cancelText?: string
  /** 可选的语义色调，默认 "default"。 */
  tone?: DialogTone
  /** 可选的图标标识；缺省按 inputType 自动匹配。 */
  icon?: DialogIcon
  /** 可选的自定义输入校验函数，返回错误文案字符串或 null 表示通过。 */
  validate?: (value: string) => string | null
}

/** 内部队列中的确认弹窗条目结构（已补齐默认值并绑定 Promise resolve）。 */
type ConfirmEntry = {
  /** 单调递增的弹窗唯一序号。 */
  id: number
  /** 弹窗类型标识，固定为 "confirm"。 */
  kind: 'confirm'
  /** 解析后的弹窗标题。 */
  title: string
  /** 主提示消息。 */
  message: string
  /** 可选的补充说明详情。 */
  detail?: string
  /** 解析后的确认按钮文案。 */
  confirmText: string
  /** 解析后的取消按钮文案。 */
  cancelText: string
  /** 解析后的语义色调。 */
  tone: DialogTone
  /** 解析后的图标标识。 */
  icon: DialogIcon
  /** 用于结算 confirmDialog Promise 的回调函数（true 为确认，false 为取消）。 */
  resolve: (value: boolean) => void
}

/** 内部队列中的输入弹窗条目结构（已补齐默认值并绑定 Promise resolve）。 */
type PromptEntry = {
  /** 单调递增的弹窗唯一序号。 */
  id: number
  /** 弹窗类型标识，固定为 "prompt"。 */
  kind: 'prompt'
  /** 弹窗标题。 */
  title: string
  /** 可选的副提示说明。 */
  message?: string
  /** 可选的输入框标签文案。 */
  label?: string
  /** 可选的输入框占位符。 */
  placeholder?: string
  /** 解析后的输入框初始值（缺省空字符串）。 */
  defaultValue: string
  /** 解析后的输入类型（缺省 "text"）。 */
  inputType: 'text' | 'number'
  /** 可选的最小值约束。 */
  min?: number
  /** 可选的最大值约束。 */
  max?: number
  /** 可选的步进值。 */
  step?: number
  /** 可选的输入辅助提示。 */
  hint?: string
  /** 解析后的确认按钮文案。 */
  confirmText: string
  /** 解析后的取消按钮文案。 */
  cancelText: string
  /** 解析后的语义色调。 */
  tone: DialogTone
  /** 解析后的图标标识。 */
  icon: DialogIcon
  /** 可选的输入校验函数。 */
  validate?: (value: string) => string | null
  /** 用于结算 promptDialog Promise 的回调函数（输入字符串或取消时为 null）。 */
  resolve: (value: string | null) => void
}

/** 全局弹窗队列条目的联合类型。 */
export type DialogEntry = ConfirmEntry | PromptEntry

/** 待展示的后续弹窗 FIFO 队列。 */
const queue: DialogEntry[] = []
/** 弹窗条目的自增序列号计数器。 */
let seq = 0

/** 当前正在展示的弹窗条目；为空时表示无弹窗打开。使用 shallowRef 避免深层代理开销。 */
export const activeDialog = shallowRef<DialogEntry | null>(null)

/**
 * 将新弹窗条目加入调度：若当前无激活弹窗则立即展示，否则排入等待队列。
 * @param entry 待入队的弹窗条目
 */
function enqueue(entry: DialogEntry) {
  // 当前没有正在显示的弹窗时直接激活
  if (!activeDialog.value) {
    activeDialog.value = entry
  } else {
    // 已有弹窗正在显示时追加至 FIFO 队列尾部
    queue.push(entry)
  }
}

/** 从等待队列头部取出下一个弹窗并激活；队列为空时置为 null。 */
function advance() {
  // 弹出队列首项作为新的 activeDialog，没有则返回 null
  activeDialog.value = queue.shift() ?? null
}

/**
 * 命令式打开全局确认弹窗，返回用户是否点击确认的 Promise。
 * @param options 确认弹窗配置
 */
export function confirmDialog(options: ConfirmDialogOptions): Promise<boolean> {
  // 缺省语义色调取 default
  const tone = options.tone ?? 'default'
  // 缺省图标按色调推导：danger->trash、warning->warning、其余->info
  const icon = options.icon ?? (tone === 'danger' ? 'trash' : tone === 'warning' ? 'warning' : 'info')
  // 创建并返回由弹窗确认/取消操作结算的 Promise
  return new Promise<boolean>((resolve) => {
    enqueue({
      // 分配递增唯一 id
      id: ++seq,
      kind: 'confirm',
      // 标题缺省时依据 tone 读取对应的国际化默认文案
      title: options.title ?? (tone === 'danger' ? tr('common.dialog.confirmDangerTitle') : tone === 'warning' ? tr('common.dialog.confirmWarningTitle') : tr('common.dialog.confirmTitle')),
      message: options.message,
      detail: options.detail,
      // 确认按钮缺省时 danger 场景显示删除文案，其余显示确认文案
      confirmText: options.confirmText ?? (tone === 'danger' ? tr('common.dialog.confirmDelete') : tr('common.dialog.confirm')),
      // 取消按钮缺省读取通用取消文案
      cancelText: options.cancelText ?? tr('common.dialog.cancel'),
      tone,
      icon,
      resolve,
    })
  })
}

/**
 * 命令式打开全局输入弹窗，返回用户输入文本或取消时的 null。
 * @param options 输入弹窗配置
 */
export function promptDialog(options: PromptDialogOptions): Promise<string | null> {
  // 缺省语义色调取 default
  const tone = options.tone ?? 'default'
  // 缺省图标按输入类型推导：number->sliders、其余->edit
  const icon = options.icon ?? (options.inputType === 'number' ? 'sliders' : 'edit')
  // 创建并返回由弹窗提交/取消操作结算的 Promise
  return new Promise<string | null>((resolve) => {
    enqueue({
      // 分配递增唯一 id
      id: ++seq,
      kind: 'prompt',
      title: options.title,
      message: options.message,
      label: options.label,
      placeholder: options.placeholder,
      // 默认输入值缺省为空字符串
      defaultValue: options.defaultValue ?? '',
      // 默认输入类型为 text
      inputType: options.inputType ?? 'text',
      min: options.min,
      max: options.max,
      step: options.step,
      hint: options.hint,
      // 确认与取消按钮缺省读取国际化通用文案
      confirmText: options.confirmText ?? tr('common.dialog.ok'),
      cancelText: options.cancelText ?? tr('common.dialog.cancel'),
      tone,
      icon,
      validate: options.validate,
      resolve,
    })
  })
}

/**
 * 结算当前激活的确认弹窗并推进队列展示下一项。
 * @param accepted true 表示用户确认，false 表示用户取消或关闭
 */
export function resolveActiveConfirm(accepted: boolean) {
  // 读取当前激活弹窗并校验类型必须为 confirm
  const current = activeDialog.value
  if (!current || current.kind !== 'confirm') return
  // 先切换队列状态再执行 resolve，避免回调内立即弹出新框造成顺序错乱
  advance()
  current.resolve(accepted)
}

/**
 * 结算当前激活的输入弹窗并推进队列展示下一项。
 * @param value 用户提交的输入字符串，取消或关闭时传 null
 */
export function resolveActivePrompt(value: string | null) {
  // 读取当前激活弹窗并校验类型必须为 prompt
  const current = activeDialog.value
  if (!current || current.kind !== 'prompt') return
  // 先切换队列状态再结算 Promise
  advance()
  current.resolve(value)
}

/** 全局 Escape 键响应层注册项结构。 */
type EscapeEntry = {
  /** 注册项唯一自增序号（同优先级时后注册者先响应）。 */
  id: number
  /** 层级优先级数值，数值越大越优先捕获 Escape。 */
  priority: number
  /** 触发关闭当前浮层的回调函数。 */
  close: () => void
}

/** 当前处于打开状态的所有 Escape 响应层列表。 */
const escapeStack: EscapeEntry[] = []
/** Escape 响应层自增序号计数器。 */
let escapeSeq = 0
/** 标记全局 window keydown 监听是否已挂载。 */
let listeningEscape = false

/**
 * 全局捕获阶段 Escape 键盘事件处理函数：选出优先级最高（同级取最新注册）的层并执行关闭。
 * @param event 原生键盘事件
 */
function onGlobalEscape(event: KeyboardEvent) {
  // 忽略非 Escape 键、已被阻止默认行为或无活动层的情况
  if (event.key !== 'Escape' || event.defaultPrevented || !escapeStack.length) return
  // 从首项开始遍历查找最顶层目标
  let top = escapeStack[0]
  for (let i = 1; i < escapeStack.length; i++) {
    const candidate = escapeStack[i]
    // 优先级更高，或优先级相同但 id 更大（更晚打开）时替换为当前顶层
    if (candidate.priority > top.priority || (candidate.priority === top.priority && candidate.id > top.id)) {
      top = candidate
    }
  }
  // 阻止默认行为与事件传播，确保一次按键只关闭最顶层浮层
  event.preventDefault()
  event.stopPropagation()
  // 调用顶层注册的关闭回调
  top.close()
}

/** 按需挂载全局 Escape 捕获监听器（SSR 环境跳过）。 */
function ensureEscapeListener() {
  // 已挂载或无 window 对象时直接返回
  if (listeningEscape || typeof window === 'undefined') return
  // 在捕获阶段监听 keydown，保证先于普通冒泡处理器拦截
  window.addEventListener('keydown', onGlobalEscape, true)
  listeningEscape = true
}

/** 当所有 Escape 层均已关闭时卸载全局监听器，避免无谓事件开销。 */
function teardownEscapeListenerIfIdle() {
  // 未挂载、仍有活动层或无 window 对象时直接返回
  if (!listeningEscape || escapeStack.length || typeof window === 'undefined') return
  // 移除捕获阶段 keydown 监听并重置标志
  window.removeEventListener('keydown', onGlobalEscape, true)
  listeningEscape = false
}

/**
 * Vue 组合式函数：将某个浮层注册到全局 Escape 关闭栈，随打开状态自动入栈/出栈并在卸载时清理。
 * @param isOpen 返回浮层当前是否处于打开状态的 getter 函数
 * @param close 按下 Escape 时调用的关闭回调函数
 * @param priority 浮层优先级，默认 100（数值越大越优先）
 */
export function useEscapeLayer(isOpen: () => boolean, close: () => void, priority = 100) {
  // 记录本实例当前在栈中的注册 id，未入栈时为 null
  let activeId: number | null = null

  /** 从 Escape 栈中注销当前实例并尝试卸载空闲全局监听器。 */
  const remove = () => {
    // 未在栈中时无需处理
    if (activeId === null) return
    // 查找并删除对应条目
    const idx = escapeStack.findIndex((item) => item.id === activeId)
    if (idx >= 0) escapeStack.splice(idx, 1)
    // 清空本地 id 引用
    activeId = null
    // 若栈已空则释放全局监听
    teardownEscapeListenerIfIdle()
  }

  // 立即监听打开状态变化，同步维护栈状态
  const stop = watch(
    isOpen,
    (open) => {
      if (open) {
        // 仅在尚未入栈时分配新 id 并注册到栈中
        if (activeId === null) {
          activeId = ++escapeSeq
          escapeStack.push({ id: activeId, priority, close })
          ensureEscapeListener()
        }
      } else {
        // 浮层关闭时及时移出栈
        remove()
      }
    },
    { immediate: true },
  )

  // 组件卸载前停止侦听并确保移出 Escape 栈，防止内存泄漏
  onBeforeUnmount(() => {
    stop()
    remove()
  })
}
