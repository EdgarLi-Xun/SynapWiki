import { Node, mergeAttributes } from '@tiptap/core'

export type CalloutKind = 'note' | 'tip' | 'warning' | 'danger'

declare module '@tiptap/core' {
  interface Commands<ReturnType> {
    callout: {
      setCallout: (kind: CalloutKind) => ReturnType
    }
    detailsBlock: {
      setDetails: () => ReturnType
    }
  }
}

export const Callout = Node.create({
  name: 'callout',
  group: 'block',
  content: 'block+',
  defining: true,
  addAttributes() {
    return {
      kind: { default: 'note' },
    }
  },
  parseHTML() {
    return [{ tag: 'aside[data-callout]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['aside', mergeAttributes(HTMLAttributes, { 'data-callout': HTMLAttributes.kind, class: `callout callout-${HTMLAttributes.kind}` }), 0]
  },
  addCommands() {
    return {
      setCallout:
        (kind: CalloutKind) =>
        ({ commands }) =>
          commands.insertContent({
            type: this.name,
            attrs: { kind },
            content: [{ type: 'paragraph' }],
          }),
    }
  },
  addStorage() {
    return {
      markdown: {
        serialize(state: { write: (value: string) => void; renderContent: (node: unknown) => void; closeBlock: (node: unknown) => void }, node: { attrs: { kind: string } }) {
          state.write(`> [!${String(node.attrs.kind).toUpperCase()}]\n> `)
          state.renderContent(node)
          state.closeBlock(node)
        },
      },
    }
  },
})

export const DetailsBlock = Node.create({
  name: 'detailsBlock',
  group: 'block',
  content: 'block+',
  defining: true,
  addAttributes() {
    return {
      summary: { default: '详情' },
    }
  },
  parseHTML() {
    return [{ tag: 'details' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['details', mergeAttributes(HTMLAttributes, { open: 'open' }), ['summary', {}, HTMLAttributes.summary], ['div', { class: 'details-body' }, 0]]
  },
  addCommands() {
    return {
      setDetails:
        () =>
        ({ commands }) =>
          commands.insertContent({
            type: this.name,
            attrs: { summary: '详情' },
            content: [{ type: 'paragraph' }],
          }),
    }
  },
  addStorage() {
    return {
      markdown: {
        serialize(state: { write: (value: string) => void; renderContent: (node: unknown) => void; closeBlock: (node: unknown) => void }, node: { attrs: { summary: string } }) {
          state.write(`<details>\n<summary>${node.attrs.summary}</summary>\n\n`)
          state.renderContent(node)
          state.write('\n</details>')
          state.closeBlock(node)
        },
      },
    }
  },
})
