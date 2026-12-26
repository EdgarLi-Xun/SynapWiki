<!--
  组件职责：RSS 订阅同步设置面板组件。
  支持按空间查看 RSS/Atom 订阅列表，新增订阅源、手动触发立即拉取、启停切换以及删除订阅。
-->
<script setup lang="ts">
// 引入 Vue 组合式 API：计算属性、挂载生命周期、响应式引用与侦听器
import { computed, onMounted, ref, watch } from 'vue'
// 引入国际化钩子
import { useI18n } from 'vue-i18n'
// 引入按钮与订阅条目图标
import { Plus, RefreshCw, Rss, Trash2 } from 'lucide-vue-next'
// 引入统一 HTTP 请求方法与业务异常类型
import { api, ApiClientError } from '../../lib/api'
// 引入国际化日期时间格式化工具
import { formatDateTime } from '../../i18n'
// 引入空间状态仓库
import { useSpaceStore } from '../../stores/space'
// 引入全局确认弹窗方法
import { confirmDialog } from '../ui/dialog'

/**
 * 单条 RSS 订阅配置及其最近同步状态的数据结构。
 */
type RssSub = {
  /** 订阅唯一标识 */
  id: string
  /** 归属空间 ID */
  space_id: string
  /** 订阅显示名称 */
  name: string
  /** RSS/Atom 源地址 */
  feed_url: string
  /** 拉取内容导入目标类型：doc_draft（文档草稿）或 inbox（收件箱） */
  target_kind: 'doc_draft' | 'inbox'
  /** 定时轮询间隔（分钟） */
  poll_interval_minutes: number
  /** 是否启用自动同步 */
  enabled: boolean
  /** 最近一次轮询时间字符串，尚未执行则为 null */
  last_polled_at: string | null
  /** 最近一次轮询错误信息，正常则为 null */
  last_error: string | null
}

// 获取国际化文案翻译函数
const { t } = useI18n()
// 获取空间状态仓库实例
const spaces = useSpaceStore()
// 当前选中的目标空间 ID
const targetSpaceId = ref('')
// 当前空间下的 RSS 订阅列表
const items = ref<RssSub[]>([])
// 当前面板的错误提示文案
const err = ref('')
// 当前面板的成功提示文案
const notice = ref('')
// 新增订阅表单是否展开
const formOpen = ref(false)
// 正在手动触发拉取的订阅 ID，空闲时为空字符串
const pollingId = ref('')

// 新增表单中的订阅名称
const name = ref('')
// 新增表单中的 Feed URL 地址
const feedURL = ref('')
// 新增表单中的内容导入目标类型，默认导入为文档草稿
const targetKind = ref<'doc_draft' | 'inbox'>('doc_draft')
// 新增表单中的轮询间隔分钟数，默认 180 分钟
const intervalMinutes = ref(180)

// 合并个人空间与团队空间列表，供目标空间选择器使用
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

/**
 * 按当前选中的目标空间加载 RSS 订阅列表。
 */
async function load() {
  // 未选定空间时不发起请求
  if (!targetSpaceId.value) return
  // 清空旧的错误提示
  err.value = ''
  try {
    // 请求目标空间下的全部 RSS 订阅配置
    items.value = await api<RssSub[]>(`/api/v1/spaces/${targetSpaceId.value}/rss`)
  } catch (e) {
    // 优先展示接口错误文案，否则回退为通用加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rss.notices.loadFailed')
  }
}

/**
 * 提交表单在当前空间创建新的 RSS 订阅源。
 */
async function createSub() {
  // 缺少目标空间、订阅名称或源地址时直接跳过提交
  if (!targetSpaceId.value || !name.value.trim() || !feedURL.value.trim()) return
  // 清空旧的错误与成功提示
  err.value = ''
  notice.value = ''
  try {
    // 调用新增订阅接口提交裁剪空白后的表单数据
    await api(`/api/v1/spaces/${targetSpaceId.value}/rss`, {
      method: 'POST',
      body: JSON.stringify({
        name: name.value.trim(),
        feed_url: feedURL.value.trim(),
        target_kind: targetKind.value,
        poll_interval_minutes: intervalMinutes.value,
      }),
    })
    // 清空订阅名称输入框
    name.value = ''
    // 清空 Feed URL 输入框
    feedURL.value = ''
    // 收起新增表单卡片
    formOpen.value = false
    // 展示创建成功通知
    notice.value = t('settings.rss.notices.created')
    // 重新拉取当前空间的订阅列表
    await load()
  } catch (e) {
    // 捕获异常并设置创建失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rss.notices.createFailed')
  }
}

/**
 * 切换指定订阅源的启用/暂停状态并刷新列表。
 * @param sub 目标 RSS 订阅对象
 */
async function toggleEnabled(sub: RssSub) {
  // 清空旧的错误提示
  err.value = ''
  try {
    // 调用 PATCH 接口取反当前 enabled 状态
    await api(`/api/v1/rss/${sub.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled: !sub.enabled }),
    })
    // 刷新列表以同步最新状态
    await load()
  } catch (e) {
    // 捕获异常并设置启停切换失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rss.notices.toggleFailed')
  }
}

/**
 * 手动触发指定订阅源的立即拉取并展示导入条数。
 * @param sub 目标 RSS 订阅对象
 */
async function pollNow(sub: RssSub) {
  // 记录正在拉取的订阅 ID，用于禁用按钮与显示拉取中文案
  pollingId.value = sub.id
  // 清空旧的错误与成功提示
  err.value = ''
  notice.value = ''
  try {
    // 调用立即拉取接口并接收导入条目数量
    const res = await api<{ imported_count: number }>(`/api/v1/rss/${sub.id}/poll`, { method: 'POST' })
    // 展示包含订阅名称与导入数量的成功提示
    notice.value = t('settings.rss.notices.polled', { name: sub.name, count: res.imported_count })
    // 刷新订阅列表以更新最近拉取时间与错误状态
    await load()
  } catch (e) {
    // 捕获异常并设置拉取失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rss.notices.pollFailed')
  } finally {
    // 无论成功或失败均清除拉取中状态
    pollingId.value = ''
  }
}

/**
 * 弹窗确认后删除指定 RSS 订阅源并刷新列表。
 * @param sub 待删除的 RSS 订阅对象
 */
async function removeSub(sub: RssSub) {
  // 弹出危险操作确认框，防止误删订阅
  const ok = await confirmDialog({
    title: t('settings.rss.notices.deleteTitle'),
    message: t('settings.rss.notices.deleteMsg', { name: sub.name }),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!ok) return
  // 清空旧的错误提示
  err.value = ''
  try {
    // 调用删除接口移除该订阅配置
    await api(`/api/v1/rss/${sub.id}`, { method: 'DELETE' })
    // 刷新订阅列表
    await load()
  } catch (e) {
    // 捕获异常并设置删除失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.rss.notices.deleteFailed')
  }
}

// 目标空间切换时自动重新加载该空间的订阅列表
watch(targetSpaceId, () => void load())
// 组件挂载后加载空间列表，并默认选中当前空间或首个可用空间
onMounted(async () => {
  // 先拉取最新的个人与团队空间列表
  await spaces.load()
  // 优先使用仓库记录的当前空间，否则回退到列表首个空间
  targetSpaceId.value = spaces.currentId || allSpaces.value[0]?.id || ''
})
</script>

<template>
  <!-- RSS 订阅同步面板根容器 -->
  <div class="panel">
    <!-- 顶部标题栏与新增订阅按钮 -->
    <div class="head-row">
      <!-- 面板标题与副标题 -->
      <div>
        <h1>{{ t('settings.rss.title') }}</h1>
        <p class="muted">{{ t('settings.rss.subtitle') }}</p>
      </div>
      <!-- 展开或收起新增订阅表单的主按钮 -->
      <button type="button" class="primary" :disabled="!targetSpaceId" @click="formOpen = !formOpen">
        <Plus :size="14" />{{ t('settings.rss.addSubBtn') }}
      </button>
    </div>

    <!-- 目标空间筛选工具栏 -->
    <div class="toolbar">
      <label class="space-sel">
        {{ t('settings.rss.targetSpaceLabel') }}
        <select v-model="targetSpaceId">
          <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
        </select>
      </label>
    </div>

    <!-- 错误态提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 操作成功提示横幅 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 新增 RSS 订阅表单卡片 -->
    <section v-if="formOpen" class="card">
      <form class="form" @submit.prevent="createSub">
        <!-- 订阅名称、导入目标与轮询周期网格 -->
        <div class="grid2">
          <label>{{ t('settings.rss.nameLabel') }}<input v-model="name" required :placeholder="t('settings.rss.namePlaceholder')" /></label>
          <label>{{ t('settings.rss.targetKindLabel') }}
            <select v-model="targetKind">
              <option value="doc_draft">{{ t('settings.rss.targetDraft') }}</option>
              <option value="inbox">{{ t('settings.rss.targetInbox') }}</option>
            </select>
          </label>
          <label>{{ t('settings.rss.intervalLabel') }}<input v-model.number="intervalMinutes" type="number" min="15" /></label>
        </div>
        <!-- Feed URL 输入项 -->
        <label>{{ t('settings.rss.feedUrlLabel') }}<input v-model="feedURL" type="url" required placeholder="https://go.dev/blog/feed.atom" /></label>
        <!-- 表单取消与保存按钮组 -->
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary">{{ t('settings.rss.saveSubBtn') }}</button>
        </div>
      </form>
    </section>

    <!-- 订阅列表内容区：无订阅时展示空态卡片，否则展示订阅条目列表 -->
    <div v-if="!items.length" class="card muted">{{ t('settings.rss.empty') }}</div>
    <div v-else class="list">
      <!-- 单条 RSS 订阅卡片 -->
      <article v-for="sub in items" :key="sub.id" class="card row">
        <!-- 订阅名称、状态徽章、地址与最近拉取日志区 -->
        <div class="info">
          <!-- 图标、名称、导入目标与轮询频率徽章行 -->
          <div class="title-line">
            <Rss :size="14" />
            <strong>{{ sub.name }}</strong>
            <span class="pill">{{ sub.target_kind === 'inbox' ? t('settings.rss.kindInbox') : t('settings.rss.kindDraft') }}</span>
            <span class="pill">{{ sub.enabled ? t('settings.rss.everyMinutes', { minutes: sub.poll_interval_minutes }) : t('settings.rss.paused') }}</span>
          </div>
          <!-- 订阅源地址文本 -->
          <p class="muted">{{ sub.feed_url }}</p>
          <!-- 最近一次轮询时间（存在时显示） -->
          <p v-if="sub.last_polled_at" class="muted">{{ t('settings.rss.lastPolledAt', { time: formatDateTime(sub.last_polled_at) }) }}</p>
          <!-- 最近一次轮询行内错误信息（存在时显示） -->
          <p v-if="sub.last_error" class="err-inline">{{ t('settings.rss.errorPrefix', { error: sub.last_error }) }}</p>
        </div>
        <!-- 单条订阅操作按钮组：立即拉取、启停切换、删除 -->
        <div class="actions">
          <button type="button" class="ghost" :disabled="pollingId === sub.id" @click="pollNow(sub)">
            <RefreshCw :size="13" />{{ pollingId === sub.id ? t('settings.rss.polling') : t('settings.rss.pollNowBtn') }}
          </button>
          <button type="button" class="ghost" @click="toggleEnabled(sub)">{{ sub.enabled ? t('settings.rss.pauseBtn') : t('common.actions.enable') }}</button>
          <button type="button" class="ghost danger" @click="removeSub(sub)"><Trash2 :size="13" /></button>
        </div>
      </article>
    </div>
  </div>
</template>

<style scoped>
/* 面板主容器：纵向网格布局并统一模块间距 */
.panel { display: grid; gap: 14px; }
/* 通用水平弹性行：用于页头、工具栏、卡片行、标题行与按钮组 */
.head-row, .toolbar, .row, .title-line, .actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 页头与列表卡片行采用两端对齐 */
.head-row, .row { justify-content: space-between; }
/* 主标题间距与字号 */
h1 { margin: 0 0 6px; font-size: 22px; }
/* 辅助说明文本样式 */
.muted { margin: 0; font-size: 12px; color: var(--text-muted); }
/* 订阅条目内的最近拉取错误提示文字 */
.err-inline { margin: 0; font-size: 12px; color: #f87171; }
/* 目标空间选择器标签与下拉框水平对齐 */
.space-sel { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); }
/* 通用卡片容器样式（用于表单、空态与订阅行） */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 10px; }
/* 新增订阅表单纵向网格容器 */
.form { display: grid; gap: 10px; }
/* 表单多列自适应网格 */
.grid2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
/* 表单标签与输入框纵向排布 */
.form label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
/* 统一输入框与下拉框基础样式 */
input, select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 13px; }
/* 订阅列表容器 */
.list { display: grid; gap: 8px; }
/* 订阅卡片左侧信息区，允许收缩避免长地址撑破布局 */
.info { display: grid; gap: 4px; min-width: 0; flex: 1; }
/* 导入目标与同步状态胶囊徽章样式 */
.pill { font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
/* 主按钮与幽灵按钮共用基础排版 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
/* 主操作按钮样式 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 主按钮禁用态 */
.primary:disabled { opacity: 0.5; cursor: not-allowed; }
/* 次要幽灵按钮样式 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 危险操作幽灵按钮文字颜色 */
.ghost.danger { color: #f87171; }
/* 错误与成功提示横幅共用样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
/* 错误提示横幅配色 */
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
/* 成功提示横幅配色 */
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
