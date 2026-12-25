<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Archive, Download, RefreshCw } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useAuthStore } from '../../stores/auth'

type BackupRecord = {
  id: string
  backup_type: string
  trigger_mode: string
  status: 'pending' | 'running' | 'ready' | 'failed'
  include_vectors: boolean
  schema_version: number
  storage_key: string | null
  size_bytes: number
  sha256_checksum: string | null
  error_message: string | null
  created_at: string
  completed_at: string | null
}

const auth = useAuthStore()
const items = ref<BackupRecord[]>([])
const includeVectors = ref(false)
const includeReadableMD = ref(true)
const loading = ref(false)
const busy = ref(false)
const err = ref('')
const notice = ref('')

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
    items.value = await api<BackupRecord[]>('/api/v1/backups')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载备份记录失败'
  } finally {
    loading.value = false
  }
}

async function triggerBackup() {
  busy.value = true
  err.value = ''
  notice.value = ''
  try {
    await api('/api/v1/backups', {
      method: 'POST',
      body: JSON.stringify({
        include_vectors: includeVectors.value,
        include_readable_md: includeReadableMD.value,
      }),
    })
    notice.value = '全量流式备份任务已入队，请稍后刷新查看完成状态。'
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

onMounted(() => void load())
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
        <label class="chk"><input v-model="includeReadableMD" type="checkbox" /> 附带可读 Markdown 镜像（<code>readable_md/</code>）</label>
        <label class="chk"><input v-model="includeVectors" type="checkbox" /> 包含向量分块表（体积较大，默认关闭，恢复后会自动重建）</label>
        <div>
          <button type="button" class="primary" :disabled="busy" @click="triggerBackup">
            <Archive :size="14" />
            {{ busy ? '入队中…' : '立即触发全量备份' }}
          </button>
        </div>
      </section>

      <div v-if="loading" class="muted">加载中…</div>
      <div v-else-if="!items.length" class="card muted">暂无备份记录。</div>
      <div v-else class="list">
        <article v-for="rec in items" :key="rec.id" class="card row">
          <div>
            <strong>{{ rec.storage_key || rec.id }}</strong>
            <span class="pill" :class="rec.status">{{ rec.status }}</span>
            <p class="meta">
              Schema v{{ rec.schema_version }} · {{ formatBytes(rec.size_bytes) }} ·
              {{ new Date(rec.created_at).toLocaleString() }}
              <template v-if="rec.include_vectors"> · 含向量</template>
            </p>
            <p v-if="rec.sha256_checksum" class="meta"><code>SHA-256: {{ rec.sha256_checksum }}</code></p>
            <p v-if="rec.error_message" class="err-inline">{{ rec.error_message }}</p>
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
.list { display: grid; gap: 10px; }
.meta { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.err-inline { margin: 6px 0 0; font-size: 12px; color: #f87171; }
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