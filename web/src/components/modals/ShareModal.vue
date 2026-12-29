<script setup lang="ts">
/**
 * 分享与可见性设置弹窗组件。
 * 负责空间或文档的可见性切换、公开链接展示、加密/限期分享链接创建与吊销，
 * 并在个人空间下提示隔离规则或引导同步到团队空间；触发敏感信息扫描时联动 SecretScanModal。
 */
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertCircle, Check, Copy, ExternalLink, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { formatDate } from '../../i18n'
import { useSpaceStore } from '../../stores/space'
import SecretScanModal, { type SecretScanResult } from './SecretScanModal.vue'
import { useEscapeLayer } from '../ui/dialog'

/** 分享链接列表项数据结构 */
type ShareItem = {
  /** 分享链接记录唯一标识 */
  id: string
  /** 分享链接访问令牌 */
  token: string
  /** 是否设置了访问密码 */
  has_password: boolean
  /** 过期时间 ISO 字符串，null 表示永久有效 */
  expires_at: string | null
  /** 吊销时间 ISO 字符串，null 表示未吊销 */
  revoked_at: string | null
  /** 分享链接相对路径 */
  share_url: string
}

/** 组件入参定义 */
const props = defineProps<{
  /** 控制弹窗是否打开 */
  open: boolean
  /** 分享目标类型：空间或文档 */
  targetType: 'space' | 'document'
  /** 分享目标 ID */
  targetId?: string
  /** 空间短标识，用于拼装公开访问地址 */
  spaceSlug?: string
  /** 空间类型：个人空间或团队空间 */
  spaceType?: 'personal' | 'team'
  /** 目标当前可见性标识（如 private/internal/link/public），可为空 */
  currentVisibility?: string | null
}>()

/** 组件对外派发的事件 */
const emit = defineEmits<{
  /** 请求关闭弹窗 */
  close: []
  /** 可见性保存成功后通知父级更新状态 */
  updatedVisibility: [vis: string]
  /** 在个人空间文档场景下请求跳转到团队同步流程 */
  syncToTeam: []
}>()

// 空间状态仓库，用于判断当前用户是否存在可写团队空间
const spaces = useSpaceStore()
// 国际化翻译函数
const { t } = useI18n()
// 当前目标是否位于个人空间
const isPersonal = computed(() => props.spaceType === 'personal')
// 目标类型的本地化展示文本（空间/文档）
const targetTypeLabel = computed(() => (props.targetType === 'space' ? t('modals.share.targetSpace') : t('modals.share.targetDocument')))
// 当前站点源地址，用于拼接完整可复制分享链接
const origin = window.location.origin

// 当前选中的可见性值，默认私有
const vis = ref(props.currentVisibility || 'private')
// 已创建的分享链接列表
const links = ref<ShareItem[]>([])
// 新建分享链接时的可选访问密码输入
const password = ref('')
// 新建分享链接是否允许公开 AI 问答
const allowAIQA = ref(false)
// 新建分享链接的有效期预设选项
const expiryPreset = ref<'never' | '24h' | '7d' | '30d' | 'custom'>('never')
// 自定义有效期输入值（datetime-local 格式）
const customExpiresAt = ref('')
// 当前错误提示文案
const err = ref('')
// 当前操作成功提示文案
const msg = ref('')
// 最近一次复制成功的链接键名，用于短暂切换对勾图标反馈
const copiedKey = ref<string | null>(null)
// 复制操作悬浮弹框状态（含文案与语义色调）
const copyToast = ref<{ text: string; tone: 'ok' | 'err' } | null>(null)
// 控制悬浮弹框自动消失的定时器句柄
let copyTimer: ReturnType<typeof setTimeout> | null = null
// 敏感信息扫描结果弹窗显隐状态
const scanOpen = ref(false)
// 后端返回的敏感信息扫描命中详情
const scanResult = ref<SecretScanResult | null>(null)
// 待在用户确认绕过扫描后重放的异步操作
const pendingBypass = ref<(() => Promise<void>) | null>(null)

// 公开空间根访问 URL，无 spaceSlug 时返回空串
const publicURL = computed(() => (props.spaceSlug ? `${window.location.origin}/p/${props.spaceSlug}` : ''))

// 可见性卡片配置列表，随语言环境动态计算文案
const visOptions = computed(() => [
  { id: 'private', title: t('modals.share.vis.private.title'), tag: 'Private', desc: t('modals.share.vis.private.desc') },
  { id: 'internal', title: t('modals.share.vis.internal.title'), tag: 'Internal', desc: t('modals.share.vis.internal.desc') },
  { id: 'link', title: t('modals.share.vis.link.title'), tag: 'Link', desc: t('modals.share.vis.link.desc') },
  { id: 'public', title: t('modals.share.vis.public.title'), tag: 'Public', desc: t('modals.share.vis.public.desc') },
])

/** 拉取当前目标下已创建的分享链接列表 */
async function loadLinks() {
  // 缺少目标 ID 时跳过请求
  if (!props.targetId) return
  try {
    // 按目标类型与 ID 请求分享链接接口并更新列表
    links.value = await api<ShareItem[]>(`/api/v1/share-links?target_type=${props.targetType}&target_id=${props.targetId}`)
  } catch (e) {
    // 优先展示服务端错误消息，否则回退到本地化通用提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.share.errLoadLinksFailed')
  }
}

/**
 * 保存目标的可见性配置。
 * @param bypassSecretScan 是否在用户确认后跳过敏感信息扫描拦截
 */
async function saveVisibility(bypassSecretScan = false) {
  // 缺少目标 ID 时直接返回
  if (!props.targetId) return
  // 清空上次操作的错误与成功反馈
  err.value = ''
  msg.value = ''
  try {
    // 空间与文档分别调用对应的 PATCH 更新接口
    if (props.targetType === 'space') {
      await api(`/api/v1/spaces/${props.targetId}`, { method: 'PATCH', body: JSON.stringify({ visibility: vis.value }) })
    } else {
      await api(`/api/v1/documents/${props.targetId}`, {
        method: 'PATCH',
        body: JSON.stringify({ visibility: vis.value, bypass_secret_scan: bypassSecretScan }),
      })
    }
    // 写入成功提示并通知父级刷新当前可见性
    msg.value = t('modals.share.msgVisibilityUpdated')
    emit('updatedVisibility', vis.value)
  } catch (e) {
    // 若命中敏感信息检测且带详情，则弹出确认窗并暂存绕过重试函数
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass.value = () => saveVisibility(true)
      scanOpen.value = true
      return
    }
    // 非扫描拦截错误时展示服务端或默认错误文案
    err.value = e instanceof ApiClientError ? e.message : t('modals.share.errUpdateVisibilityFailed')
  }
}

/** 根据当前有效期预设或自定义输入计算过期时间 ISO 字符串 */
function computeExpiresAt(): string | null {
  // 选择永久有效时返回 null
  if (expiryPreset.value === 'never') return null
  // 处理自定义日期时间输入
  if (expiryPreset.value === 'custom') {
    // 未填写自定义时间时视为无效
    if (!customExpiresAt.value) return null
    // 解析用户输入并校验是否为合法日期
    const d = new Date(customExpiresAt.value)
    return Number.isNaN(d.getTime()) ? null : d.toISOString()
  }
  // 将预设档位映射为小时数并推算过期时间
  const hours = expiryPreset.value === '24h' ? 24 : expiryPreset.value === '7d' ? 24 * 7 : 24 * 30
  return new Date(Date.now() + hours * 3600 * 1000).toISOString()
}

/** 判断指定 ISO 过期时间是否早于当前时间 */
function isExpired(iso: string | null): boolean {
  // 存在时间且时间戳小于当前毫秒数时判定为已过期
  return Boolean(iso && new Date(iso).getTime() < Date.now())
}

/**
 * 创建一条新的分享链接。
 * @param bypassSecretScan 是否在用户确认后跳过敏感信息扫描拦截
 */
async function createShare(bypassSecretScan = false) {
  // 缺少目标 ID 时不发送创建请求
  if (!props.targetId) return
  // 每次提交前重置错误状态
  err.value = ''
  // 计算请求所需的过期时间字段
  const expiresAt = computeExpiresAt()
  // 自定义有效期但解析结果为空时拦截提交并提示错误
  if (expiryPreset.value === 'custom' && !expiresAt) {
    err.value = t('modals.share.errInvalidExpiry')
    return
  }
  try {
    // 调用分享链接创建接口提交密码、有效期与 AI 问答配置
    await api('/api/v1/share-links', {
      method: 'POST',
      body: JSON.stringify({
        target_type: props.targetType,
        target_id: props.targetId,
        password: password.value.trim(),
        expires_at: expiresAt,
        allow_ai_qa: allowAIQA.value,
        bypass_secret_scan: bypassSecretScan,
      }),
    })
    // 创建成功后重置表单输入项
    password.value = ''
    allowAIQA.value = false
    expiryPreset.value = 'never'
    customExpiresAt.value = ''
    // 重新加载列表以展示新建链接
    await loadLinks()
  } catch (e) {
    // 若命中敏感信息检测则弹窗提示并暂存绕过重试回调
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass.value = () => createShare(true)
      scanOpen.value = true
      return
    }
    // 其他异常写入错误提示
    err.value = e instanceof ApiClientError ? e.message : t('modals.share.errCreateFailed')
  }
}

/** 用户在敏感信息弹窗中确认绕过扫描后执行挂起的请求 */
async function onBypass() {
  // 取出挂起的回调并先关闭弹窗、清理状态避免重复触发
  const fn = pendingBypass.value
  scanOpen.value = false
  pendingBypass.value = null
  // 若存在待执行动作则继续调用
  if (fn) await fn()
}

/**
 * 吊销指定 ID 的分享链接。
 * @param id 待吊销的分享链接记录 ID
 */
async function revoke(id: string) {
  try {
    // 发送删除/吊销请求并在成功后刷新列表
    await api(`/api/v1/share-links/${id}`, { method: 'DELETE' })
    await loadLinks()
  } catch (e) {
    // 展示吊销失败原因
    err.value = e instanceof ApiClientError ? e.message : t('modals.share.errRevokeFailed')
  }
}

/**
 * 清理复制状态与悬浮弹框定时器，避免关闭弹窗或卸载组件后残留状态。
 */
function clearCopyFeedback() {
  if (copyTimer) {
    clearTimeout(copyTimer)
    copyTimer = null
  }
  copiedKey.value = null
  copyToast.value = null
}

/**
 * 展示临时悬浮弹框反馈，重复点击时自动重置倒计时。
 * @param text 弹框提示文案
 * @param tone 弹框色调（ok 成功 / err 失败）
 * @param key 可选的已复制链接键名，成功时同步高亮对应按钮图标
 */
function showCopyToast(text: string, tone: 'ok' | 'err', key?: string) {
  if (copyTimer) {
    clearTimeout(copyTimer)
    copyTimer = null
  }
  copyToast.value = { text, tone }
  copiedKey.value = tone === 'ok' && key ? key : null
  copyTimer = setTimeout(() => {
    copyToast.value = null
    copiedKey.value = null
    copyTimer = null
  }, tone === 'ok' ? 2000 : 2600)
}

/**
 * 剪贴板 API 不可用或受限时，使用临时 textarea 执行回退复制。
 * @param text 待复制的 URL 文本
 * @return 是否复制成功
 */
function fallbackCopy(text: string): boolean {
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    ta.style.pointerEvents = 'none'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

/**
 * 将给定文本写入系统剪贴板，并通过悬浮弹框与按钮对勾反馈结果。
 * @param text 待复制的 URL 文本
 * @param key 用于标识当前复制按钮的唯一键名
 */
async function copyText(text: string, key = text) {
  let ok = false
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      ok = true
    } catch {
      ok = fallbackCopy(text)
    }
  } else {
    ok = fallbackCopy(text)
  }
  if (ok) {
    err.value = ''
    showCopyToast(t('modals.share.msgCopied'), 'ok', key)
  } else {
    err.value = t('modals.share.errCopyFailed')
    showCopyToast(t('modals.share.errCopyFailed'), 'err')
  }
}

// 注册 Esc 键关闭层级，优先响应本弹窗
useEscapeLayer(() => props.open, () => emit('close'), 90)
// 监听弹窗打开状态，打开时同步可见性并刷新列表，关闭时清理复制反馈定时器
watch(
  () => props.open,
  (val) => {
    if (val) {
      // 重置可见性为父级传入的当前值
      vis.value = props.currentVisibility || 'private'
      // 清空上次的提示文案与复制反馈
      msg.value = ''
      err.value = ''
      clearCopyFeedback()
      // 异步拉取最新分享链接
      void loadLinks()
    } else {
      clearCopyFeedback()
    }
  },
)
onBeforeUnmount(() => {
  clearCopyFeedback()
})
</script>

<template>
  <!-- 分享与可见性主弹窗，挂载到 body 并使用 Transition 动画 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.share.title', { target: targetTypeLabel })">
          <!-- 弹窗标题栏与关闭按钮 -->
          <header>
            <strong>{{ t('modals.share.title', { target: targetTypeLabel }) }}</strong>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>

          <!-- 个人空间隔离说明或团队空间可见性设置面板 -->
          <div v-if="isPersonal" class="personal-iso-box">
            <strong>{{ t('modals.share.personalIsoTitle') }}</strong>
            <p>
              {{ t('modals.share.personalIsoDesc') }}
            </p>
            <!-- 文档在有可写团队空间时提供快捷同步按钮，否则展示提示文案 -->
            <button
              v-if="targetType === 'document' && spaces.hasWritableTeam"
              type="button"
              class="primary sync-jump-btn"
              @click="emit('syncToTeam')"
            >
              <Users :size="14" />
              {{ t('modals.share.syncDocToTeam') }}
            </button>
            <p v-else-if="targetType === 'document'" class="iso-hint">
              {{ t('modals.share.noWritableTeamHint') }}
            </p>
          </div>

          <template v-else>
            <!-- 四档可见性选择卡片网格 -->
            <div class="vis-grid">
              <button
                v-for="opt in visOptions"
                :key="opt.id"
                type="button"
                class="vis-card"
                :class="{ active: vis === opt.id }"
                @click="vis = opt.id"
              >
                <!-- 选项标题与当前生效/英文标签徽章 -->
                <div class="vis-top">
                  <strong>{{ opt.title }}</strong>
                  <span v-if="currentVisibility === opt.id" class="cur-pill">{{ t('modals.share.currentBadge') }}</span>
                  <span v-else class="tag-pill">{{ opt.tag }}</span>
                </div>
                <p>{{ opt.desc }}</p>
              </button>
            </div>
            <!-- 保存可见性操作行 -->
            <div class="row" style="justify-content:flex-end">
              <button type="button" class="primary" @click="saveVisibility()">{{ t('modals.share.saveVisibility') }}</button>
            </div>

            <!-- 公开空间专属访问入口与 LLM/RSS/Atom 订阅地址复制区 -->
            <div v-if="vis === 'public' && publicURL" class="pub-box">
              <p class="muted">{{ t('modals.share.publicUrlsTitle') }}</p>
              <div class="pub-line">
                <code :title="publicURL">{{ publicURL }}</code>
                <span class="line-actions">
                  <a :href="publicURL" target="_blank" rel="noopener noreferrer" class="mini" :title="t('modals.share.openInNewTab')"><ExternalLink :size="12" /></a>
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === publicURL }"
                    :title="copiedKey === publicURL ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === publicURL ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(publicURL)"
                  >
                    <Check v-if="copiedKey === publicURL" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                </span>
              </div>
              <div class="pub-line">
                <code :title="`${publicURL}/llms.txt`">{{ publicURL }}/llms.txt</code>
                <span class="line-actions">
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === `${publicURL}/llms.txt` }"
                    :title="copiedKey === `${publicURL}/llms.txt` ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === `${publicURL}/llms.txt` ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(`${publicURL}/llms.txt`)"
                  >
                    <Check v-if="copiedKey === `${publicURL}/llms.txt`" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                </span>
              </div>
              <div class="pub-line">
                <code :title="`${publicURL}/llms-full.txt`">{{ publicURL }}/llms-full.txt</code>
                <span class="line-actions">
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === `${publicURL}/llms-full.txt` }"
                    :title="copiedKey === `${publicURL}/llms-full.txt` ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === `${publicURL}/llms-full.txt` ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(`${publicURL}/llms-full.txt`)"
                  >
                    <Check v-if="copiedKey === `${publicURL}/llms-full.txt`" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                </span>
              </div>
              <div class="pub-line">
                <code :title="`${publicURL}/rss.xml`">{{ publicURL }}/rss.xml</code>
                <span class="line-actions">
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === `${publicURL}/rss.xml` }"
                    :title="copiedKey === `${publicURL}/rss.xml` ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === `${publicURL}/rss.xml` ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(`${publicURL}/rss.xml`)"
                  >
                    <Check v-if="copiedKey === `${publicURL}/rss.xml`" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                </span>
              </div>
              <div class="pub-line">
                <code :title="`${publicURL}/atom.xml`">{{ publicURL }}/atom.xml</code>
                <span class="line-actions">
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === `${publicURL}/atom.xml` }"
                    :title="copiedKey === `${publicURL}/atom.xml` ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === `${publicURL}/atom.xml` ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(`${publicURL}/atom.xml`)"
                  >
                    <Check v-if="copiedKey === `${publicURL}/atom.xml`" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                </span>
              </div>
            </div>
          </template>

          <!-- 创建新分享链接区块分隔线与标题 -->
          <div class="divider" />
          <p class="muted">{{ t('modals.share.createSectionTitle') }}</p>
          <!-- 允许通过分享页使用 AI 问答选项 -->
          <label class="qa-chk">
            <input v-model="allowAIQA" type="checkbox" />
            {{ t('modals.share.allowAiQa') }}
          </label>
          <!-- 密码、有效期预设与创建按钮工具栏 -->
          <div class="row share-row">
            <input v-model="password" type="password" :placeholder="t('modals.share.passwordPlaceholder')" />
            <select v-model="expiryPreset" class="exp-sel" :aria-label="t('modals.share.expiryAria')">
              <option value="never">{{ t('modals.share.expiry.never') }}</option>
              <option value="24h">{{ t('modals.share.expiry.h24') }}</option>
              <option value="7d">{{ t('modals.share.expiry.d7') }}</option>
              <option value="30d">{{ t('modals.share.expiry.d30') }}</option>
              <option value="custom">{{ t('modals.share.expiry.custom') }}</option>
            </select>
            <button type="button" class="ghost" @click="createShare()">{{ t('modals.share.createButton') }}</button>
          </div>
          <!-- 自定义过期日期时间选择器 -->
          <div v-if="expiryPreset === 'custom'" class="row">
            <input v-model="customExpiresAt" type="datetime-local" :aria-label="t('modals.share.customExpiryAria')" />
          </div>

          <!-- 已有分享链接列表及其状态标签与复制/吊销按钮组 -->
          <div v-if="links.length" class="links">
            <div v-for="item in links" :key="item.id" class="link-row">
              <div class="link-main">
                <code :title="`${origin}${item.share_url}`">{{ `${origin}${item.share_url}` }}</code>
                <div v-if="!item.revoked_at" class="line-actions">
                  <a :href="`${origin}${item.share_url}`" target="_blank" rel="noopener noreferrer" class="mini" :title="t('modals.share.openInNewTab')"><ExternalLink :size="12" /></a>
                  <button
                    type="button"
                    class="mini"
                    :class="{ copied: copiedKey === `${origin}${item.share_url}` }"
                    :title="copiedKey === `${origin}${item.share_url}` ? t('common.actions.copied') : t('common.actions.copy')"
                    :aria-label="copiedKey === `${origin}${item.share_url}` ? t('common.actions.copied') : t('common.actions.copy')"
                    @click="copyText(`${origin}${item.share_url}`)"
                  >
                    <Check v-if="copiedKey === `${origin}${item.share_url}`" :size="12" />
                    <Copy v-else :size="12" />
                  </button>
                  <button type="button" class="mini danger" @click="revoke(item.id)"><Trash2 :size="12" /></button>
                </div>
              </div>
              <div v-if="item.has_password || item.expires_at || item.revoked_at" class="link-meta">
                <span v-if="item.has_password" class="pill">{{ t('modals.share.encryptedBadge') }}</span>
                <span v-if="item.expires_at" class="pill" :class="{ rev: isExpired(item.expires_at) }">
                  {{ isExpired(item.expires_at) ? t('modals.share.expiredBadge') : t('modals.share.expiresUntil', { date: formatDate(item.expires_at) }) }}
                </span>
                <span v-if="item.revoked_at" class="pill rev">{{ t('modals.share.revokedBadge') }}</span>
              </div>
            </div>
          </div>

          <!-- 错误反馈文本 -->
          <p v-if="err" class="err">{{ err }}</p>
          <!-- 成功反馈文本 -->
          <p v-if="msg" class="ok">{{ msg }}</p>
        </div>
      </div>
    </Transition>
  </Teleport>
  <!-- 复制结果悬浮弹框反馈，置于弹窗遮罩之上 -->
  <Teleport to="body">
    <Transition name="sw-toast">
      <div
        v-if="copyToast"
        class="copy-toast"
        :class="copyToast.tone"
        role="status"
        aria-live="polite"
      >
        <Check v-if="copyToast.tone === 'ok'" :size="15" />
        <AlertCircle v-else :size="15" />
        <span>{{ copyToast.text }}</span>
      </div>
    </Transition>
  </Teleport>
  <!-- 敏感信息扫描拦截确认弹窗 -->
  <SecretScanModal
    :open="scanOpen"
    :title="t('modals.share.secretScanTitle')"
    :result="scanResult"
    :allow-bypass="true"
    @close="scanOpen = false"
    @bypass="onBypass"
  />
</template>

<style scoped>
/* 遮罩层与弹窗容器布局 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
.modal { width: min(580px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; box-shadow: var(--shadow-lg); }
/* 头部标题栏与关闭图标按钮 */
header { display: flex; justify-content: space-between; align-items: center; }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 通用表单行、输入控件与有效期下拉框 */
.row { display: flex; gap: 8px; }
.share-row { flex-wrap: wrap; }
.row select, .row input { flex: 1; min-width: 120px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.row .exp-sel { flex: 0 0 auto; min-width: 104px; max-width: 120px; }
.qa-chk { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-muted); }
/* 可见性卡片两列网格与选中高亮态 */
.vis-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
.vis-card { text-align: left; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 10px; padding: 10px; cursor: pointer; display: grid; gap: 4px; }
.vis-card.active { border-color: var(--accent-primary); background: var(--accent-soft); }
.vis-top { display: flex; justify-content: space-between; align-items: center; gap: 6px; font-size: 13px; }
.vis-card p { margin: 0; font-size: 11px; color: var(--text-muted); line-height: 1.4; }
.cur-pill { font-size: 10px; padding: 1px 6px; border-radius: 999px; background: var(--accent-success-soft); color: var(--accent-success); }
.tag-pill { font-size: 10px; color: var(--text-muted); }
/* 公开地址展示盒与已创建分享链接列表 */
.pub-box { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; min-width: 0; }
.pub-line { display: flex; align-items: flex-start; gap: 8px; font-size: 12px; min-width: 0; }
.pub-line code, .link-main code { flex: 1; min-width: 0; white-space: normal; overflow-wrap: anywhere; word-break: break-all; line-height: 1.45; user-select: all; }
.line-actions { display: inline-flex; align-items: center; gap: 4px; flex-shrink: 0; }
.divider { height: 1px; background: var(--border-subtle); }
.links { display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; max-height: 240px; overflow-y: auto; overflow-x: hidden; min-width: 0; }
.link-row { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; padding: 8px 10px; border-radius: 8px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); font-size: 12px; min-width: 0; }
.link-main { display: flex; align-items: flex-start; gap: 8px; min-width: 0; }
.link-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
/* 状态徽章与行内迷你操作按钮 */
.pill { font-size: 11px; background: var(--bg-elevated); padding: 1px 6px; border-radius: 999px; }
.pill.rev { color: var(--accent-danger); }
.mini { display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0; line-height: 1; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 6px; padding: 4px 6px; cursor: pointer; text-decoration: none; }
.mini:hover { background: var(--bg-elevated); }
.mini.copied { color: var(--accent-success); border-color: color-mix(in srgb, var(--accent-success) 45%, transparent); background: var(--accent-success-soft); }
.mini.danger { color: var(--accent-danger); }
.mini.danger:hover { background: var(--accent-danger-soft); border-color: color-mix(in srgb, var(--accent-danger) 35%, transparent); }
/* 主次按钮与辅助提示文本 */
.primary, .ghost { border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
/* 个人空间隔离提示卡片 */
.personal-iso-box { background: var(--accent-soft); border: 1px solid color-mix(in srgb, var(--accent-primary) 30%, transparent); border-radius: 10px; padding: 12px; display: grid; gap: 8px; font-size: 12.5px; }
.personal-iso-box p { margin: 0; color: var(--text-secondary); line-height: 1.5; }
.personal-iso-box .iso-hint { color: var(--text-muted); font-size: 12px; }
.sync-jump-btn { display: inline-flex; align-items: center; justify-content: center; gap: 6px; width: fit-content; }
/* 错误与成功反馈消息 */
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
/* 复制成功/失败顶部悬浮弹框 */
.copy-toast { position: fixed; top: 24px; left: 50%; transform: translateX(-50%); z-index: 120; pointer-events: none; display: inline-flex; align-items: center; gap: 7px; max-width: min(92vw, 360px); padding: 9px 14px; border-radius: 10px; background: var(--bg-surface); border: 1px solid var(--border-subtle); box-shadow: var(--shadow-lg); font-size: 13px; font-weight: 500; color: var(--text-primary); }
.copy-toast.ok { border-color: color-mix(in srgb, var(--accent-success) 40%, transparent); color: var(--accent-success); }
.copy-toast.err { border-color: color-mix(in srgb, var(--accent-danger) 40%, transparent); color: var(--accent-danger); }
.sw-toast-enter-active, .sw-toast-leave-active { transition: opacity 0.18s ease, transform 0.18s ease; }
.sw-toast-enter-from, .sw-toast-leave-to { opacity: 0; transform: translate(-50%, -8px); }
/* 窄屏下可见性卡片改为单列排列 */
@media (max-width: 520px) { .vis-grid { grid-template-columns: 1fr; } }
</style>
