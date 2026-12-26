<!-- 通用基础按钮组件：基于 class-variance-authority 管理 default / outline 两种视觉变体。 -->
<script setup lang="ts">
/**
 * 通用基础按钮组件脚本。
 * 定义按钮基础样式与外观变体映射，并通过 Props 接收外部变体配置。
 */
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '../../lib/utils'

/** 按钮样式变体定义集合，包含基础布局/禁用态及 default/outline 主题分支。 */
const buttonVariants = cva(
  'inline-flex items-center justify-center rounded-lg px-3 py-2 text-sm transition-colors disabled:opacity-50',
  {
    variants: {
      /** 按钮外观风格变体。 */
      variant: {
        /** 默认主强调色实心按钮。 */
        default: 'bg-accent text-white',
        /** 细边框浅底描边按钮。 */
        outline: 'border border-border-subtle bg-surface text-text-primary',
      },
    },
    defaultVariants: {
      /** 缺省使用 default 实心变体。 */
      variant: 'default',
    },
  },
)

/** 从 buttonVariants 推导出的变体 Props 类型。 */
type ButtonVariants = VariantProps<typeof buttonVariants>

/** 组件输入属性定义：variant 默认为 "default"。 */
withDefaults(defineProps<{
  /** 可选的按钮视觉变体（default 或 outline）。 */
  variant?: ButtonVariants['variant']
}>(), {
  variant: 'default',
})
</script>

<template>
  <!-- 原生按钮容器：应用合并后的变体类名并透传默认插槽内容 -->
  <button :class="cn(buttonVariants({ variant }))">
    <slot />
  </button>
</template>
