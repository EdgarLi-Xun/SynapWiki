/**
 * CodeMirror 6 轻量零依赖 Vim 键位扩展模块。
 * 实现 Normal / Insert 双模式状态管理、常用光标移动、行编辑、撤销与 `:w` 保存指令。
 */
import { Prec, StateEffect, StateField, type Extension } from '@codemirror/state'
import { EditorView, keymap } from '@codemirror/view'
import { undo } from '@codemirror/commands'

/** 编辑器 Vim 工作模式：normal（命令模式）或 insert（插入模式）。 */
export type VimMode = 'normal' | 'insert'

/** 用于在事务中更新当前 Vim 模式的 CodeMirror 状态效果。 */
const setVimMode = StateEffect.define<VimMode>()

/** 维护编辑器当前 Vim 模式的 CodeMirror 状态字段，初始为 normal 模式。 */
const vimModeField = StateField.define<VimMode>({
  /** 初始创建编辑器状态时默认进入 normal 模式。 */
  create: () => 'normal',
  /** 遍历事务附带的状态效果，命中 setVimMode 时切换为目标模式。 */
  update(value, tr) {
    // 检查当前事务中的所有 StateEffect
    for (const e of tr.effects) {
      // 若为模式切换效果，则返回携带的新模式值
      if (e.is(setVimMode)) return e.value
    }
    // 未触发模式切换时保持原有模式
    return value
  },
})

/**
 * 按行偏移或列偏移移动主选区光标并滚入视口。
 * @param view CodeMirror 编辑器视图实例
 * @param deltaLine 纵向移动行数（非 0 时优先按行移动）
 * @param deltaCh 横向移动字符数（行内自动钳制到行首/行尾）
 * @returns 始终返回 true 表示已消费按键事件
 */
function moveCursor(view: EditorView, deltaLine: number, deltaCh: number) {
  // 读取主选区当前光标偏移量
  const head = view.state.selection.main.head
  // 获取光标所在的文档行对象
  const line = view.state.doc.lineAt(head)
  // 默认目标位置保持不变
  let nextPos = head
  // 若指定了纵向行偏移，则执行跨行移动并尽量保持原列位置
  if (deltaLine !== 0) {
    // 计算目标行号并钳制在 [1, 总行数] 范围内
    const targetNo = Math.min(Math.max(1, line.number + deltaLine), view.state.doc.lines)
    // 读取目标行对象
    const target = view.state.doc.line(targetNo)
    // 取当前列偏移与目标行长度的较小值，避免超出目标行末尾
    const col = Math.min(head - line.from, target.length)
    // 计算跨行后的绝对字符偏移
    nextPos = target.from + col
  } else {
    // 横向移动时将目标位置钳制在当前行首与行尾之间
    nextPos = Math.min(Math.max(line.from, head + deltaCh), line.to)
  }
  // 派发选区更新事务并将新光标滚入可视区域
  view.dispatch({ selection: { anchor: nextPos }, scrollIntoView: true })
  // 返回 true 通知事件处理链已处理
  return true
}

/**
 * 切换编辑器至 insert 模式并按指定偏移定位插入光标。
 * @param view CodeMirror 编辑器视图实例
 * @param onModeChange 模式变化回调（可选）
 * @param offset 光标偏移：999 跳行尾、-999 跳行首、其余按当前位置相对偏移
 * @returns 始终返回 true 表示已消费按键事件
 */
function enterInsert(view: EditorView, onModeChange?: (m: VimMode) => void, offset = 0) {
  // 读取主选区当前光标偏移量
  const head = view.state.selection.main.head
  // 获取光标所在的文档行对象
  const line = view.state.doc.lineAt(head)
  // 根据特殊哨兵值或相对偏移计算行内合法的插入位置
  const pos = offset === 999 ? line.to : offset === -999 ? line.from : Math.min(line.to, Math.max(line.from, head + offset))
  // 派发事务同步更新光标位置并将模式状态切为 insert
  view.dispatch({ selection: { anchor: pos }, effects: setVimMode.of('insert') })
  // 若外部传入了模式监听回调则通知切换为 insert
  onModeChange?.('insert')
  // 返回 true 表示事件已消费
  return true
}

/**
 * 切换编辑器至 normal 模式并触发外部模式变更回调。
 * @param view CodeMirror 编辑器视图实例
 * @param onModeChange 模式变化回调（可选）
 * @returns 始终返回 true 表示已消费按键事件
 */
function enterNormal(view: EditorView, onModeChange?: (m: VimMode) => void) {
  // 派发模式切换效果将状态设为 normal
  view.dispatch({ effects: setVimMode.of('normal') })
  // 若外部传入了模式监听回调则通知切换为 normal
  onModeChange?.('normal')
  // 返回 true 表示事件已消费
  return true
}

/**
 * 轻量零依赖 Vim 键位扩展（支持 Normal / Insert 模式、hjkl、0/$、w/b、i/a/I/A/o/O、x、u、Esc 与 :w 保存）。
 * @param onSave 执行 `:w` 保存指令时触发的回调
 * @param onModeChange Vim 模式切换时的通知回调（可选）
 * @returns 可直接挂载到 CodeMirror 的扩展集合
 */
export function createVimKeymap(onSave: () => void, onModeChange?: (m: VimMode) => void): Extension {
  // 多键组合状态标记：等待 gg 的第二个 g
  let pendingG = false
  // 多键组合状态标记：等待 dd 的第二个 d
  let pendingD = false
  // 多键组合状态标记：等待冒号命令（如 :w）
  let pendingColon = false

  // 注册 Normal/Insert 模式键盘事件处理器
  const normalHandler = EditorView.domEventHandlers({
    /** 拦截 keydown 事件，按当前 Vim 模式分派按键命令。 */
    keydown(event, view) {
      // 从编辑器状态读取当前 Vim 模式，若字段缺失则保守回退为 insert
      const mode = view.state.field(vimModeField, false) ?? 'insert'
      // Insert 模式下仅监听 Escape 返回 Normal，其余输入交由编辑器默认处理
      if (mode === 'insert') {
        // 按下 Escape 时阻止默认行为并切回 normal 模式
        if (event.key === 'Escape') {
          event.preventDefault()
          return enterNormal(view, onModeChange)
        }
        // 非 Escape 按键放行正常文本输入与编辑快捷键
        return false
      }
      // 携带 Ctrl / Meta / Alt 组合键时放行给系统或编辑器级快捷键
      if (event.ctrlKey || event.metaKey || event.altKey) {
        return false
      }
      // 读取当前按键名称
      const key = event.key
      // 单独按下的修饰键直接放行，避免误吞状态切换
      if (key === 'Shift' || key === 'Control' || key === 'Meta' || key === 'Alt') {
        return false
      }
      // 处于冒号命令等待态时解析后续命令键
      if (pendingColon) {
        // 识别 :w 保存命令并清空等待标记
        if (key === 'w') {
          event.preventDefault()
          pendingColon = false
          onSave()
          return true
        }
        // 按 Escape 或 Enter 取消/结束冒号命令等待态
        if (key === 'Escape' || key === 'Enter') {
          pendingColon = false
          event.preventDefault()
          return true
        }
        // 其余按键在命令态下暂不触发正文操作
        return true
      }
      // 处于 d 命令等待态时判断是否组成 dd 删行指令
      if (pendingD) {
        // 无论后续按键为何均先消费并重置等待标记
        pendingD = false
        // 按下第二个 d 时删除当前光标所在整行（非末行连同换行符一并删除）
        if (key === 'd') {
          event.preventDefault()
          // 定位当前光标所在行
          const line = view.state.doc.lineAt(view.state.selection.main.head)
          // 删除起点为行首
          const from = line.from
          // 非最后一行时多删 1 个换行符以移除空行
          const to = line.number < view.state.doc.lines ? line.to + 1 : line.to
          // 派发删除变更事务
          view.dispatch({ changes: { from, to, insert: '' } })
          return true
        }
        // 非 d 的后续键直接吞掉，不执行误操作
        return true
      }
      // 处于 g 命令等待态时判断是否组成 gg 跳文首指令
      if (pendingG) {
        // 无论后续按键为何均先消费并重置等待标记
        pendingG = false
        // 按下第二个 g 时将光标跳转到文档开头并滚入视口
        if (key === 'g') {
          event.preventDefault()
          view.dispatch({ selection: { anchor: 0 }, scrollIntoView: true })
          return true
        }
        // 非 g 的后续键直接吞掉
        return true
      }
      // Normal 模式下默认阻止浏览器或编辑器把按键当作普通字符输入
      event.preventDefault()
      // 按键指令分发表
      switch (key) {
        // 向左移动一个字符
        case 'h':
        case 'ArrowLeft':
          return moveCursor(view, 0, -1)
        // 向右移动一个字符
        case 'l':
        case 'ArrowRight':
          return moveCursor(view, 0, 1)
        // 向下移动一行
        case 'j':
        case 'ArrowDown':
          return moveCursor(view, 1, 0)
        // 向上移动一行
        case 'k':
        case 'ArrowUp':
          return moveCursor(view, -1, 0)
        // 跳转到当前行首
        case '0':
          return moveCursor(view, 0, -99999)
        // 跳转到当前行尾
        case '$':
          return moveCursor(view, 0, 99999)
        // 跳转到文档末尾并滚入视口
        case 'G':
          view.dispatch({ selection: { anchor: view.state.doc.length }, scrollIntoView: true })
          return true
        // 进入 gg 等待态
        case 'g':
          pendingG = true
          return true
        // 进入 dd 等待态
        case 'd':
          pendingD = true
          return true
        // 进入冒号命令等待态
        case ':':
          pendingColon = true
          return true
        // 跳转到下一个词的词首
        case 'w': {
          // 序列化全文文本以便正则扫描词边界
          const docText = view.state.doc.toString()
          // 读取当前光标偏移量
          const head = view.state.selection.main.head
          // 匹配从光标开始的当前非空白段及其后的空白段
          const m = docText.slice(head).match(/^\S*\s+/)
          // 找到则落到空白段后的下一词开头，否则跳转到文档末尾
          const next = m ? Math.min(docText.length, head + m[0].length) : docText.length
          // 更新光标选区并滚入视口
          view.dispatch({ selection: { anchor: next }, scrollIntoView: true })
          return true
        }
        // 跳转到上一个词的词首
        case 'b': {
          // 截取光标之前的全部文本
          const docText = view.state.doc.toString().slice(0, view.state.selection.main.head)
          // 去除末尾连续空白字符
          const trimmed = docText.replace(/\s+$/, '')
          // 查找末尾连续非空白词段的起始下标
          const idx = trimmed.search(/\S+$/)
          // 找到则移到该词开头，否则回退至文档开头
          view.dispatch({ selection: { anchor: idx >= 0 ? idx : 0 }, scrollIntoView: true })
          return true
        }
        // 在当前光标位置进入 insert 模式
        case 'i':
          return enterInsert(view, onModeChange, 0)
        // 在当前光标后一格进入 insert 模式
        case 'a':
          return enterInsert(view, onModeChange, 1)
        // 跳到当前行首并进入 insert 模式
        case 'I':
          return enterInsert(view, onModeChange, -999)
        // 跳到当前行尾并进入 insert 模式
        case 'A':
          return enterInsert(view, onModeChange, 999)
        // 在当前行下方插入新行并切入 insert 模式
        case 'o': {
          // 定位当前光标所在行
          const line = view.state.doc.lineAt(view.state.selection.main.head)
          // 在行尾插入换行符、光标移入新行并切换模式为 insert
          view.dispatch({ changes: { from: line.to, insert: '\n' }, selection: { anchor: line.to + 1 }, effects: setVimMode.of('insert') })
          // 通知外部状态切换为 insert
          onModeChange?.('insert')
          return true
        }
        // 在当前行上方插入新行并切入 insert 模式
        case 'O': {
          // 定位当前光标所在行
          const line = view.state.doc.lineAt(view.state.selection.main.head)
          // 在行首插入换行符、光标停留在新建空行并切换模式为 insert
          view.dispatch({ changes: { from: line.from, insert: '\n' }, selection: { anchor: line.from }, effects: setVimMode.of('insert') })
          // 通知外部状态切换为 insert
          onModeChange?.('insert')
          return true
        }
        // 删除光标所在位置的单个字符（不跨行删除换行符）
        case 'x': {
          // 读取当前光标偏移量
          const head = view.state.selection.main.head
          // 获取当前光标所在行对象
          const line = view.state.doc.lineAt(head)
          // 仅当光标未处在行尾时删除右侧一个字符
          if (head < line.to) {
            view.dispatch({ changes: { from: head, to: head + 1, insert: '' } })
          }
          return true
        }
        // 撤销上一步编辑操作
        case 'u':
          return undo(view)
        // 未映射的普通按键在 Normal 模式下直接忽略
        default:
          return true
      }
    },
  })

  // 在 Normal 模式下拦截输入法或粘贴以外的直接文本输入事件
  const blockInsertInput = EditorView.inputHandler.of((view) => {
    // 读取当前 Vim 模式，字段缺失时默认按 insert 放行
    const mode = view.state.field(vimModeField, false) ?? 'insert'
    // 处于 normal 模式时返回 true 以阻止文本写入
    return mode === 'normal'
  })

  // 组合状态字段、高优先级事件拦截器与 Escape 快捷键兜底返回完整扩展数组
  return [
    vimModeField,
    Prec.highest(normalHandler),
    Prec.highest(blockInsertInput),
    keymap.of([
      {
        // 兜底绑定 Escape 键以回到 normal 模式
        key: 'Escape',
        run: (v) => enterNormal(v, onModeChange),
      },
    ]),
  ]
}
