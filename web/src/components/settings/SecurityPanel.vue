<!--
  组件职责：安全策略与待复核文档治理面板组件。
  提供各空间的敏感扫描开关、云端脱敏开关、自定义域名及品牌外观配置，并列出待复核/过期文档供快速跳转与确认复核。
-->
<script setup lang="ts">
// 引入 Vue 组合式 API：计算属性、挂载生命周期与响应式引用
import { computed, onMounted, ref } from 'vue'
// 引入路由实例钩子（用于点击文档标题跳转至编辑器）
import { useRouter } from 'vue-router'
// 引入国际化钩子
import { useI18n } from 'vue-i18n'
// 引入复核完成、刷新与安全盾牌图标
import { CheckCircle2, RefreshCw, ShieldCheck } from 'lucide-vue-next'
// 引入统一 HTTP 请求方法与业务异常类型
import { api, ApiClientError } from '../../lib/api'
// 引入国际化日期格式化工具
import { formatDate } from '../../i18n'
// 引入空间状态仓库与空间项类型
import { useSpaceStore, type SpaceItem } from '../../stores/space'

/**
 * 待复核或已过期文档条目数据结构。
 */
type StaleDocItem = {
  /** 文档唯一标识 */
  id: string
  /** 文档所属空间 ID */
  space_id: string
  /** 文档所属空间名称 */
  space_name: string
  /** 文档标题 */
  title: string
  /** 文档当前状态 */
  status: string
  /** 配置的复核周期天数，未配置则为 null */
  review_cycle_days: number | null
  /** 最近一次人工确认复核时间字符串，未复核则为 null */
  last_verified_at: string | null
  /** 下次计划复核时间字符串，未设置则为 null */
  next_review_at: string | null
  /** 敏感信息扫描状态标识 */
  secret_scan_state: string
}

// 获取国际化文案翻译函数
const { t } = useI18n()
// 获取空间状态仓库实例
const spaces = useSpaceStore()
// 获取前端路由实例
const router = useRouter()
// 待复核文档列表
const staleDocs = ref<StaleDocItem[]>([])
// 列表加载状态标识
const loading = ref(false)
// 当前面板的错误提示文案
const err = ref('')
// 当前面板的成功提示文案
const notice = ref('')

// 合并个人空间与团队空间列表，供安全策略卡片渲染
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

/**
 * 读取指定空间的布尔型安全策略配置，缺省时默认为 true。
 * @param sp 空间对象
 * @param key 策略配置键名（敏感扫描或云端脱敏开关）
 * @returns 当前开关布尔值
 */
function readPolicy(sp: SpaceItem, key: 'secret_scan_enabled' | 'cloud_redaction_enabled'): boolean {
  // 兼容扩展读取空间对象上的 settings 字典
  const settings = (sp as SpaceItem & { settings?: Record<string, unknown> }).settings
  // 配置对象缺失或对应字段不是布尔类型时默认返回开启
  if (!settings || typeof settings[key] !== 'boolean') return true
  // 返回实际的布尔策略值
  return settings[key] as boolean
}

/**
 * 读取指定空间的字符串型外观或域名配置，缺省时返回空字符串。
 * @param sp 空间对象
 * @param key 配置键名（自定义域名、品牌主色或品牌 Logo）
 * @returns 当前字符串配置值
 */
function readStrSetting(sp: SpaceItem, key: 'custom_domain' | 'brand_accent' | 'brand_logo'): string {
  // 兼容扩展读取空间对象上的 settings 字典
  const settings = (sp as SpaceItem & { settings?: Record<string, unknown> }).settings
  // 仅当字段为字符串类型时返回其值，否则返回空串
  return settings && typeof settings[key] === 'string' ? (settings[key] as string) : ''
}

/**
 * 保存指定空间的字符串型外观或域名配置，并刷新空间状态。
 * @param sp 空间对象
 * @param key 配置键名（自定义域名、品牌主色或品牌 Logo）
 * @param value 输入框最新值
 */
async function saveStrSetting(sp: SpaceItem, key: 'custom_domain' | 'brand_accent' | 'brand_logo', value: string) {
  // 清空旧的错误与成功提示
  err.value = ''
  notice.value = ''
  // 浅拷贝已有 settings 对象避免覆盖其他配置项
  const currentSettings = { ...(((sp as SpaceItem & { settings?: Record<string, unknown> }).settings) || {}) }
  // 写入裁剪首尾空白后的新配置值
  currentSettings[key] = value.trim()
  try {
    // 调用空间更新接口持久化 settings
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ settings: currentSettings }),
    })
    // 获取当前配置项对应的国际化显示名称
    const label = t(`settings.security.settingLabels.${key}`)
    // 展示包含空间名与字段名的保存成功提示
    notice.value = t('settings.security.notices.savedSetting', { space: sp.name, label })
    // 重新加载空间仓库以同步最新配置
    await spaces.load()
  } catch (e) {
    // 捕获异常并展示保存失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.security.notices.saveFailed')
  }
}

/**
 * 并行刷新全部空间列表及待复核文档清单。
 */
async function load() {
  // 开启加载态标识
  loading.value = true
  // 清空旧的错误提示
  err.value = ''
  try {
    // 并行请求空间列表与待复核文档接口
    const [, stale] = await Promise.all([
      spaces.load(),
      api<StaleDocItem[]>('/api/v1/documents/stale'),
    ])
    // 更新待复核文档列表
    staleDocs.value = stale
  } catch (e) {
    // 捕获异常并展示加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.security.notices.loadFailed')
  } finally {
    // 无论成功或失败均结束加载态
    loading.value = false
  }
}

/**
 * 切换指定空间的布尔型安全策略开关并持久化。
 * @param sp 空间对象
 * @param key 策略配置键名（敏感扫描或云端脱敏开关）
 */
async function togglePolicy(sp: SpaceItem, key: 'secret_scan_enabled' | 'cloud_redaction_enabled') {
  // 清空旧的错误与成功提示
  err.value = ''
  notice.value = ''
  // 浅拷贝已有 settings 对象避免覆盖其他配置项
  const currentSettings = { ...(((sp as SpaceItem & { settings?: Record<string, unknown> }).settings) || {}) }
  // 计算目标策略取反后的新布尔值
  const nextVal = !readPolicy(sp, key)
  // 更新目标策略字段
  currentSettings[key] = nextVal
  try {
    // 调用空间更新接口保存最新安全策略
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ settings: currentSettings }),
    })
    // 展示策略更新成功提示
    notice.value = t('settings.security.notices.policyUpdated', { space: sp.name })
    // 刷新空间仓库以保持界面状态一致
    await spaces.load()
  } catch (e) {
    // 捕获异常并展示策略更新失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.security.notices.policyUpdateFailed')
  }
}

/**
 * 标记指定文档已完成复核，成功后刷新面板数据。
 * @param docId 待复核文档 ID
 */
async function verifyDoc(docId: string) {
  // 清空旧的错误提示
  err.value = ''
  try {
    // 调用文档复核接口提交确认操作
    await api(`/api/v1/documents/${docId}/verify`, { method: 'POST', body: JSON.stringify({}) })
    // 展示复核成功提示
    notice.value = t('settings.security.notices.verified')
    // 重新加载空间与待复核文档列表
    await load()
  } catch (e) {
    // 捕获异常并展示复核失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.security.notices.verifyFailed')
  }
}

/**
 * 跳转至知识库主视图并打开指定文档。
 * @param docId 目标文档 ID
 */
function openDoc(docId: string) {
  // 通过路由查询参数传递 doc 标识定位文档
  void router.push({ path: '/app', query: { doc: docId } })
}

// 组件挂载完成后立即加载空间策略与待复核文档
onMounted(() => void load())
</script>

<template>
  <!-- 安全与复核面板根容器 -->
  <div class="panel">
    <!-- 顶部标题栏与手动刷新按钮 -->
    <div class="head-row">
      <!-- 面板标题与副标题 -->
      <div>
        <h1>{{ t('settings.security.title') }}</h1>
        <p class="muted">{{ t('settings.security.subtitle') }}</p>
      </div>
      <!-- 手动重新加载策略与待复核文档按钮 -->
      <button type="button" class="ghost" @click="load">
        <RefreshCw :size="14" />
        {{ t('common.actions.refresh') }}
      </button>
    </div>

    <!-- 错误态提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 操作成功提示横幅 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 空间级安全策略与品牌外观配置卡片 -->
    <section class="card">
      <!-- 卡片标题行 -->
      <div class="card-title"><ShieldCheck :size="16" /><strong>{{ t('settings.security.policyCardTitle') }}</strong></div>
      <!-- 无空间时的空态提示 -->
      <p v-if="!allSpaces.length" class="muted">{{ t('settings.security.emptySpaces') }}</p>
      <!-- 各空间策略配置行 -->
      <div v-for="sp in allSpaces" :key="sp.id" class="space-row">
        <!-- 空间名称与类型徽章 -->
        <div>
          <strong>{{ sp.name }}</strong>
          <span class="pill">{{ sp.space_type === 'personal' ? t('settings.spaceTypes.personal') : t('settings.spaceTypes.team') }}</span>
        </div>
        <!-- 安全开关与域名/品牌配置控件组 -->
        <div class="toggles">
          <label class="chk">
            <input type="checkbox" :checked="readPolicy(sp, 'secret_scan_enabled')" @change="togglePolicy(sp, 'secret_scan_enabled')" />
            {{ t('settings.security.secretScanLabel') }}
          </label>
          <label class="chk">
            <input type="checkbox" :checked="readPolicy(sp, 'cloud_redaction_enabled')" @change="togglePolicy(sp, 'cloud_redaction_enabled')" />
            {{ t('settings.security.cloudRedactionLabel') }}
          </label>
          <input
            class="sm-input"
            :value="readStrSetting(sp, 'custom_domain')"
            :placeholder="t('settings.security.customDomainPlaceholder')"
            @blur="saveStrSetting(sp, 'custom_domain', ($event.target as HTMLInputElement).value)"
          />
          <input
            class="sm-input"
            :value="readStrSetting(sp, 'brand_logo')"
            :placeholder="t('settings.security.brandLogoPlaceholder')"
            @blur="saveStrSetting(sp, 'brand_logo', ($event.target as HTMLInputElement).value)"
          />
          <input
            class="sm-input color-in"
            type="color"
            :value="readStrSetting(sp, 'brand_accent') || '#3B82F6'"
            :title="t('settings.security.brandAccentTitle')"
            @change="saveStrSetting(sp, 'brand_accent', ($event.target as HTMLInputElement).value)"
          />
        </div>
      </div>
    </section>

    <!-- 待复核文档治理清单卡片 -->
    <section class="card">
      <strong>{{ t('settings.security.staleCardTitle') }}</strong>
      <!-- 待复核文档区域：依次处理加载态、空态与列表态 -->
      <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
      <p v-else-if="!staleDocs.length" class="muted">{{ t('settings.security.emptyStale') }}</p>
      <div v-else class="stale-list">
        <!-- 单条待复核文档行 -->
        <div v-for="item in staleDocs" :key="item.id" class="stale-row">
          <!-- 文档标题跳转按钮与元信息 -->
          <div class="stale-info">
            <button type="button" class="link-btn" @click="openDoc(item.id)">{{ item.title }}</button>
            <span class="meta">
              {{ item.space_name }} · {{ t('settings.security.docStatus', { status: item.status }) }}
              <template v-if="item.next_review_at"> · {{ t('settings.security.nextReview', { date: formatDate(item.next_review_at) }) }}</template>
            </span>
          </div>
          <!-- 标记已完成复核按钮 -->
          <button type="button" class="ghost" @click="verifyDoc(item.id)">
            <CheckCircle2 :size="14" />
            {{ t('settings.security.verifyBtn') }}
          </button>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* 面板主容器：纵向网格布局并统一卡片间距 */
.panel { display: grid; gap: 16px; }
/* 页头、空间策略行与待复核文档行共用两端对齐弹性布局 */
.head-row, .space-row, .stale-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
/* 主标题间距与字号 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 辅助说明文字样式 */
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
/* 通用卡片容器样式 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
/* 卡片标题图标与文字水平对齐 */
.card-title { display: inline-flex; align-items: center; gap: 6px; }
/* 列表行分隔线与顶部留白 */
.space-row, .stale-row { border-top: 1px solid var(--border-subtle); padding-top: 10px; }
/* 空间开关与输入框组自动换行排布 */
.toggles { display: flex; flex-wrap: wrap; gap: 14px; font-size: 13px; }
/* 复选框标签水平居中对齐 */
.chk { display: inline-flex; align-items: center; gap: 6px; }
/* 紧凑型文本输入框样式（自定义域名与品牌 Logo） */
.sm-input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 4px 8px; font-size: 12px; width: 220px; }
/* 品牌主色取色器尺寸修正 */
.sm-input.color-in { width: 34px; height: 26px; padding: 2px; cursor: pointer; }
/* 空间类型胶囊徽章样式 */
.pill { margin-left: 6px; font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 待复核文档列表容器 */
.stale-list { display: grid; gap: 6px; }
/* 单条待复核文档左侧信息区 */
.stale-info { display: grid; gap: 2px; }
/* 文档标题链接风格按钮 */
.link-btn { border: 0; background: transparent; color: var(--accent-primary); text-align: left; padding: 0; font-weight: 600; cursor: pointer; font-size: 14px; }
/* 文档所属空间与复核时间元信息 */
.meta { font-size: 12px; color: var(--text-muted); }
/* 错误与成功提示横幅共用样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 错误提示横幅配色 */
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
/* 成功提示横幅配色 */
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 次要幽灵按钮样式 */
.ghost { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; cursor: pointer; font-size: 12px; }
</style>