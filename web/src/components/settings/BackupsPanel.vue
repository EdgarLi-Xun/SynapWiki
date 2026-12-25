<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Archive, Download, RefreshCw } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'
import { useSpaceStore } from '../../stores/space'

type BackupRecord = {
  id: string
  backup_type: string
  scope_space_id?: string | null
  trigger_mode: string
  status: 'pending' | 'running' | 'ready' | 'failed'
  include_vectors: boolean
  is_encrypted: boolean
  schema_version: number
  storage_key: string | null
  size_bytes: number
  sha256_checksum: string | null
  error_message: string | null
  created_at: string
  completed_at: string | null
}

const auth = useAuthStore()
const spaces = useSpaceStore()
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])
const items = ref<BackupRecord[]>([])
const backupType = ref<'full' | 'space' | 'pre_restore_snapshot'>('full')
const scopeSpaceId = ref('')
const includeVectors = ref(false)
const includeReadableMD = ref(true)
const loading = ref(false)
const busy = ref(false)
const err = ref('')
const notice = ref('')
const policy = ref({
  enabled: false,
  interval_hours: 24,
  retention_count: 7,
  include_vectors: false,
  remote_type: 'none' as 'none' | 'webdav' | 's3',
  remote_endpoint: '',
  remote_bucket: '',
  remote_region: 'us-east-1',
  remote_access_key: '',
  remote_secret_key: '',
  encrypt_passphrase: '',
})
const hasRemoteSecret = ref(false)
const hasEncryptPass = ref(false)
const mergeFile = ref<File | null>(null)
const mergePass = ref('')
const mergeBusy = ref(false)

function onMergeFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  mergeFile.value = input.files?.[0] ?? null
}

async function importSpaceArchive() {
  if (!mergeFile.value) {
    err.value = '请先选择单空间备份包 (.sw-backup.tar.gz 或 .enc)'
    return
  }
  mergeBusy.value = true
  err.value = ''
  notice.value = ''
  try {
    const form = new FormData()
    form.append('file', mergeFile.value)
    if (mergePass.value) form.append('passphrase', mergePass.value)
    const res = await api<{ space_name: string; documents_imported: number; assets_imported: number; roadmaps_imported: number }>('/api/v1/backups/import-space', {
      method: 'POST',
      body: form,
    })
    mergeFile.value = null
    mergePass.value = ''
    notice.value = `已合并导入「${res.space_name}」：文档 ${res.documents_imported} 篇、附件 ${res.assets_imported} 个、路线图 ${res.roadmaps_imported} 条（默认降级为内部草稿并已入队重建向量）。`
    await spaces.load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '合并导入失败'
  } finally {
    mergeBusy.value = false
  }
}

function formatBytes(n: number) {
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

async function load() {
  if (!auth.isAdmin) return
  loading.value = true
  err.value = ''
  try {
    const [list, pol] = await Promise.all([
      api<BackupRecord[]>('/api/v1/backups'),
      api<{ policy: typeof policy.value; has_remote_secret: boolean; has_encrypt_pass: boolean }>('/api/v1/backups/policy'),
    ])
    items.value = list
    policy.value = { ...policy.value, ...pol.policy, remote_secret_key: '', encrypt_passphrase: '' }
    hasRemoteSecret.value = pol.has_remote_secret
    hasEncryptPass.value = pol.has_encrypt_pass
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载备份记录失败'
  } finally {
    loading.value = false
  }
}

async function savePolicy() {
  err.value = ''
  notice.value = ''
  try {
    await api('/api/v1/backups/policy', { method: 'PUT', body: JSON.stringify(policy.value) })
    notice.value = '定时 / 加密 / 异地备份策略已保存'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '保存备份策略失败'
  }
}

function backupTypeLabel(t: string) {
  if (t === 'space') return '单空间'
  if (t === 'pre_restore_snapshot') return '恢复前快照'
  return '全量'
}

async function triggerBackup() {
  if (backupType.value === 'space' && !scopeSpaceId.value) {
    err.value = '请选择需要备份的目标空间'
    return
  }
  busy.value = true
  err.value = ''
  notice.value = ''
  try {
    await api('/api/v1/backups', {
      method: 'POST',
      body: JSON.stringify({
        backup_type: backupType.value,
        scope_space_id: backupType.value === 'space' ? scopeSpaceId.value : undefined,
        include_vectors: includeVectors.value,
        include_readable_md: includeReadableMD.value,
      }),
    })
    notice.value = '备份任务已入队，请稍后刷新查看完成状态。'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '触发备份失败'
  } finally {
    busy.value = false
  }
}

async function download(rec: BackupRecord, retry = true) {
  err.value = ''
  try {
    const res = await fetch(`/api/v1/backups/${rec.id}/download`, { credentials: 'include' })
    if (res.status === 401 && retry) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        await download(rec, false)
        return
      }
    }
    if (!res.ok) {
      err.value = `下载失败 (${res.status})`
      return
    }
    const blob = await res.blob()
    const href = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = href
    a.download = rec.storage_key || `${rec.id}.sw-backup.tar.gz`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(href)
  } catch (e) {
    err.value = e instanceof Error ? e.message : '下载失败'
  }
}

onMounted(async () => {
  await spaces.load().catch(() => {})
  if (!scopeSpaceId.value && spaces.currentId) {
    scopeSpaceId.value = spaces.currentId
  }
  await load()
})
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>系统备份与恢复</h1>
        <p class="muted">流式导出数据库 NDJSON、附件 <code>assets/</code> 与校验清单 <code>manifest.json</code> 为 <code>.sw-backup.tar.gz</code>。默认跳过向量列与队列运行表，迁入全新实例后可通过 <code>/setup</code> 一键恢复并自动重建向量。</p>
      </div>
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="load">
        <RefreshCw :size="14" />
        刷新
      </button>
    </div>

    <p v-if="!auth.isAdmin" class="info-banner">仅管理员可执行系统全量备份与下载。</p>
    <template v-else>
      <p v-if="err" class="err-banner">{{ err }}</p>
      <p v-if="notice" class="ok-banner">{{ notice }}</p>

      <section class="card">
        <div class="pol-grid">
          <label>备份范围
            <select v-model="backupType">
              <option value="full">全量实例备份</option>
              <option value="space">仅单空间备份</option>
              <option value="pre_restore_snapshot">恢复前安全快照</option>
            </select>
          </label>
          <label v-if="backupType === 'space'">目标空间
            <select v-model="scopeSpaceId">
              <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
            </select>
          </label>
        </div>
        <label class="chk"><input v-model="includeReadableMD" type="checkbox" /> 附带可读 Markdown 镜像（<code>readable_md/</code>）</label>
        <label class="chk"><input v-model="includeVectors" type="checkbox" /> 包含向量分块表（体积较大，默认关闭，恢复后会自动重建）</label>
        <div>
          <button type="button" class="primary" :disabled="busy" @click="triggerBackup">
            <Archive :size="14" />
            {{ busy ? '入队中…' : '立即触发备份' }}
          </button>
        </div>
      </section>

      <section class="card">
        <strong>合并导入单空间迁移包（向当前实例安全追加）</strong>
        <p class="muted">导入时自动重映射空间、文档、附件与路线图 UUID，文档默认置为团队内部草稿防止误公开，并入队后台重建向量索引。</p>
        <div class="pol-grid">
          <label>选择单空间备份包（.sw-backup.tar.gz / .enc）<input type="file" accept=".gz,.tar.gz,.enc" @change="onMergeFileChange" /></label>
          <label>解密口令（加密包必填）<input v-model="mergePass" type="password" placeholder="明文包留空" /></label>
        </div>
        <div>
          <button type="button" class="ghost" :disabled="mergeBusy" @click="importSpaceArchive">
            {{ mergeBusy ? '合并导入中…' : '合并导入空间' }}
          </button>
        </div>
      </section>

      <section class="card">
        <strong>定时 / 加密 / 异地推送策略（S3 · MinIO · R2 · WebDAV）</strong>
        <label class="chk"><input v-model="policy.enabled" type="checkbox" /> 启用定时自动备份与保留份数轮转</label>
        <div class="pol-grid">
          <label>备份间隔（小时）<input v-model.number="policy.interval_hours" type="number" min="1" max="720" /></label>
          <label>保留份数<input v-model.number="policy.retention_count" type="number" min="1" max="100" /></label>
          <label>加密口令（AES-256-GCM，{{ hasEncryptPass ? '已设置，留空保留' : '留空不加密' }}）<input v-model="policy.encrypt_passphrase" type="password" placeholder="可选备份加密密码" /></label>
          <label>异地目标
            <select v-model="policy.remote_type">
              <option value="none">仅本地磁盘</option>
              <option value="webdav">WebDAV</option>
              <option value="s3">S3 / MinIO / R2 / OSS</option>
            </select>
          </label>
          <template v-if="policy.remote_type !== 'none'">
            <label>Endpoint URL<input v-model="policy.remote_endpoint" placeholder="https://s3.example.com" /></label>
            <label v-if="policy.remote_type === 's3'">Bucket<input v-model="policy.remote_bucket" placeholder="synapwiki-backups" /></label>
            <label v-if="policy.remote_type === 's3'">Region<input v-model="policy.remote_region" placeholder="us-east-1" /></label>
            <label>Access Key / 用户名<input v-model="policy.remote_access_key" /></label>
            <label>Secret Key / 密码（{{ hasRemoteSecret ? '已保存，留空保留' : '必填' }}）<input v-model="policy.remote_secret_key" type="password" /></label>
          </template>
        </div>
        <div><button type="button" class="ghost" @click="savePolicy">保存备份策略</button></div>
      </section>

      <div v-if="loading" class="muted">加载中…</div>
      <div v-else-if="!items.length" class="card muted">暂无备份记录。</div>
      <div v-else class="list">
        <article v-for="rec in items" :key="rec.id" class="card row">
          <div>
            <strong>{{ rec.storage_key || rec.id }}</strong>
            <span class="pill">{{ backupTypeLabel(rec.backup_type) }}</span>
            <span class="pill" :class="rec.status">{{ rec.status }}</span>
            <p class="meta">
              Schema v{{ rec.schema_version }} · {{ formatBytes(rec.size_bytes) }} ·
              {{ new Date(rec.created_at).toLocaleString() }}
              <template v-if="rec.include_vectors"> · 含向量</template>
              <template v-if="rec.is_encrypted"> · AES-256-GCM 加密</template>
            </p>
            <p v-if="rec.sha256_checksum" class="meta"><code>SHA-256: {{ rec.sha256_checksum }}</code></p>
            <p v-if="rec.error_message" :class="rec.status === 'ready' ? 'warn-inline' : 'err-inline'">{{ rec.error_message }}</p>
          </div>
          <button v-if="rec.status === 'ready'" type="button" class="ghost" @click="download(rec)">
            <Download :size="14" />
            下载
          </button>
        </article>
      </div>
    </template>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .row { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
.chk { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; }
.pol-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; }
.pol-grid label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
.pol-grid input, .pol-grid select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 13px; }
.list { display: grid; gap: 10px; }
.meta { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.err-inline { margin: 6px 0 0; font-size: 12px; color: #f87171; }
.warn-inline { margin: 6px 0 0; font-size: 12px; color: var(--accent-warning); }
.pill { margin-left: 8px; font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); }
.pill.ready { color: var(--accent-success); }
.pill.failed { color: #f87171; }
.pill.running, .pill.pending { color: var(--accent-warning); }
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
</style>