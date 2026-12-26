<script setup lang="ts">
/**
 * 组件职责：设置页「备份与恢复」管理面板（仅管理员可执行备份与策略配置），
 * 支持手动触发全量/空间/快照/增量备份、合并导入空间归档、自动与远端备份策略配置，
 * 以及历史备份列表的校验和下载。
 */
// 引入 Vue 计算属性、挂载钩子与响应式引用。
import { computed, onMounted, ref } from 'vue'
// 引入国际化翻译 Hook。
import { useI18n } from 'vue-i18n'
// 引入面板操作所需的 lucide 图标组件。
import { Archive, Download, RefreshCw } from 'lucide-vue-next'
// 引入统一 API 请求封装与自定义错误类。
import { api, ApiClientError } from '../../lib/api'
// 引入统一日期时间格式化工具。
import { formatDateTime } from '../../i18n'
// 引入用户认证与角色状态 Store。
import { useAuthStore } from '../../stores/auth'
// 引入空间列表与当前空间状态 Store。
import { useSpaceStore } from '../../stores/space'

/**
 * 备份任务记录结构。
 */
type BackupRecord = {
  /** 备份记录唯一 ID。 */
  id: string
  /** 备份类型（full/space/incremental/pre_restore_snapshot）。 */
  backup_type: string
  /** 空间级备份的目标空间 ID（非空间备份为空）。 */
  scope_space_id?: string | null
  /** 触发方式（手动或定时策略）。 */
  trigger_mode: string
  /** 任务状态：pending 等待中、running 执行中、ready 已就绪、failed 失败。 */
  status: 'pending' | 'running' | 'ready' | 'failed'
  /** 是否包含向量索引数据。 */
  include_vectors: boolean
  /** 归档文件是否已加密。 */
  is_encrypted: boolean
  /** 归档包 Schema 版本号。 */
  schema_version: number
  /** 存储对象键名或文件名。 */
  storage_key: string | null
  /** 归档文件字节大小。 */
  size_bytes: number
  /** 归档文件 SHA-256 校验和。 */
  sha256_checksum: string | null
  /** 任务失败或告警附带说明。 */
  error_message: string | null
  /** 任务创建时间（ISO 字符串）。 */
  created_at: string
  /** 任务完成时间（未完成为 null）。 */
  completed_at: string | null
}

// 获取国际化翻译函数。
const { t } = useI18n()
// 获取认证状态 Store 实例（校验管理员权限）。
const auth = useAuthStore()
// 获取空间状态 Store 实例。
const spaces = useSpaceStore()
// 合并个人空间与团队空间列表，供空间级备份下拉框选择。
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])
// 历史备份记录列表。
const items = ref<BackupRecord[]>([])
// 手动触发的备份类型选项。
const backupType = ref<'full' | 'space' | 'pre_restore_snapshot'>('full')
// 空间级备份所选目标空间 ID。
const scopeSpaceId = ref('')
// 是否在备份包中包含向量索引数据。
const includeVectors = ref(false)
// 是否在备份包中包含可读 Markdown 目录。
const includeReadableMD = ref(true)
// 列表与策略加载中状态标记。
const loading = ref(false)
// 手动备份或增量备份提交中状态标记。
const busy = ref(false)
// 当前面板错误提示文案。
const err = ref('')
// 当前面板成功/状态提示文案。
const notice = ref('')
// 自动备份与远端存储策略表单对象。
const policy = ref({
  /** 是否启用定时自动备份。 */
  enabled: false,
  /** 自动备份执行间隔（小时）。 */
  interval_hours: 24,
  /** 本地备份保留份数上限。 */
  retention_count: 7,
  /** 自动备份是否包含向量索引。 */
  include_vectors: false,
  /** 远端存储类型：none 不启用、webdav、s3。 */
  remote_type: 'none' as 'none' | 'webdav' | 's3',
  /** 远端存储 Endpoint URL。 */
  remote_endpoint: '',
  /** S3 兼容存储桶名称。 */
  remote_bucket: '',
  /** S3 兼容存储区域。 */
  remote_region: 'us-east-1',
  /** 远端存储 Access Key。 */
  remote_access_key: '',
  /** 远端存储 Secret Key（仅保存时提交，不回显旧值）。 */
  remote_secret_key: '',
  /** 归档加密口令（仅保存时提交，不回显旧值）。 */
  encrypt_passphrase: '',
})
// 后端是否已保存远端 Secret Key。
const hasRemoteSecret = ref(false)
// 后端是否已配置归档加密口令。
const hasEncryptPass = ref(false)
// 待合并导入的空间备份文件。
const mergeFile = ref<File | null>(null)
// 待合并备份文件解密口令。
const mergePass = ref('')
// 导入合并空间请求进行中标记。
const mergeBusy = ref(false)

/**
 * 监听导入文件选择变化并保存首个选中文件。
 * @param event 文件输入框 change 事件
 */
function onMergeFileChange(event: Event) {
  // 将事件目标断言为文件输入元素。
  const input = event.target as HTMLInputElement
  // 记录选中的首个文件，清空选择时置 null。
  mergeFile.value = input.files?.[0] ?? null
}

/**
 * 上传并合并导入外部空间备份归档文件。
 */
async function importSpaceArchive() {
  // 未选择文件时给出提示并中止请求。
  if (!mergeFile.value) {
    err.value = t('settings.backups.notices.selectMergeFile')
    return
  }
  // 锁定按钮并清空此前状态消息。
  mergeBusy.value = true
  err.value = ''
  notice.value = ''
  try {
    // 构建多部分表单对象承载文件与可选口令。
    const form = new FormData()
    form.append('file', mergeFile.value)
    if (mergePass.value) form.append('passphrase', mergePass.value)
    // 调用导入接口并返回导入资源统计。
    const res = await api<{ space_name: string; documents_imported: number; assets_imported: number; roadmaps_imported: number }>('/api/v1/backups/import-space', {
      method: 'POST',
      body: form,
    })
    // 清空已导入文件与口令草稿。
    mergeFile.value = null
    mergePass.value = ''
    // 展示导入成功详情通知。
    notice.value = t('settings.backups.notices.mergeSuccess', {
      space: res.space_name,
      docs: res.documents_imported,
      assets: res.assets_imported,
      roadmaps: res.roadmaps_imported,
    })
    // 重新加载空间列表以展示新导入空间。
    await spaces.load()
  } catch (e) {
    // 区分业务 API 错误与其他异常并写入错误横幅。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.mergeFailed')
  } finally {
    // 无论成败均解锁导入按钮。
    mergeBusy.value = false
  }
}

/**
 * 将字节数格式化为可读的文件大小字符串。
 * @param n 文件字节数
 */
function formatBytes(n: number) {
  // 0 或空值直接返回 0 B。
  if (!n) return '0 B'
  // 单位递增序列。
  const units = ['B', 'KB', 'MB', 'GB']
  // 初始化单位下标与数值。
  let i = 0
  let v = n
  // 按 1024 进制逐级换算单位。
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  // B 单位保留整数，其余单位保留一位小数。
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

/**
 * 并发加载备份历史列表及自动备份策略配置。
 */
async function load() {
  // 非管理员不请求备份管理接口。
  if (!auth.isAdmin) return
  // 开启加载态并清空错误提示。
  loading.value = true
  err.value = ''
  try {
    // 并发获取备份记录列表与当前策略。
    const [list, pol] = await Promise.all([
      api<BackupRecord[]>('/api/v1/backups'),
      api<{ policy: typeof policy.value; has_remote_secret: boolean; has_encrypt_pass: boolean }>('/api/v1/backups/policy'),
    ])
    // 更新备份列表数据。
    items.value = list
    // 合并服务端策略，同时重置敏感口令输入框为空以免覆盖误传。
    policy.value = { ...policy.value, ...pol.policy, remote_secret_key: '', encrypt_passphrase: '' }
    // 记录远端密钥和加密口令是否已在服务端保存。
    hasRemoteSecret.value = pol.has_remote_secret
    hasEncryptPass.value = pol.has_encrypt_pass
  } catch (e) {
    // 写入加载失败提示信息。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.loadFailed')
  } finally {
    // 复位加载状态。
    loading.value = false
  }
}

/**
 * 保存自动备份及远端存储策略并刷新回显状态。
 */
async function savePolicy() {
  // 提交前清空提示横幅。
  err.value = ''
  notice.value = ''
  try {
    // 调用策略更新接口持久化表单配置。
    await api('/api/v1/backups/policy', { method: 'PUT', body: JSON.stringify(policy.value) })
    // 展示保存成功提示并重新加载最新状态。
    notice.value = t('settings.backups.notices.policySaved')
    await load()
  } catch (e) {
    // 写入策略保存失败提示。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.policySaveFailed')
  }
}

/**
 * 将备份类型键名转换为本地化标签。
 * @param type 备份类型代码
 */
function backupTypeLabel(type: string) {
  // 匹配空间级备份文案。
  if (type === 'space') return t('settings.backups.types.space')
  // 匹配增量备份文案。
  if (type === 'incremental') return t('settings.backups.types.incremental')
  // 匹配恢复前快照文案。
  if (type === 'pre_restore_snapshot') return t('settings.backups.types.pre_restore_snapshot')
  // 默认按全量备份展示。
  return t('settings.backups.types.full')
}

/**
 * 将备份任务状态枚举转换为本地化标签。
 * @param status 任务状态值
 */
function backupStatusLabel(status: BackupRecord['status']) {
  // 通过国际化命名空间查取对应状态文本。
  return t(`settings.backups.statuses.${status}`)
}

// 当前正在执行完整性校验的备份记录 ID（null 表示空闲）。
const verifyingId = ref<string | null>(null)

/**
 * 触发一次增量备份任务并刷新列表。
 */
async function triggerIncremental() {
  // 锁定触发按钮并清空提示。
  busy.value = true
  err.value = ''
  notice.value = ''
  try {
    // 调用增量备份接口。
    await api('/api/v1/backups/incremental', { method: 'POST' })
    // 提示完成并刷新列表。
    notice.value = t('settings.backups.notices.incrementalDone')
    await load()
  } catch (e) {
    // 写入增量备份失败提示。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.incrementalFailed')
  } finally {
    // 解锁按钮状态。
    busy.value = false
  }
}

/**
 * 对指定就绪备份包执行完整性与校验和检查。
 * @param rec 目标备份记录
 */
async function verifyBackup(rec: BackupRecord) {
  // 标记当前校验行 ID 并清空提示。
  verifyingId.value = rec.id
  err.value = ''
  notice.value = ''
  try {
    // 请求备份校验接口获取校验结果和文件数。
    const res = await api<{ checksums_ok: boolean; file_count: number }>(`/api/v1/backups/${rec.id}/verify`, { method: 'POST' })
    // 按校验是否通过展示不同提示文案。
    notice.value = res.checksums_ok
      ? t('settings.backups.notices.verifyOk', { name: rec.storage_key || rec.id, count: res.file_count })
      : t('settings.backups.notices.verifyAnomaly')
  } catch (e) {
    // 写入校验接口失败提示。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.verifyFailed')
  } finally {
    // 清除校验中行标记。
    verifyingId.value = null
  }
}

/**
 * 按当前表单选项手动创建全量/空间/快照备份任务。
 */
async function triggerBackup() {
  // 空间级备份必须先选定目标空间。
  if (backupType.value === 'space' && !scopeSpaceId.value) {
    err.value = t('settings.backups.notices.selectSpace')
    return
  }
  // 锁定触发按钮并清空提示。
  busy.value = true
  err.value = ''
  notice.value = ''
  try {
    // 提交备份创建请求（仅空间级备份传递 scope_space_id）。
    await api('/api/v1/backups', {
      method: 'POST',
      body: JSON.stringify({
        backup_type: backupType.value,
        scope_space_id: backupType.value === 'space' ? scopeSpaceId.value : undefined,
        include_vectors: includeVectors.value,
        include_readable_md: includeReadableMD.value,
      }),
    })
    // 提示任务已入队并刷新备份列表。
    notice.value = t('settings.backups.notices.queued')
    await load()
  } catch (e) {
    // 写入触发失败提示。
    err.value = e instanceof ApiClientError ? e.message : t('settings.backups.notices.triggerFailed')
  } finally {
    // 解锁按钮状态。
    busy.value = false
  }
}

/**
 * 下载指定备份归档文件，支持 401 自动刷新凭证后重试一次。
 * @param rec 目标备份记录
 * @param retry 是否允许 401 刷新后重试
 */
async function download(rec: BackupRecord, retry = true) {
  // 下载前清空错误提示。
  err.value = ''
  try {
    // 发起携带 Cookie 凭证的文件下载请求。
    const res = await fetch(`/api/v1/backups/${rec.id}/download`, { credentials: 'include' })
    // 登录态过期且允许重试时刷新会话并递归重放一次。
    if (res.status === 401 && retry) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        await download(rec, false)
        return
      }
    }
    // 响应异常时提示具体 HTTP 状态码。
    if (!res.ok) {
      err.value = t('settings.backups.notices.downloadFailed', { status: res.status })
      return
    }
    // 将响应体转为 Blob 并创建临时下载链接。
    const blob = await res.blob()
    const href = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = href
    a.download = rec.storage_key || `${rec.id}.sw-backup.tar.gz`
    // 触发浏览器下载并清理 DOM 节点与对象 URL。
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(href)
  } catch (e) {
    // 写入下载异常信息。
    err.value = e instanceof Error ? e.message : t('settings.backups.notices.downloadErr')
  }
}

// 组件挂载时先加载空间列表（默认选中当前空间），再拉取备份列表与策略。
onMounted(async () => {
  // 忽略空间列表加载失败以免阻塞备份列表初始化。
  await spaces.load().catch(() => {})
  // 若尚未选定空间则默认使用当前活跃空间 ID。
  if (!scopeSpaceId.value && spaces.currentId) {
    scopeSpaceId.value = spaces.currentId
  }
  // 加载历史备份记录与策略配置。
  await load()
})
</script>

<template>
  <!-- 备份与恢复设置面板根容器 -->
  <div class="panel">
    <!-- 顶部标题说明与管理员刷新按钮 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.backups.title') }}</h1>
        <p class="muted">{{ t('settings.backups.subtitlePart1') }} <code>assets/</code> {{ t('settings.backups.subtitlePart2') }} <code>manifest.json</code> {{ t('settings.backups.subtitlePart3') }} <code>.sw-backup.tar.gz</code>{{ t('settings.backups.subtitlePart4') }} <code>/setup</code> {{ t('settings.backups.subtitlePart5') }}</p>
      </div>
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="load">
        <RefreshCw :size="14" />
        {{ t('common.actions.refresh') }}
      </button>
    </div>

    <!-- 非管理员只读提示与管理员备份操作主体区 -->
    <p v-if="!auth.isAdmin" class="info-banner">{{ t('settings.backups.adminOnly') }}</p>
    <template v-else>
      <!-- 错误与成功状态提示横幅 -->
      <p v-if="err" class="err-banner">{{ err }}</p>
      <p v-if="notice" class="ok-banner">{{ notice }}</p>

      <!-- 手动触发备份表单卡片 -->
      <section class="card">
        <div class="pol-grid">
          <label>{{ t('settings.backups.scopeLabel') }}
            <select v-model="backupType">
              <option value="full">{{ t('settings.backups.scopeFull') }}</option>
              <option value="space">{{ t('settings.backups.scopeSpace') }}</option>
              <option value="pre_restore_snapshot">{{ t('settings.backups.scopeSnapshot') }}</option>
            </select>
          </label>
          <label v-if="backupType === 'space'">{{ t('settings.backups.targetSpaceLabel') }}
            <select v-model="scopeSpaceId">
              <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
            </select>
          </label>
        </div>
        <!-- 附加归档内容勾选项 -->
        <label class="chk"><input v-model="includeReadableMD" type="checkbox" /> {{ t('settings.backups.includeReadableMdPrefix') }}<code>readable_md/</code>{{ t('settings.backups.includeReadableMdSuffix') }}</label>
        <label class="chk"><input v-model="includeVectors" type="checkbox" /> {{ t('settings.backups.includeVectors') }}</label>
        <!-- 创建备份与增量备份操作按钮组 -->
        <div style="display:flex;gap:8px;flex-wrap:wrap">
          <button type="button" class="primary" :disabled="busy" @click="triggerBackup">
            <Archive :size="14" />
            {{ busy ? t('settings.backups.queueing') : t('settings.backups.triggerBtn') }}
          </button>
          <button type="button" class="ghost" :disabled="busy" @click="triggerIncremental">
            {{ t('settings.backups.incrementalBtn') }}
          </button>
        </div>
      </section>

      <!-- 合并导入空间归档卡片 -->
      <section class="card">
        <strong>{{ t('settings.backups.mergeTitle') }}</strong>
        <p class="muted">{{ t('settings.backups.mergeDesc') }}</p>
        <div class="pol-grid">
          <label>{{ t('settings.backups.mergeFileLabel') }}<input type="file" accept=".gz,.tar.gz,.enc" @change="onMergeFileChange" /></label>
          <label>{{ t('settings.backups.mergePassLabel') }}<input v-model="mergePass" type="password" :placeholder="t('settings.backups.mergePassPlaceholder')" /></label>
        </div>
        <div>
          <button type="button" class="ghost" :disabled="mergeBusy" @click="importSpaceArchive">
            {{ mergeBusy ? t('settings.backups.merging') : t('settings.backups.mergeBtn') }}
          </button>
        </div>
      </section>

      <!-- 自动备份与远端对象存储策略卡片 -->
      <section class="card">
        <strong>{{ t('settings.backups.policyTitle') }}</strong>
        <label class="chk"><input v-model="policy.enabled" type="checkbox" /> {{ t('settings.backups.policyEnabled') }}</label>
        <div class="pol-grid">
          <label>{{ t('settings.backups.intervalHours') }}<input v-model.number="policy.interval_hours" type="number" min="1" max="720" /></label>
          <label>{{ t('settings.backups.retentionCount') }}<input v-model.number="policy.retention_count" type="number" min="1" max="100" /></label>
          <label>{{ t('settings.backups.encryptPassLabel', { state: hasEncryptPass ? t('settings.backups.encryptPassSet') : t('settings.backups.encryptPassUnset') }) }}<input v-model="policy.encrypt_passphrase" type="password" :placeholder="t('settings.backups.encryptPassPlaceholder')" /></label>
          <label>{{ t('settings.backups.remoteTypeLabel') }}
            <select v-model="policy.remote_type">
              <option value="none">{{ t('settings.backups.remoteNone') }}</option>
              <option value="webdav">WebDAV</option>
              <option value="s3">S3 / MinIO / R2 / OSS</option>
            </select>
          </label>
          <!-- 启用 WebDAV 或 S3 远端上传时展示连接参数 -->
          <template v-if="policy.remote_type !== 'none'">
            <label>Endpoint URL<input v-model="policy.remote_endpoint" placeholder="https://s3.example.com" /></label>
            <label v-if="policy.remote_type === 's3'">Bucket<input v-model="policy.remote_bucket" placeholder="synapwiki-backups" /></label>
            <label v-if="policy.remote_type === 's3'">Region<input v-model="policy.remote_region" placeholder="us-east-1" /></label>
            <label>{{ t('settings.backups.remoteAccessKey') }}<input v-model="policy.remote_access_key" /></label>
            <label>{{ t('settings.backups.remoteSecretKey', { state: hasRemoteSecret ? t('settings.backups.remoteSecretSet') : t('settings.backups.remoteSecretRequired') }) }}<input v-model="policy.remote_secret_key" type="password" /></label>
          </template>
        </div>
        <div><button type="button" class="ghost" @click="savePolicy">{{ t('settings.backups.savePolicyBtn') }}</button></div>
      </section>

      <!-- 备份历史记录区：加载态、空态与卡片列表 -->
      <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
      <div v-else-if="!items.length" class="card muted">{{ t('settings.backups.empty') }}</div>
      <div v-else class="list">
        <!-- 单条备份记录卡片 -->
        <article v-for="rec in items" :key="rec.id" class="card row">
          <div>
            <strong>{{ rec.storage_key || rec.id }}</strong>
            <span class="pill">{{ backupTypeLabel(rec.backup_type) }}</span>
            <span class="pill" :class="rec.status">{{ backupStatusLabel(rec.status) }}</span>
            <p class="meta">
              Schema v{{ rec.schema_version }} · {{ formatBytes(rec.size_bytes) }} ·
              {{ formatDateTime(rec.created_at) }}
              <template v-if="rec.include_vectors"> · {{ t('settings.backups.withVectors') }}</template>
              <template v-if="rec.is_encrypted"> · {{ t('settings.backups.encryptedTag') }}</template>
            </p>
            <p v-if="rec.sha256_checksum" class="meta"><code>SHA-256: {{ rec.sha256_checksum }}</code></p>
            <p v-if="rec.error_message" :class="rec.status === 'ready' ? 'warn-inline' : 'err-inline'">{{ rec.error_message }}</p>
          </div>
          <!-- 就绪备份记录的校验与下载按钮组 -->
          <div v-if="rec.status === 'ready'" style="display:flex;gap:6px;flex-wrap:wrap">
            <button type="button" class="ghost" :disabled="verifyingId === rec.id" @click="verifyBackup(rec)">
              {{ verifyingId === rec.id ? t('settings.backups.verifying') : t('settings.backups.verifyBtn') }}
            </button>
            <button type="button" class="ghost" @click="download(rec)">
              <Download :size="14" />
              {{ t('common.actions.download') }}
            </button>
          </div>
        </article>
      </div>
    </template>
  </div>
</template>

<style scoped>
/* 面板根布局：各卡片间纵向均匀留白 */
.panel { display: grid; gap: 16px; }
/* 顶部标题行与单条备份卡片左右分布布局 */
.head-row, .row { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 通用卡片容器样式 */
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
/* 复选框内联排列 */
.chk { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; }
/* 表单参数自适应网格 */
.pol-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; }
.pol-grid label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
.pol-grid input, .pol-grid select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 13px; }
/* 备份历史列表容器 */
.list { display: grid; gap: 10px; }
/* 记录元信息与内联错误/告警提示 */
.meta { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.err-inline { margin: 6px 0 0; font-size: 12px; color: #f87171; }
.warn-inline { margin: 6px 0 0; font-size: 12px; color: var(--accent-warning); }
/* 备份类型与状态徽章及状态配色 */
.pill { margin-left: 8px; font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); }
.pill.ready { color: var(--accent-success); }
.pill.failed { color: #f87171; }
.pill.running, .pill.pending { color: var(--accent-warning); }
/* 权限、错误与成功提示横幅 */
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 主按钮与幽灵按钮基础样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
</style>