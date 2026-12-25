<script setup lang="ts">
import { RouterView } from 'vue-router'
import { useThemeStore } from './stores/theme'
import GlobalDialogHost from './components/ui/GlobalDialogHost.vue'

useThemeStore()
</script>

<template>
  <RouterView />
  <GlobalDialogHost />
</template>
