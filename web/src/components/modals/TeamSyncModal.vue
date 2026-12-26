<script setup lang="ts">
/**
 * 团队空间同步弹窗组件。
 * 支持将文档、路线图、打卡、测验、收件箱（单条/批量）、片段、模板及问答内容同步到可写团队空间，
 * 并管理已建立同步关联的推送更新、自动同步开关与解除关联；处理冲突覆盖与敏感信息扫描拦截。
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertTriangle, ExternalLink, RefreshCw, Unlink, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { formatDateTime } from '../../i18n'
import { useSpaceStore } from '../../stores/space'
import SecretScanModal, { type SecretScanResult } from './SecretScanModal.vue'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

/** 支持同步到团队空间的源对象类型枚举 */
export type SyncSourceKind =
  | 'document'
  | 'roadmap'
  | 'checkin'
  | 'quiz'
  | 'inbox'
  | 'inbox_batch'
  | 'snippet'
  | 'template'
  | 'qa_conversation'
  | 'qa_message'

/** 已建立的同步关联记录结构 */
export type SyncLinkItem = {
  /** 同步关联记录唯一 ID */
  id: string
  /** 源对象类型 */
  source_kind: string
  /** 源对象 ID */
  source_id: string
  /** 目标对象类型：文档、路线图、片段或模板 */
  target_kind: 'document' | 'roadmap' | 'snippet' | 'template'
  /** 目标对象 ID */
  target_id: string
  /** 目标团队空间 ID */
  target_space_id: string
  /** 目标团队空间名称 */
  target_space_name: string
  /** 目标内容标题 */
  target_title: string
  /** 目标文档类型（仅文档类目标存在） */
  target_doc_type?: string
  /** 目标状态（如草稿或已发布） */
  target_status?: string
  /** 目标对象是否已被删除 */
  target_deleted: boolean
  /** 是否开启变更自动同步 */
  auto_sync: boolean
  /** 最近一次同步的内容哈希 */
  last_synced_hash: string
  /** 最近一次同步的时间 ISO 字符串 */
  last_synced_at: string
  /** 同步状态：已同步/待更新/冲突/目标已删除 */
  sync_state: 'synced' | 'out_of_date' | 'conflict' | 'target_deleted'
}

/** 同步接口返回结构 */
type SyncResponse = {
  /** 本次写入或更新后的同步关联记录 */
  link: SyncLinkItem
  /** 本次同步复制的附件/资源数量 */
  copied_assets: number
  /** 服务端返回的非阻塞警告信息列表 */
  warnings?: string[]
  /** 目标对象 ID */
  target_id: string
}

/** 目标文档类型联合键 */
type DocTypeKey = 'rfc' | 'tech_doc' | 'faq' | 'blog'

/** 组件入参定义 */
const props = defineProps<{
  /** 控制弹窗显隐 */
  open: boolean
  /** 当前同步源类型 */
  sourceKind: SyncSourceKind
  /** 单条同步时的源对象 ID */
  sourceId?: string
  /** 收件箱批量同步时的源 ID 列表 */
  sourceIds?: string[]
  /** 默认填入的目标标题 */
  defaultTitle?: string
  /** 默认选中的目标文档类型 */
  defaultDocType?: DocTypeKey
}>()

/** 组件对外派发事件定义 */
const emit = defineEmits<{
  /** 关闭弹窗 */
  close: []
  /** 同步成功后回传目标对象信息 */
  synced: [payload: { targetId: string; targetSpaceId: string; targetKind: string }]
  /** 请求打开已同步的目标文档 */
  openDoc: [docId: string]
}>()

// 空间状态仓库，提供可写团队空间列表
const spaces = useSpaceStore()
// 国际化翻译函数
const { t } = useI18n()

// 当前源对象已有的同步关联列表
const links = ref<SyncLinkItem[]>([])
// 关联列表加载中标记
const loadingLinks = ref(false)
// 同步请求提交中标记
const busy = ref(false)
// 错误提示文本
const error = ref('')
// 成功通知文本
const notice = ref('')
// 同步警告信息集合
const warnings = ref<string[]>([])

// 目标团队空间 ID
const targetSpaceId = ref('')
// 目标内容标题
const targetTitle = ref('')
// 目标文档类型
const targetDocType = ref<DocTypeKey>('tech_doc')
// 同步后是否直接发布（仅文档类有效）
const publish = ref(false)
// 是否开启自动同步
const autoSync = ref(false)
// 批量同步收件箱时是否启用 AI 整理
const useAI = ref(true)

// 敏感信息扫描确认弹窗显隐
const scanOpen = ref(false)
// 敏感信息扫描结果详情
const scanResult = ref<SecretScanResult | null>(null)
// 用户确认绕过扫描后待重放的回调
let pendingBypass: (() => Promise<void>) | null = null

// 源类型到国际化显示标签的映射
const sourceKindLabel = computed<Record<SyncSourceKind, string>>(() => ({
  document: t('modals.teamSync.sourceKind.document'),
  roadmap: t('modals.teamSync.sourceKind.roadmap'),
  checkin: t('modals.teamSync.sourceKind.checkin'),
  quiz: t('modals.teamSync.sourceKind.quiz'),
  inbox: t('modals.teamSync.sourceKind.inbox'),
  inbox_batch: t('modals.teamSync.sourceKind.inbox_batch'),
  snippet: t('modals.teamSync.sourceKind.snippet'),
  template: t('modals.teamSync.sourceKind.template'),
  qa_conversation: t('modals.teamSync.sourceKind.qa_conversation'),
  qa_message: t('modals.teamSync.sourceKind.qa_message'),
}))

// 同步状态到国际化文案的映射
const syncStateLabel = computed<Record<SyncLinkItem['sync_state'], string>>(() => ({
  synced: t('modals.teamSync.syncState.synced'),
  out_of_date: t('modals.teamSync.syncState.out_of_date'),
  conflict: t('modals.teamSync.syncState.conflict'),
  target_deleted: t('modals.teamSync.syncState.target_deleted'),
}))

// 同步目标是否落地为文档类型（路线图/片段/模板保持各自类型）
const targetIsDoc = computed(() =>
  !['roadmap', 'snippet', 'template'].includes(props.sourceKind),
)

// 当前源类型是否支持开启自动同步
const supportsAutoSync = computed(() =>
  ['document', 'roadmap', 'inbox'].includes(props.sourceKind),
)

// 当前用户具有写入权限的团队空间列表
const writableTeams = computed(() => spaces.writableTeams)

// 当前场景是否允许拉取已有同步关联（批量收件箱及无源 ID 时不可拉取）
const canLoadLinks = computed(() =>
  props.sourceKind !== 'inbox_batch' && Boolean(props.sourceId),
)

/**
 * 根据源类型推断默认的目标文档类型。
 * @param kind 同步源类型
 */
function defaultTypeForKind(kind: SyncSourceKind): DocTypeKey {
  // 父级显式指定默认类型时优先使用
  if (props.defaultDocType) return props.defaultDocType
  // 收件箱、测验及问答内容默认归类为 FAQ
  if (kind === 'inbox' || kind === 'inbox_batch' || kind === 'quiz' || kind === 'qa_conversation' || kind === 'qa_message') {
    return 'faq'
  }
  // 其余类型默认归类为技术文档
  return 'tech_doc'
}

/** 查询当前源对象已有的团队同步关联列表 */
async function loadLinks() {
  // 不可拉取关联或缺少源 ID 时直接清空列表并返回
  if (!canLoadLinks.value || !props.sourceId) {
    links.value = []
    return
  }
  // 开启加载态
  loadingLinks.value = true
  try {
    // 编码查询参数并请求同步关联列表
    links.value = await api<SyncLinkItem[]>(
      `/api/v1/team-sync/links?source_kind=${encodeURIComponent(props.sourceKind)}&source_id=${encodeURIComponent(props.sourceId)}`,
    )
  } catch {
    // 加载失败时清空列表避免展示陈旧数据
    links.value = []
  } finally {
    // 无论成功与否都关闭加载态
    loadingLinks.value = false
  }
}

// 监听弹窗打开事件，初始化表单默认值并确保团队空间与关联列表就绪
watch(
  () => props.open,
  async (val) => {
    // 关闭弹窗时不执行初始化
    if (!val) return
    // 清空历史提示与警告
    error.value = ''
    notice.value = ''
    warnings.value = []
    // 初始化目标标题、文档类型与开关选项
    targetTitle.value = props.defaultTitle || ''
    targetDocType.value = defaultTypeForKind(props.sourceKind)
    publish.value = false
    autoSync.value = false
    useAI.value = true
    // 若团队空间缓存为空则尝试加载空间列表
    if (!spaces.team.length) {
      await spaces.load().catch(() => {})
    }
    // 默认选中首个可写团队空间
    targetSpaceId.value = writableTeams.value[0]?.id || ''
    // 拉取已有同步关联
    await loadLinks()
  },
)

/**
 * 组装同步成功通知文案，如有复制资源则附带资源计数。
 * @param res 同步接口返回值
 */
function formatSyncNotice(res: SyncResponse): string {
  // 取目标空间名称，缺失时使用兜底文案
  const spaceName = res.link.target_space_name || t('modals.teamSync.fallbackTeamName')
  // 有附件/资源复制时返回带数量提示
  if (res.copied_assets > 0) {
    return t('modals.teamSync.msgSyncedWithAssets', { space: spaceName, count: res.copied_assets })
  }
  // 否则返回常规同步成功提示
  return t('modals.teamSync.msgSynced', { space: spaceName })
}

/**
 * 执行团队同步请求，统一处理冲突确认覆盖与敏感信息扫描拦截。
 * @param payload 同步请求体
 * @param isBatch 是否为收件箱批量同步
 */
async function executeSync(payload: Record<string, unknown>, isBatch = false) {
  // 进入提交中状态并清理上次反馈
  busy.value = true
  error.value = ''
  notice.value = ''
  warnings.value = []
  try {
    // 根据是否批量选择对应后端接口
    const endpoint = isBatch ? '/api/v1/team-sync/inbox-batch' : '/api/v1/team-sync/sync'
    // 发起 POST 同步请求
    const res = await api<SyncResponse>(endpoint, {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    // 写入成功通知与后端警告
    notice.value = formatSyncNotice(res)
    warnings.value = res.warnings ?? []
    // 刷新关联列表以体现最新同步状态
    await loadLinks()
    // 向父级派发同步成功事件及目标标识
    emit('synced', {
      targetId: res.target_id || res.link.target_id,
      targetSpaceId: res.link.target_space_id,
      targetKind: res.link.target_kind,
    })
  } catch (e) {
    // 若检测到版本冲突，弹出确认框询问是否强制覆盖
    if (e instanceof ApiClientError && e.code === 'SYNC_CONFLICT') {
      const overwrite = await confirmDialog({
        title: t('modals.teamSync.conflictTitle'),
        message: t('modals.teamSync.conflictMessage'),
        detail: t('modals.teamSync.conflictDetail'),
        confirmText: t('modals.teamSync.conflictConfirm'),
        tone: 'warning',
      })
      // 用户确认覆盖则附带 force_overwrite 重试同步
      if (overwrite) {
        await executeSync({ ...payload, force_overwrite: true }, isBatch)
      }
      return
    }
    // 若命中敏感信息扫描，展示扫描详情窗并暂存绕过重试回调
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass = async () => {
        await executeSync({ ...payload, bypass_secret_scan: true }, isBatch)
      }
      scanOpen.value = true
      return
    }
    // 其他异常写入错误提示
    error.value = e instanceof ApiClientError ? e.message : t('modals.teamSync.errSyncFailed')
  } finally {
    // 结束提交中状态
    busy.value = false
  }
}

/** 提交新建同步表单（区分批量收件箱与单条同步） */
async function submitNewSync() {
  // 未选择目标团队空间时给出错误提示
  if (!targetSpaceId.value) {
    error.value = t('modals.teamSync.errSelectTeamSpace')
    return
  }
  // 收件箱批量同步分支
  if (props.sourceKind === 'inbox_batch') {
    // 未传入待同步条目标识时直接退出
    if (!props.sourceIds?.length) return
    // 调用批量同步接口
    await executeSync(
      {
        target_space_id: targetSpaceId.value,
        item_ids: props.sourceIds,
        title: targetTitle.value.trim(),
        doc_type: targetDocType.value,
        publish: publish.value,
        use_ai: useAI.value,
      },
      true,
    )
    return
  }
  // 单条同步分支缺少源 ID 时跳过
  if (!props.sourceId) return
  // 组装单条同步参数并调用执行函数
  await executeSync({
    source_kind: props.sourceKind,
    source_id: props.sourceId,
    target_space_id: targetSpaceId.value,
    target_title: targetTitle.value.trim(),
    target_doc_type: targetIsDoc.value ? targetDocType.value : undefined,
    publish: targetIsDoc.value ? publish.value : false,
    auto_sync: supportsAutoSync.value ? autoSync.value : false,
  })
}

/**
 * 向指定的已有同步关联推送一次更新。
 * @param link 目标同步关联记录
 */
async function pushLink(link: SyncLinkItem) {
  // 复用 executeSync 传入已有 link_id 与源/目标标识
  await executeSync({
    link_id: link.id,
    source_kind: link.source_kind,
    source_id: link.source_id,
    target_space_id: link.target_space_id,
    auto_sync: link.auto_sync,
  })
}

/**
 * 切换指定同步关联的自动同步开关。
 * @param link 待更新的同步关联记录
 */
async function toggleAutoSync(link: SyncLinkItem) {
  // 清除上次错误消息
  error.value = ''
  try {
    // 提交取反后的 auto_sync 配置
    const updated = await api<SyncLinkItem>(`/api/v1/team-sync/links/${link.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ auto_sync: !link.auto_sync }),
    })
    // 就地替换列表中对应的关联项以刷新界面
    const idx = links.value.findIndex((item) => item.id === link.id)
    if (idx >= 0) links.value.splice(idx, 1, updated)
  } catch (e) {
    // 切换失败时展示错误提示
    error.value = e instanceof ApiClientError ? e.message : t('modals.teamSync.errToggleAutoSyncFailed')
  }
}

/**
 * 解除指定同步关联（经二次确认后调用删除接口）。
 * @param link 待解除的同步关联记录
 */
async function unlink(link: SyncLinkItem) {
  // 弹出警告确认框防止误解绑
  const ok = await confirmDialog({
    title: t('modals.teamSync.unlinkTitle'),
    message: t('modals.teamSync.unlinkMessage', { space: link.target_space_name, title: link.target_title }),
    detail: t('modals.teamSync.unlinkDetail'),
    confirmText: t('modals.teamSync.unlinkConfirm'),
    tone: 'warning',
  })
  // 用户取消时直接返回
  if (!ok) return
  // 清空错误提示并调用解绑接口
  error.value = ''
  try {
    await api(`/api/v1/team-sync/links/${link.id}`, { method: 'DELETE' })
    // 从本地列表中移除已解绑记录并给出提示
    links.value = links.value.filter((item) => item.id !== link.id)
    notice.value = t('modals.teamSync.msgUnlinked')
  } catch (e) {
    // 解绑失败时展示错误信息
    error.value = e instanceof ApiClientError ? e.message : t('modals.teamSync.errUnlinkFailed')
  }
}

/** 用户确认绕过敏感信息检测后执行待重试的同步操作 */
async function onSecretBypass() {
  // 取出挂起函数并立即关闭扫描弹窗与清理引用
  const fn = pendingBypass
  scanOpen.value = false
  pendingBypass = null
  // 若存在回调则执行
  if (fn) await fn()
}

// 注册 Esc 键关闭层级，扫描弹窗打开时不拦截以免冲突
useEscapeLayer(() => props.open && !scanOpen.value, () => emit('close'), 120)
</script>

<template>
  <!-- 团队同步弹窗，通过 Teleport 挂载到 body 并由 Transition 驱动过渡 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="ts-mask" role="dialog" aria-modal="true" :aria-label="t('modals.teamSync.title')" @click.self="emit('close')">
        <div class="ts-modal">
          <!-- 弹窗标题栏、源类型标签与关闭按钮 -->
          <header class="ts-head">
            <div class="ts-title">
              <Users :size="16" class="ts-accent" />
              <strong>{{ t('modals.teamSync.title') }}</strong>
              <span class="ts-kind">{{ sourceKindLabel[sourceKind] }}</span>
            </div>
            <button type="button" class="ts-icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>

          <!-- 同步功能说明文本 -->
          <p class="ts-desc">
            {{ t('modals.teamSync.description') }}
          </p>

          <!-- 无可写团队空间时提示告警，否则展示同步表单及关联记录 -->
          <p v-if="!writableTeams.length" class="ts-warn">
            {{ t('modals.teamSync.noWritableTeams') }}
          </p>

          <template v-else>
            <!-- 新建同步配置表单 -->
            <div class="ts-form">
              <!-- 目标空间、文档类型与标题字段网格 -->
              <div class="ts-grid">
                <!-- 目标团队空间选择 -->
                <label class="ts-field">
                  <span>{{ t('modals.teamSync.targetSpaceLabel') }}</span>
                  <select v-model="targetSpaceId">
                    <option v-for="sp in writableTeams" :key="sp.id" :value="sp.id">
                      {{ t('modals.teamSync.spaceOption', { name: sp.name, visibility: sp.visibility === 'public' ? t('modals.teamSync.visPublic') : sp.visibility === 'internal' ? t('modals.teamSync.visInternal') : t('modals.teamSync.visRestricted') }) }}
                    </option>
                  </select>
                </label>

                <!-- 仅文档类同步展示目标文档类型选择 -->
                <label v-if="targetIsDoc" class="ts-field">
                  <span>{{ t('modals.teamSync.docTypeLabel') }}</span>
                  <select v-model="targetDocType">
                    <option value="tech_doc">{{ t('modals.teamSync.docTypes.tech_doc') }}</option>
                    <option value="faq">{{ t('modals.teamSync.docTypes.faq') }}</option>
                    <option value="rfc">{{ t('modals.teamSync.docTypes.rfc') }}</option>
                    <option value="blog">{{ t('modals.teamSync.docTypes.blog') }}</option>
                  </select>
                </label>

                <!-- 目标内容标题输入 -->
                <label class="ts-field wide">
                  <span>{{ t('modals.teamSync.targetTitleLabel') }}</span>
                  <input v-model="targetTitle" :placeholder="defaultTitle || t('modals.teamSync.targetTitlePlaceholder')" />
                </label>
              </div>

              <!-- 同步附加选项复选框组（直接发布、AI 整理、自动同步） -->
              <div class="ts-checks">
                <label v-if="targetIsDoc">
                  <input v-model="publish" type="checkbox" />
                  <span>{{ t('modals.teamSync.publishLabel') }}</span>
                </label>
                <label v-if="sourceKind === 'inbox_batch'">
                  <input v-model="useAI" type="checkbox" />
                  <span>{{ t('modals.teamSync.useAiLabel') }}</span>
                </label>
                <label v-if="supportsAutoSync">
                  <input v-model="autoSync" type="checkbox" />
                  <span>{{ t('modals.teamSync.autoSyncLabel') }}</span>
                </label>
              </div>

              <!-- 表单底部取消与同步提交按钮组 -->
              <div class="ts-actions">
                <button type="button" class="ts-btn" @click="emit('close')">{{ t('common.actions.cancel') }}</button>
                <button type="button" class="ts-btn primary" :disabled="busy || !targetSpaceId" @click="submitNewSync">
                  <RefreshCw :size="13" />
                  <span>{{ busy ? t('modals.teamSync.syncing') : t('modals.teamSync.submit') }}</span>
                </button>
              </div>
            </div>

            <!-- 同步错误反馈 -->
            <p v-if="error" class="ts-alert err">{{ error }}</p>
            <!-- 同步成功反馈 -->
            <p v-if="notice" class="ts-alert ok">{{ notice }}</p>
            <!-- 非阻塞警告明细列表 -->
            <ul v-if="warnings.length" class="ts-warn-list">
              <li v-for="(w, i) in warnings" :key="i">{{ w }}</li>
            </ul>

            <!-- 已建立的同步关联列表区域 -->
            <section v-if="canLoadLinks" class="ts-links">
              <!-- 关联标题与刷新中指示 -->
              <div class="ts-links-head">
                <strong>{{ t('modals.teamSync.linkedTitle', { count: links.length }) }}</strong>
                <span v-if="loadingLinks" class="ts-muted">{{ t('modals.teamSync.refreshing') }}</span>
              </div>
              <!-- 空态提示或关联记录列表 -->
              <p v-if="!links.length && !loadingLinks" class="ts-muted">{{ t('modals.teamSync.noLinks') }}</p>
              <div v-else class="ts-link-list">
                <div v-for="link in links" :key="link.id" class="ts-link-row">
                  <!-- 关联目标标题、空间标签、同步状态与最近同步时间 -->
                  <div class="ts-link-info">
                    <div class="ts-link-top">
                      <strong>{{ link.target_title }}</strong>
                      <span class="ts-space-pill">{{ link.target_space_name || t('modals.teamSync.fallbackSpaceName') }}</span>
                      <span class="ts-state" :class="`st-${link.sync_state}`">
                        <AlertTriangle v-if="link.sync_state === 'conflict' || link.sync_state === 'target_deleted'" :size="10" />
                        {{ syncStateLabel[link.sync_state] }}
                      </span>
                    </div>
                    <span class="ts-meta">{{ t('modals.teamSync.lastSynced', { time: formatDateTime(link.last_synced_at) }) }}</span>
                  </div>
                  <!-- 关联项操作组：自动同步开关、推送更新、打开文档与解除关联 -->
                  <div class="ts-link-ops">
                    <label v-if="supportsAutoSync && !link.target_deleted" class="ts-auto">
                      <input type="checkbox" :checked="link.auto_sync" @change="toggleAutoSync(link)" />
                      <span>{{ t('modals.teamSync.autoSyncShort') }}</span>
                    </label>
                    <button v-if="!link.target_deleted" type="button" class="ts-btn sm" :disabled="busy" @click="pushLink(link)">
                      <RefreshCw :size="11" />
                      <span>{{ t('modals.teamSync.pushUpdate') }}</span>
                    </button>
                    <button
                      v-if="link.target_kind === 'document' && !link.target_deleted"
                      type="button"
                      class="ts-btn sm"
                      @click="emit('openDoc', link.target_id)"
                    >
                      <ExternalLink :size="11" />
                      <span>{{ t('modals.teamSync.openDoc') }}</span>
                    </button>
                    <button type="button" class="ts-icon sm danger" :title="t('modals.teamSync.unlinkButtonTitle')" :aria-label="t('modals.teamSync.unlinkButtonAria')" @click="unlink(link)">
                      <Unlink :size="12" />
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </template>
        </div>
      </div>
    </Transition>
  </Teleport>

  <!-- 敏感信息扫描拦截确认弹窗 -->
  <SecretScanModal
    :open="scanOpen"
    :title="t('modals.teamSync.secretScanTitle')"
    :result="scanResult"
    :allow-bypass="true"
    @close="scanOpen = false"
    @bypass="onSecretBypass"
  />
</template>

<style scoped>
/* 遮罩层：全屏居中并带背景虚化 */
.ts-mask {
  position: fixed;
  inset: 0;
  z-index: 120;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}
/* 弹窗主体容器与滚动约束 */
.ts-modal {
  width: min(600px, 100%);
  max-height: 86vh;
  overflow: auto;
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  padding: 18px 20px;
  display: grid;
  gap: 12px;
  box-shadow: var(--shadow-lg);
}
/* 标题栏、源类型胶囊与说明告警文案 */
.ts-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
.ts-title { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.ts-accent { color: var(--accent-primary); }
.ts-kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.ts-desc { margin: 0; font-size: 12.5px; color: var(--text-muted); line-height: 1.5; }
.ts-warn { margin: 0; padding: 10px 12px; border-radius: 8px; font-size: 12.5px; background: var(--accent-warning-soft); color: var(--accent-warning); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); }
/* 同步配置表单容器、两列网格与输入控件 */
.ts-form { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 10px; }
.ts-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.ts-field { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
.ts-field.wide { grid-column: 1 / -1; }
.ts-field input, .ts-field select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
/* 附加开关与表单底部按钮组 */
.ts-checks { display: grid; gap: 6px; font-size: 12px; color: var(--text-secondary); }
.ts-checks label { display: inline-flex; align-items: center; gap: 6px; }
.ts-actions { display: flex; justify-content: flex-end; gap: 8px; }
/* 已关联同步记录列表与状态徽章 */
.ts-links { border-top: 1px solid var(--border-subtle); padding-top: 10px; display: grid; gap: 8px; }
.ts-links-head { display: flex; justify-content: space-between; align-items: center; font-size: 13px; }
.ts-link-list { display: grid; gap: 8px; }
.ts-link-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 9px; padding: 10px 12px; }
.ts-link-info { min-width: 0; flex: 1; display: grid; gap: 4px; }
.ts-link-top { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; font-size: 13px; }
.ts-space-pill { font-size: 11px; padding: 1px 6px; border-radius: 6px; background: var(--bg-elevated); color: var(--text-secondary); }
.ts-state { display: inline-flex; align-items: center; gap: 3px; font-size: 11px; padding: 1px 7px; border-radius: 999px; }
.ts-state.st-synced { background: var(--accent-success-soft); color: var(--accent-success); }
.ts-state.st-out_of_date { background: var(--accent-soft); color: var(--accent-primary); }
.ts-state.st-conflict, .ts-state.st-target_deleted { background: var(--accent-danger-soft); color: var(--accent-danger); }
.ts-meta { font-size: 11.5px; color: var(--text-muted); }
/* 行内操作组与自动同步开关 */
.ts-link-ops { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.ts-auto { display: inline-flex; align-items: center; gap: 4px; font-size: 11.5px; color: var(--text-muted); }
/* 通用按钮与图标按钮样式 */
.ts-btn { display: inline-flex; align-items: center; gap: 5px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 8px; padding: 6px 12px; font-size: 12.5px; cursor: pointer; }
.ts-btn:hover { background: var(--bg-elevated); }
.ts-btn.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ts-btn.primary:hover { filter: brightness(1.06); }
.ts-btn.sm { padding: 4px 8px; font-size: 11.5px; border-radius: 7px; }
.ts-btn:disabled { opacity: 0.55; cursor: not-allowed; }
.ts-icon { width: 28px; height: 28px; border: 0; border-radius: 7px; background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.ts-icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.ts-icon.sm { width: 24px; height: 24px; }
.ts-icon.danger { color: var(--accent-danger); }
.ts-icon.danger:hover { background: var(--accent-danger-soft); }
/* 错误/成功提示框、警告列表与弱化文本 */
.ts-alert { margin: 0; padding: 8px 10px; border-radius: 8px; font-size: 12.5px; }
.ts-alert.err { background: var(--accent-danger-soft); color: var(--accent-danger); }
.ts-alert.ok { background: var(--accent-success-soft); color: var(--accent-success); }
.ts-warn-list { margin: 0; padding-left: 18px; font-size: 12px; color: var(--accent-warning); }
.ts-muted { margin: 0; font-size: 12px; color: var(--text-muted); }
/* 窄屏下表单字段折叠为单列 */
@media (max-width: 560px) {
  .ts-grid { grid-template-columns: 1fr; }
}
</style>
