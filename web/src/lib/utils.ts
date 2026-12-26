/**
 * 通用前端工具函数模块。
 * 提供基于 clsx 与 tailwind-merge 的样式类名拼接与冲突去重辅助函数。
 */
import { type ClassValue, clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

/**
 * 合并多个条件类名并智能解决 Tailwind CSS 类名冲突。
 * @param inputs 任意数量的类名字符串、数组或条件映射对象
 */
export function cn(...inputs: ClassValue[]) {
  // 先用 clsx 展开条件类名，再经 twMerge 合并覆盖冲突的原子类
  return twMerge(clsx(inputs))
}
