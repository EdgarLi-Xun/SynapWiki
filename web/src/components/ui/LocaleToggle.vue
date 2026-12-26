<script setup lang="ts">
/**
 * 界面语言切换控件。
 * 支持图标按钮、分段按钮和菜单项三种外观；切换后同步本地语言，已登录时再写入服务端偏好。
 */
// 引入语言切换图标
import { Languages } from 'lucide-vue-next'
// 引入国际化文案钩子
import { useI18n } from 'vue-i18n'
// 引入认证状态仓库，用于判断是否需要同步服务端偏好
import { useAuthStore } from '../../stores/auth'
// 引入语言状态仓库
import { useLocaleStore } from '../../stores/locale'
// 引入受支持语言类型
import type { AppLocale } from '../../i18n'

/** 组件入参：variant 控制展示形态，默认图标按钮。 */
const props = withDefaults(defineProps<{
  /** 展示形态：icon 紧凑图标、segmented 中/EN 分段、menu 菜单行 */
  variant?: 'icon' | 'segmented' | 'menu'
}>(), {
  variant: 'icon',
})

/** 语言切换完成后向外抛出最新语言。 */
const emit = defineEmits<{
  changed: [locale: AppLocale]
}>()

// 国际化翻译函数
const { t } = useI18n()
// 认证状态仓库
const auth = useAuthStore()
// 语言状态仓库
const localeStore = useLocaleStore()

/**
 * 选择指定语言；若已是当前语言则忽略。
 * @param next 目标语言
 * @returns Promise<void>
 */
async function selectLocale(next: AppLocale) {
  // 重复选择当前语言时不发请求
  if (localeStore.locale === next) return
  // 已登录时同步服务端偏好，未登录仅改本地
  await localeStore.changeLocale(next, auth.isAuthenticated)
  // 通知父组件语言已变更
  emit('changed', next)
}

/**
 * 在中英文之间切换。
 * @returns Promise<void>
 */
async function onToggle() {
  // 计算切换后的目标语言
  const next: AppLocale = localeStore.locale === 'zh-CN' ? 'en-US' : 'zh-CN'
  await localeStore.changeLocale(next, auth.isAuthenticated)
  emit('changed', next)
}
</script>

<template>
  <!-- 分段形态：并排展示中文与英文选项 -->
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

  <!-- 菜单形态：整行按钮，右侧显示当前语言对照 -->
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

  <!-- 默认图标形态：显示当前语言简称 -->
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
/* 紧凑图标按钮 */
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

/* 中/EN 分段切换容器 */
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

/* 菜单行按钮 */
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
