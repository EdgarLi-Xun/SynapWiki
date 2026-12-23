<script setup lang="ts">
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '../../lib/utils'

const buttonVariants = cva(
  'inline-flex items-center justify-center rounded-lg px-3 py-2 text-sm transition-colors disabled:opacity-50',
  {
    variants: {
      variant: {
        default: 'bg-accent text-white',
        outline: 'border border-border-subtle bg-surface text-text-primary',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
)

type ButtonVariants = VariantProps<typeof buttonVariants>

withDefaults(defineProps<{ variant?: ButtonVariants['variant'] }>(), {
  variant: 'default',
})
</script>

<template>
  <button :class="cn(buttonVariants({ variant }))">
    <slot />
  </button>
</template>
