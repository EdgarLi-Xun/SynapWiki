<script setup lang="ts">
import { Languages } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../../stores/auth'
import { useLocaleStore } from '../../stores/locale'
import type { AppLocale } from '../../i18n'

const props = withDefaults(defineProps<{
  variant?: 'icon' | 'segmented' | 'menu'
}>(), {
  variant: 'icon',
})

const emit = defineEmits<{
  changed: [locale: AppLocale]
}>()

const { t } = useI18n()
const auth = useAuthStore()
const localeStore = useLocaleStore()

async function selectLocale(next: AppLocale) {
  if (localeStore.locale === next) return
  await localeStore.changeLocale(next, auth.isAuthenticated)
  emit('changed', next)
}

async function onToggle() {
  const next: AppLocale = localeStore.locale === 'zh-CN' ? 'en-US' : 'zh-CN'
  await localeStore.changeLocale(next, auth.isAuthenticated)
  emit('changed', next)
}
</script>

<template>
  <div v-if="props.variant === 'segmented'" class="locale-seg" role="group" :aria-label="t('common.lang.label')">
    <button
      type="button"
      class="seg-btn"
      :class="{ active: localeStore.locale === 'zh-CN' }"
      :aria-pressed="localeStore.locale === 'zh-CN'"
      @click="selectLocale('zh-CN')"
    >
      中
    </button>
    <button
      type="button"
      class="seg-btn"
      :class="{ active: localeStore.locale === 'en-US' }"
      :aria-pressed="localeStore.locale === 'en-US'"
      @click="selectLocale('en-US')"
    >
      EN
    </button>
  </div>

  <button
    v-else-if="props.variant === 'menu'"
    type="button"
    class="locale-menu-btn"
    :title="t('common.lang.toggleTitle')"
    @click="onToggle"
  >
    <Languages :size="15" />
    <span>{{ t('common.lang.label') }}</span>
    <span class="locale-menu-val">{{ localeStore.locale === 'zh-CN' ? '中文 / EN' : 'EN / 中文' }}</span>
  </button>

  <button
    v-else
    type="button"
    class="locale-btn"
    :title="t('common.lang.toggleTitle')"
    :aria-label="t('common.lang.toggleTitle')"
    @click="onToggle"
  >
    <Languages :size="14" />
    <span class="locale-code">{{ localeStore.locale === 'zh-CN' ? '中' : 'EN' }}</span>
  </button>
</template>

<style scoped>
.locale-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  height: 28px;
  padding: 0 7px;
  border-radius: var(--radius-sm, 6px);
  border: 1px solid transparent;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  transition: all 0.14s ease;
}
.locale-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}
.locale-code {
  line-height: 1;
}

.locale-seg {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
}
.seg-btn {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 11.5px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 6px;
  cursor: pointer;
  line-height: 1.3;
  transition: background-color 0.14s ease, color 0.14s ease;
}
.seg-btn:hover {
  color: var(--text-primary);
}
.seg-btn.active {
  background: var(--bg-surface);
  color: var(--accent-primary);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.14);
}

.locale-menu-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  border: 0;
  background: transparent;
  color: var(--text-primary);
  text-align: left;
  padding: 8px 10px;
  border-radius: var(--radius-sm, 6px);
  font-size: 13px;
  cursor: pointer;
}
.locale-menu-btn:hover {
  background: var(--bg-elevated);
}
.locale-menu-val {
  margin-left: auto;
  font-size: 11px;
  color: var(--text-muted);
  font-weight: 500;
}
</style>
