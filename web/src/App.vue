<script setup lang="ts">
/**
 * 根组件：初始化全局主题与多语言状态，并挂载路由视图及全局弹窗宿主。
 */
import { RouterView } from 'vue-router'
import { useThemeStore } from './stores/theme'
import { useLocaleStore } from './stores/locale'
import GlobalDialogHost from './components/ui/GlobalDialogHost.vue'

// 提前初始化主题 Store，确保应用启动时立即将主题模式、预设与自定义 CSS 应用到根节点
useThemeStore()
// 提前初始化语言 Store，确保应用启动时同步本地语言偏好与 i18n 实例
useLocaleStore()
</script>

<template>
  <!-- 路由视图出口，根据当前匹配路由渲染对应页面组件 -->
  <RouterView />
  <!-- 全局对话框宿主，统一承载确认框、输入提示等模态弹窗 -->
  <GlobalDialogHost />
</template>
