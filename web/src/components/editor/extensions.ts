/**
 * Tiptap 富文本编辑器自定义块级扩展模块。
 * 提供提示框（Callout）与可折叠详情块（DetailsBlock）节点，并注册对应命令与 Markdown 序列化规则。
 */
import { Node, mergeAttributes } from '@tiptap/core'
import { tr } from '../../i18n'

/** 提示框语义类型：note（提示）、tip（技巧）、warning（警告）、danger（危险）。 */
export type CalloutKind = 'note' | 'tip' | 'warning' | 'danger'

// 扩展 Tiptap 核心命令类型声明，使编辑器链式调用具备自定义命令的类型提示
declare module '@tiptap/core' {
  /** Tiptap 编辑器命令集合扩展声明。 */
  interface Commands<ReturnType> {
    /** 提示框节点相关命令。 */
    callout: {
      /** 在当前光标位置插入指定类型的提示框节点。 */
      setCallout: (kind: CalloutKind) => ReturnType
    }
    /** 可折叠详情块节点相关命令。 */
    detailsBlock: {
      /** 在当前光标位置插入带默认标题的可折叠详情块节点。 */
      setDetails: () => ReturnType
    }
  }
}

/** Tiptap 提示框块级节点定义，对应 HTML `<aside data-callout="...">` 与 Markdown `> [!KIND]` 语法。 */
export const Callout = Node.create({
  // 节点唯一标识名称
  name: 'callout',
  // 归属于块级节点组
  group: 'block',
  // 允许包含一个或多个任意块级子节点
  content: 'block+',
  // 标记为边界定义节点，粘贴或删除操作时保留提示框外层结构
  defining: true,
  /** 定义节点属性及其默认值。 */
  addAttributes() {
    return {
      // 提示框语义类型属性，默认设为 'note'
      kind: { default: 'note' },
    }
  },
  /** 定义从 HTML 解析为该节点的匹配规则。 */
  parseHTML() {
    // 匹配带 data-callout 属性的 aside 标签
    return [{ tag: 'aside[data-callout]' }]
  },
  /** 将节点渲染为对应的 HTML 结构描述数组。 */
  renderHTML({ HTMLAttributes }) {
    // 合并节点属性并写入 data-callout 与语义化样式类名，0 为子节点内容占位符
    return ['aside', mergeAttributes(HTMLAttributes, { 'data-callout': HTMLAttributes.kind, class: `callout callout-${HTMLAttributes.kind}` }), 0]
  },
  /** 注册该节点提供的编辑器命令。 */
  addCommands() {
    return {
      // 插入指定类型的提示框并预置一个空段落供用户输入
      setCallout:
        (kind: CalloutKind) =>
        ({ commands }) =>
          commands.insertContent({
            // 使用当前节点名称作为插入类型
            type: this.name,
            // 写入用户选择的提示框类型
            attrs: { kind },
            // 默认填充一个空段落子节点
            content: [{ type: 'paragraph' }],
          }),
    }
  },
  /** 注册节点存储信息，包含 Markdown 导出时的序列化实现。 */
  addStorage() {
    return {
      // Markdown 序列化配置对象
      markdown: {
        /** 将提示框节点序列化为 GitHub 风格引用告警块语法。 */
        serialize(state: { write: (value: string) => void; renderContent: (node: unknown) => void; closeBlock: (node: unknown) => void }, node: { attrs: { kind: string } }) {
          // 写入大写类型的告警块起始头标记
          state.write(`> [!${String(node.attrs.kind).toUpperCase()}]\n> `)
          // 递归序列化提示框内部的所有子节点内容
          state.renderContent(node)
          // 结束当前块级元素输出并补齐块间距
          state.closeBlock(node)
        },
      },
    }
  },
})

/** Tiptap 可折叠详情块级节点定义，对应 HTML `<details>` 与 `<summary>` 结构。 */
export const DetailsBlock = Node.create({
  // 节点唯一标识名称
  name: 'detailsBlock',
  // 归属于块级节点组
  group: 'block',
  // 允许包含一个或多个任意块级子节点
  content: 'block+',
  // 标记为边界定义节点，保护折叠块结构不被意外合并破坏
  defining: true,
  /** 定义节点属性及其默认值。 */
  addAttributes() {
    return {
      // 折叠块摘要标题，默认取当前语言环境下的国际化文案
      summary: { default: tr('workspace.editor.detailsSummary') },
    }
  },
  /** 定义从 HTML 解析为该节点的匹配规则。 */
  parseHTML() {
    // 匹配原生 details 标签
    return [{ tag: 'details' }]
  },
  /** 将节点渲染为默认展开的 `<details>` 结构描述数组。 */
  renderHTML({ HTMLAttributes }) {
    // 渲染 details 外壳、summary 标题栏以及承载子节点的 .details-body 容器（0 为内容占位符）
    return ['details', mergeAttributes(HTMLAttributes, { open: 'open' }), ['summary', {}, HTMLAttributes.summary], ['div', { class: 'details-body' }, 0]]
  },
  /** 注册该节点提供的编辑器命令。 */
  addCommands() {
    return {
      // 插入一个使用默认国际化标题且内含空段落的折叠块
      setDetails:
        () =>
        ({ commands }) =>
          commands.insertContent({
            // 使用当前节点名称作为插入类型
            type: this.name,
            // 动态读取当前语言环境的默认摘要标题
            attrs: { summary: tr('workspace.editor.detailsSummary') },
            // 默认填充一个空段落子节点
            content: [{ type: 'paragraph' }],
          }),
    }
  },
  /** 注册节点存储信息，包含 Markdown 导出时的序列化实现。 */
  addStorage() {
    return {
      // Markdown 序列化配置对象
      markdown: {
        /** 将折叠块节点序列化为内嵌 HTML 的 `<details>` 语法。 */
        serialize(state: { write: (value: string) => void; renderContent: (node: unknown) => void; closeBlock: (node: unknown) => void }, node: { attrs: { summary: string } }) {
          // 写入 details 开始标签与 summary 标题并留出空行以兼容 Markdown 子块
          state.write(`<details>\n<summary>${node.attrs.summary}</summary>\n\n`)
          // 递归序列化折叠块内部的所有子节点内容
          state.renderContent(node)
          // 写入 details 闭合标签
          state.write('\n</details>')
          // 结束当前块级元素输出并补齐块间距
          state.closeBlock(node)
        },
      },
    }
  },
})
