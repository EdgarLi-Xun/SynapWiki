<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Copy, Trash2, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import SecretScanModal, { type SecretScanResult } from './SecretScanModal.vue'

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
  currentVisibility?: string | null
}>()
const emit = defineEmits<{ close: []; updatedVisibility: [vis: string] }>()
const origin = window.location.origin

const vis = ref(props.currentVisibility || 'private')
const links = ref<ShareItem[]>([])
const password = ref('')
const err = ref('')
const msg = ref('')
const scanOpen = ref(false)
const scanResult = ref<SecretScanResult | null>(null)
const pendingBypass = ref<(() => Promise<void>) | null>(null)

const publicURL = computed(() => (props.spaceSlug ? `${window.location.origin}/p/${props.spaceSlug}` : ''))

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

async function createShare(bypassSecretScan = false) {
  if (!props.targetId) return
  err.value = ''
  try {
    await api('/api/v1/share-links', {
      method: 'POST',
      body: JSON.stringify({
        target_type: props.targetType,
        target_id: props.targetId,
        password: password.value.trim(),
        allow_ai_qa: false,
        bypass_secret_scan: bypassSecretScan,
      }),
    })
    password.value = ''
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
    <div v-if="open" class="mask" @click.self="emit('close')">
      <div class="modal">
        <header>
          <strong>可见性与分享（{{ targetType === 'space' ? '空间' : '文档' }}）</strong>
          <button type="button" class="icon" @click="emit('close')"><X :size="16" /></button>
        </header>

        <div class="row">
          <select v-model="vis">
            <option value="private">仅自己可见 (Private)</option>
            <option value="internal">团队内可见 (Internal)</option>
            <option value="link">凭链接访问 (Link)</option>
            <option value="public">公开访问 (Public)</option>
          </select>
          <button type="button" class="primary" @click="saveVisibility()">保存</button>
        </div>

        <div v-if="vis === 'public' && publicURL" class="pub-box">
          <p class="muted">公开站与 AI 索引地址：</p>
          <div class="pub-line"><code>{{ publicURL }}</code><button type="button" class="mini" @click="copyText(publicURL)"><Copy :size="12" /></button></div>
          <div class="pub-line"><code>{{ publicURL }}/llms.txt</code><button type="button" class="mini" @click="copyText(`${publicURL}/llms.txt`)"><Copy :size="12" /></button></div>
          <div class="pub-line"><code>{{ publicURL }}/llms-full.txt</code><button type="button" class="mini" @click="copyText(`${publicURL}/llms-full.txt`)"><Copy :size="12" /></button></div>
          <div class="pub-line"><code>{{ publicURL }}/rss.xml</code><button type="button" class="mini" @click="copyText(`${publicURL}/rss.xml`)"><Copy :size="12" /></button></div>
          <div class="pub-line"><code>{{ publicURL }}/atom.xml</code><button type="button" class="mini" @click="copyText(`${publicURL}/atom.xml`)"><Copy :size="12" /></button></div>
        </div>

        <div class="divider" />
        <p class="muted">生成临时/加密分享链接（默认关闭匿名 AI 问答）：</p>
        <div class="row">
          <input v-model="password" type="password" placeholder="可选访问密码" />
          <button type="button" class="ghost" @click="createShare()">生成链接</button>
        </div>

        <div class="links">
          <div v-for="item in links" :key="item.id" class="link-row">
            <code>{{ item.share_url }}</code>
            <span v-if="item.has_password" class="pill">加密</span>
            <span v-if="item.revoked_at" class="pill rev">已撤销</span>
            <button v-if="!item.revoked_at" type="button" class="mini" @click="copyText(`${origin}${item.share_url}`)"><Copy :size="12" /></button>
            <button v-if="!item.revoked_at" type="button" class="mini danger" @click="revoke(item.id)"><Trash2 :size="12" /></button>
          </div>
        </div>

        <p v-if="err" class="err">{{ err }}</p>
        <p v-if="msg" class="ok">{{ msg }}</p>
      </div>
    </div>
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
.mask { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.55); z-index: 90; display: grid; place-items: center; }
.modal { width: min(520px, 92vw); background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 18px; display: grid; gap: 10px; }
header { display: flex; justify-content: space-between; align-items: center; }
.icon { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
.row { display: flex; gap: 8px; }
.row select, .row input { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.pub-box { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; display: grid; gap: 6px; }
.pub-line, .link-row { display: flex; align-items: center; gap: 6px; font-size: 12px; }
.pub-line code, .link-row code { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.divider { height: 1px; background: var(--border-subtle); }
.links { display: grid; gap: 6px; max-height: 180px; overflow: auto; }
.pill { font-size: 11px; background: var(--bg-elevated); padding: 1px 6px; border-radius: 999px; }
.pill.rev { color: #f87171; }
.mini { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 6px; cursor: pointer; }
.mini.danger { color: #f87171; }
.primary, .ghost { border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: #f87171; font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
</style>
