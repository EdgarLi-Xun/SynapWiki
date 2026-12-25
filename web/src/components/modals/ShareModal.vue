<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Copy, ExternalLink, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore } from '../../stores/space'
import SecretScanModal, { type SecretScanResult } from './SecretScanModal.vue'
import { useEscapeLayer } from '../ui/dialog'

type ShareItem = {
  id: string
  token: string
  has_password: boolean
  expires_at: string | null
  revoked_at: string | null
  share_url: string
}

const props = defineProps<{
  open: boolean
  targetType: 'space' | 'document'
  targetId?: string
  spaceSlug?: string
  spaceType?: 'personal' | 'team'
  currentVisibility?: string | null
}>()
const emit = defineEmits<{ close: []; updatedVisibility: [vis: string]; syncToTeam: [] }>()
const spaces = useSpaceStore()
const isPersonal = computed(() => props.spaceType === 'personal')
const origin = window.location.origin

const vis = ref(props.currentVisibility || 'private')
const links = ref<ShareItem[]>([])
const password = ref('')
const allowAIQA = ref(false)
const expiryPreset = ref<'never' | '24h' | '7d' | '30d' | 'custom'>('never')
const customExpiresAt = ref('')
const err = ref('')
const msg = ref('')
const scanOpen = ref(false)
const scanResult = ref<SecretScanResult | null>(null)
const pendingBypass = ref<(() => Promise<void>) | null>(null)

const publicURL = computed(() => (props.spaceSlug ? `${window.location.origin}/p/${props.spaceSlug}` : ''))

const visOptions = [
  { id: 'private', title: '仅自己可见', tag: 'Private', desc: '仅创建者可读写与 AI 检索。' },
  { id: 'internal', title: '团队内可见', tag: 'Internal', desc: '空间成员可见并进入权限隔离检索。' },
  { id: 'link', title: '凭链接访问', tag: 'Link', desc: '持有 /s/{token} 链接及密码可访问。' },
  { id: 'public', title: '公开访问', tag: 'Public', desc: '免登录 SSR 展示并输出 /llms.txt 与 RSS。' },
]

async function loadLinks() {
  if (!props.targetId) return
  try {
    links.value = await api<ShareItem[]>(`/api/v1/share-links?target_type=${props.targetType}&target_id=${props.targetId}`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载分享链接失败'
  }
}

async function saveVisibility(bypassSecretScan = false) {
  if (!props.targetId) return
  err.value = ''
  msg.value = ''
  try {
    if (props.targetType === 'space') {
      await api(`/api/v1/spaces/${props.targetId}`, { method: 'PATCH', body: JSON.stringify({ visibility: vis.value }) })
    } else {
      await api(`/api/v1/documents/${props.targetId}`, {
        method: 'PATCH',
        body: JSON.stringify({ visibility: vis.value, bypass_secret_scan: bypassSecretScan }),
      })
    }
    msg.value = '可见性已更新'
    emit('updatedVisibility', vis.value)
  } catch (e) {
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass.value = () => saveVisibility(true)
      scanOpen.value = true
      return
    }
    err.value = e instanceof ApiClientError ? e.message : '更新可见性失败'
  }
}

function computeExpiresAt(): string | null {
  if (expiryPreset.value === 'never') return null
  if (expiryPreset.value === 'custom') {
    if (!customExpiresAt.value) return null
    const d = new Date(customExpiresAt.value)
    return Number.isNaN(d.getTime()) ? null : d.toISOString()
  }
  const hours = expiryPreset.value === '24h' ? 24 : expiryPreset.value === '7d' ? 24 * 7 : 24 * 30
  return new Date(Date.now() + hours * 3600 * 1000).toISOString()
}

function isExpired(iso: string | null): boolean {
  return Boolean(iso && new Date(iso).getTime() < Date.now())
}

async function createShare(bypassSecretScan = false) {
  if (!props.targetId) return
  err.value = ''
  const expiresAt = computeExpiresAt()
  if (expiryPreset.value === 'custom' && !expiresAt) {
    err.value = '请选择有效的自定义过期时间'
    return
  }
  try {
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
    password.value = ''
    allowAIQA.value = false
    expiryPreset.value = 'never'
    customExpiresAt.value = ''
    await loadLinks()
  } catch (e) {
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass.value = () => createShare(true)
      scanOpen.value = true
      return
    }
    err.value = e instanceof ApiClientError ? e.message : '生成分享链接失败'
  }
}

async function onBypass() {
  const fn = pendingBypass.value
  scanOpen.value = false
  pendingBypass.value = null
  if (fn) await fn()
}

async function revoke(id: string) {
  try {
    await api(`/api/v1/share-links/${id}`, { method: 'DELETE' })
    await loadLinks()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '撤销失败'
  }
}

function copyText(text: string) {
  void navigator.clipboard?.writeText(text).then(() => {
    msg.value = '已复制到剪贴板'
  })
}

useEscapeLayer(() => props.open, () => emit('close'), 90)
watch(
  () => props.open,
  (val) => {
    if (val) {
      vis.value = props.currentVisibility || 'private'
      msg.value = ''
      err.value = ''
      void loadLinks()
    }
  },
)
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" :aria-label="`可见性与分享（${targetType === 'space' ? '空间' : '文档'}）`">
          <header>
            <strong>可见性与分享（{{ targetType === 'space' ? '空间' : '文档' }}）</strong>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>

          <div v-if="isPersonal" class="personal-iso-box">
            <strong>个人私有空间严格隔离</strong>
            <p>
              个人空间内的内容仅本人可见（管理员亦不可越权读取），直接调整为「团队内可见」或「公开访问」不会对他人开放。
            </p>
            <button
              v-if="targetType === 'document' && spaces.hasWritableTeam"
              type="button"
              class="primary sync-jump-btn"
              @click="emit('syncToTeam')"
            >
              <Users :size="14" />
              同步此文档到团队空间可见
            </button>
            <p v-else-if="targetType === 'document'" class="iso-hint">
              当前暂无可写入的团队空间，创建或加入团队空间后可同步到团队可见。
            </p>
          </div>

          <template v-else>
            <div class="vis-grid">
              <button
                v-for="opt in visOptions"
                :key="opt.id"
                type="button"
                class="vis-card"
                :class="{ active: vis === opt.id }"
                @click="vis = opt.id"
              >
                <div class="vis-top">
                  <strong>{{ opt.title }}</strong>
                  <span v-if="currentVisibility === opt.id" class="cur-pill">当前</span>
                  <span v-else class="tag-pill">{{ opt.tag }}</span>
                </div>
                <p>{{ opt.desc }}</p>
              </button>
            </div>
            <div class="row" style="justify-content:flex-end">
              <button type="button" class="primary" @click="saveVisibility()">保存可见性</button>
            </div>

            <div v-if="vis === 'public' && publicURL" class="pub-box">
              <p class="muted">公开站与 AI 索引地址：</p>
              <div class="pub-line">
                <code>{{ publicURL }}</code>
                <a :href="publicURL" target="_blank" rel="noopener noreferrer" class="mini" title="新标签打开"><ExternalLink :size="12" /></a>
                <button type="button" class="mini" @click="copyText(publicURL)"><Copy :size="12" /></button>
              </div>
              <div class="pub-line"><code>{{ publicURL }}/llms.txt</code><button type="button" class="mini" @click="copyText(`${publicURL}/llms.txt`)"><Copy :size="12" /></button></div>
              <div class="pub-line"><code>{{ publicURL }}/llms-full.txt</code><button type="button" class="mini" @click="copyText(`${publicURL}/llms-full.txt`)"><Copy :size="12" /></button></div>
              <div class="pub-line"><code>{{ publicURL }}/rss.xml</code><button type="button" class="mini" @click="copyText(`${publicURL}/rss.xml`)"><Copy :size="12" /></button></div>
              <div class="pub-line"><code>{{ publicURL }}/atom.xml</code><button type="button" class="mini" @click="copyText(`${publicURL}/atom.xml`)"><Copy :size="12" /></button></div>
            </div>
          </template>

          <div class="divider" />
          <p class="muted">生成临时/加密分享链接：</p>
          <label class="qa-chk">
            <input v-model="allowAIQA" type="checkbox" />
            允许访客使用匿名 AI 问答（默认关闭；启用后自动应用 IP 限流 10 次/分 与每日 Token 熔断）
          </label>
          <div class="row share-row">
            <input v-model="password" type="password" placeholder="可选访问密码" />
            <select v-model="expiryPreset" class="exp-sel" aria-label="分享有效期">
              <option value="never">永久有效</option>
              <option value="24h">24 小时</option>
              <option value="7d">7 天</option>
              <option value="30d">30 天</option>
              <option value="custom">自定义时间</option>
            </select>
            <button type="button" class="ghost" @click="createShare()">生成链接</button>
          </div>
          <div v-if="expiryPreset === 'custom'" class="row">
            <input v-model="customExpiresAt" type="datetime-local" aria-label="自定义过期时间" />
          </div>

          <div class="links">
            <div v-for="item in links" :key="item.id" class="link-row">
              <code>{{ item.share_url }}</code>
              <span v-if="item.has_password" class="pill">加密</span>
              <span v-if="item.expires_at" class="pill" :class="{ rev: isExpired(item.expires_at) }">
                {{ isExpired(item.expires_at) ? '已过期' : `${new Date(item.expires_at).toLocaleDateString()} 止` }}
              </span>
              <span v-if="item.revoked_at" class="pill rev">已撤销</span>
              <button v-if="!item.revoked_at" type="button" class="mini" @click="copyText(`${origin}${item.share_url}`)"><Copy :size="12" /></button>
              <button v-if="!item.revoked_at" type="button" class="mini danger" @click="revoke(item.id)"><Trash2 :size="12" /></button>
            </div>
          </div>

          <p v-if="err" class="err">{{ err }}</p>
          <p v-if="msg" class="ok">{{ msg }}</p>
        </div>
      </div>
    </Transition>
  </Teleport>
  <SecretScanModal
    :open="scanOpen"
    title="公开/分享前检测到敏感凭证"
    :result="scanResult"
    :allow-bypass="true"
    @close="scanOpen = false"
    @bypass="onBypass"
  />
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
.modal { width: min(520px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 10px; box-shadow: var(--shadow-lg); }
header { display: flex; justify-content: space-between; align-items: center; }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.row { display: flex; gap: 8px; }
.share-row { flex-wrap: wrap; }
.row select, .row input { flex: 1; min-width: 120px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.row .exp-sel { flex: 0 0 auto; min-width: 104px; max-width: 120px; }
.qa-chk { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-muted); }
.vis-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
.vis-card { text-align: left; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 10px; padding: 10px; cursor: pointer; display: grid; gap: 4px; }
.vis-card.active { border-color: var(--accent-primary); background: var(--accent-soft); }
.vis-top { display: flex; justify-content: space-between; align-items: center; gap: 6px; font-size: 13px; }
.vis-card p { margin: 0; font-size: 11px; color: var(--text-muted); line-height: 1.4; }
.cur-pill { font-size: 10px; padding: 1px 6px; border-radius: 999px; background: var(--accent-success-soft); color: var(--accent-success); }
.tag-pill { font-size: 10px; color: var(--text-muted); }
.pub-box { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; display: grid; gap: 6px; }
.pub-line, .link-row { display: flex; align-items: center; gap: 6px; font-size: 12px; }
.pub-line code, .link-row code { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.divider { height: 1px; background: var(--border-subtle); }
.links { display: grid; gap: 6px; max-height: 180px; overflow: auto; }
.pill { font-size: 11px; background: var(--bg-elevated); padding: 1px 6px; border-radius: 999px; }
.pill.rev { color: var(--accent-danger); }
.mini { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 6px; cursor: pointer; }
.mini:hover { background: var(--bg-elevated); }
.mini.danger { color: var(--accent-danger); }
.mini.danger:hover { background: var(--accent-danger-soft); border-color: color-mix(in srgb, var(--accent-danger) 35%, transparent); }
.primary, .ghost { border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.personal-iso-box { background: var(--accent-soft); border: 1px solid color-mix(in srgb, var(--accent-primary) 30%, transparent); border-radius: 10px; padding: 12px; display: grid; gap: 8px; font-size: 12.5px; }
.personal-iso-box p { margin: 0; color: var(--text-secondary); line-height: 1.5; }
.personal-iso-box .iso-hint { color: var(--text-muted); font-size: 12px; }
.sync-jump-btn { display: inline-flex; align-items: center; justify-content: center; gap: 6px; width: fit-content; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
@media (max-width: 520px) { .vis-grid { grid-template-columns: 1fr; } }
</style>
