<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { api, ApiClientError } from '../lib/api'

type ProbeResult = {
  ok: boolean
  postgres_version: string
  installed_extensions: string[]
  missing_extensions: string[]
  repair_sql?: string
  schema_state: string
}

type RestoreSummary = {
  schema_version: number
  app_version: string
  row_counts: Record<string, number>
  assets_restored: number
  reindex_queued: number
}

const auth = useAuthStore()
const router = useRouter()
const tab = ref<'init' | 'restore'>('init')
const restoreFile = ref<File | null>(null)
const restoreLocalPath = ref('')
const restorePassphrase = ref('')
type ManifestPreview = {
  format: string
  backup_type: string
  scope_space_id?: string
  schema_version: number
  server_schema_version: number
  app_version: string
  created_at: string
  include_vectors: boolean
  is_encrypted: boolean
  checksums_ok: boolean
  file_count: number
  asset_count: number
  row_counts: Record<string, number>
}

const restoreBusy = ref(false)
const previewBusy = ref(false)
const previewData = ref<ManifestPreview | null>(null)
const restoreSummary = ref<RestoreSummary | null>(null)
const copiedSQL = ref(false)
const step = ref(1)

function copyRepairSQL() {
  if (!probe.value?.repair_sql) return
  void navigator.clipboard?.writeText(probe.value.repair_sql).then(() => {
    copiedSQL.value = true
    window.setTimeout(() => { copiedSQL.value = false }, 1800)
  })
}
const error = ref('')
const submitting = ref(false)
const testing = ref(false)
const probe = ref<ProbeResult | null>(null)

const setupToken = ref('')
const dbHost = ref('127.0.0.1')
const dbPort = ref(5432)
const dbName = ref('synapwiki')
const dbUser = ref('synapwiki')
const dbPassword = ref('')
const dbSSLMode = ref('disable')
const dbDSN = ref('')

const email = ref('')
const username = ref('')
const displayName = ref('')
const password = ref('')
const spaceName = ref('个人空间')
const spaceSlug = ref('')
const modelName = ref('')
const modelProvider = ref('ollama')
const modelBaseUrl = ref('http://127.0.0.1:11434')
const modelIdentifier = ref('')
const modelApiKey = ref('')

const skipDBStep = computed(() => auth.dbConfigured === true)
const totalSteps = computed(() => (skipDBStep.value ? 3 : 4))
const displayStep = computed(() => (skipDBStep.value ? step.value : step.value))

onMounted(async () => {
  await auth.loadSetupStatus()
  if (auth.dbConfigured) {
    step.value = 1
  }
})

function dbPayload() {
  return {
    setup_token: setupToken.value,
    dsn: dbDSN.value,
    host: dbHost.value,
    port: Number(dbPort.value),
    database: dbName.value,
    username: dbUser.value,
    password: dbPassword.value,
    sslmode: dbSSLMode.value,
  }
}

async function testDatabase() {
  error.value = ''
  testing.value = true
  try {
    probe.value = await api<ProbeResult>('/api/v1/setup/db/test', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
  } catch (err) {
    probe.value = null
    error.value = err instanceof ApiClientError ? err.message : '数据库检测失败'
  } finally {
    testing.value = false
  }
}

async function saveDatabase() {
  error.value = ''
  submitting.value = true
  try {
    await api('/api/v1/setup/db/save', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
    probe.value = null
    await auth.loadSetupStatus()
    if (auth.initialized) {
      await router.push('/login')
      return
    }
    // loadSetupStatus() 将 dbConfigured 置为 true 后 skipDBStep 生效，step 1 即「创建管理员账号」。
    step.value = 1
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '保存数据库配置失败'
  } finally {
    submitting.value = false
  }
}

async function submitInit() {
  error.value = ''
  submitting.value = true
  try {
    await auth.setupInit({
      admin: {
        email: email.value,
        username: username.value,
        display_name: displayName.value,
        password: password.value,
      },
      space: {
        name: spaceName.value,
        slug: spaceSlug.value || `personal-${username.value}`,
      },
      model: modelName.value
        ? {
            name: modelName.value,
            model_types: ['chat'],
            model_type: 'chat',
            provider: modelProvider.value,
            base_url: modelBaseUrl.value,
            model_identifier: modelIdentifier.value,
            api_key: modelApiKey.value,
            is_local: modelProvider.value === 'ollama',
          }
        : null,
    })
    await router.push('/app')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '初始化失败'
  } finally {
    submitting.value = false
  }
}

function next() {
  error.value = ''
  if (!skipDBStep.value && step.value === 1) {
    void saveDatabase()
    return
  }
  const last = skipDBStep.value ? 3 : 4
  if (step.value < last) {
    step.value += 1
    return
  }
  void submitInit()
}

function prev() {
  if (step.value > 1) {
    step.value -= 1
  }
}

function onRestoreFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  restoreFile.value = input.files?.[0] ?? null
  previewData.value = null
}

async function runRestoreRequest<T>(endpoint: string): Promise<T | null> {
  if (restoreFile.value) {
    const form = new FormData()
    form.append('file', restoreFile.value)
    if (restorePassphrase.value) {
      form.append('passphrase', restorePassphrase.value)
    }
    return api<T>(endpoint, { method: 'POST', body: form })
  }
  if (restoreLocalPath.value.trim()) {
    return api<T>(endpoint, {
      method: 'POST',
      body: JSON.stringify({
        local_path: restoreLocalPath.value.trim(),
        passphrase: restorePassphrase.value || undefined,
      }),
    })
  }
  error.value = '请上传 .sw-backup.tar.gz / .enc 文件或输入 DATA_DIR/backups/ 下的文件名'
  return null
}

async function previewRestore() {
  error.value = ''
  previewData.value = null
  previewBusy.value = true
  try {
    const res = await runRestoreRequest<ManifestPreview>('/api/v1/setup/restore/preview')
    if (res) previewData.value = res
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '预校验失败'
  } finally {
    previewBusy.value = false
  }
}

async function submitRestore() {
  error.value = ''
  restoreSummary.value = null
  restoreBusy.value = true
  try {
    const summary = await runRestoreRequest<RestoreSummary>('/api/v1/setup/restore')
    if (!summary) return
    restoreSummary.value = summary
    await auth.loadSetupStatus()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '恢复失败'
  } finally {
    restoreBusy.value = false
  }
}
</script>

<template>
  <main class="page">
    <section class="card">
      <div class="brand">
        <img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="32" height="32" />
        <p class="eyebrow">初始化</p>
      </div>
      <h1>欢迎使用 SynapWiki</h1>
      <div class="tabs">
        <button type="button" :class="{ active: tab === 'init' }" @click="tab = 'init'">从零开始</button>
        <button type="button" :class="{ active: tab === 'restore' }" @click="tab = 'restore'">从备份恢复</button>
      </div>

      <div v-if="tab === 'restore'" class="form">
        <p v-if="!auth.dbConfigured" class="muted">请先在「从零开始」第 1 步完成数据库连接配置并保存，再切换至此处执行恢复。</p>
        <p v-else-if="auth.initialized && !restoreSummary" class="muted">当前数据库已初始化，恢复入口已锁定，请直接前往登录。</p>
        <template v-else>
          <p class="muted">仅未初始化数据库开放。校验 manifest 与逐文件 SHA-256 后批量灌库并自动入队重建向量索引。</p>
          <label>上传备份包（.sw-backup.tar.gz 或 .enc）<input type="file" accept=".gz,.tar.gz,.enc" @change="onRestoreFileChange" /></label>
          <label>或指定服务器 DATA_DIR/backups/ 内的文件名<input v-model="restoreLocalPath" placeholder="synapwiki-20261225-xxxxxx.sw-backup.tar.gz" /></label>
          <label>解密口令（恢复加密备份 .enc 时必填）<input v-model="restorePassphrase" type="password" placeholder="明文备份留空" /></label>
          <div v-if="previewData && !restoreSummary" class="probe">
            <p><strong>清单预校验通过</strong> · {{ previewData.backup_type === 'space' ? '单空间包' : '全量包' }} · Schema v{{ previewData.schema_version }} / 服务 v{{ previewData.server_schema_version }} · App {{ previewData.app_version }}</p>
            <p class="muted">打包时间 {{ new Date(previewData.created_at).toLocaleString() }} · 文件 {{ previewData.file_count }} 个（附件 {{ previewData.asset_count }}） · {{ previewData.is_encrypted ? 'SWENC1 加密' : '明文归档' }} · {{ previewData.include_vectors ? '含向量' : '恢复后自动重建向量' }}</p>
            <div class="stat-grid">
              <div v-for="[tbl, cnt] in Object.entries(previewData.row_counts || {})" :key="tbl" class="stat-cell">
                <span>{{ tbl }}</span><strong>{{ cnt }}</strong>
              </div>
            </div>
          </div>
          <div v-if="restoreSummary" class="probe">
            <p><strong>恢复完成</strong> · Schema v{{ restoreSummary.schema_version }} · App v{{ restoreSummary.app_version }}</p>
            <div class="stat-grid">
              <div v-for="[tbl, cnt] in Object.entries(restoreSummary.row_counts)" :key="tbl" class="stat-cell">
                <span>{{ tbl }}</span><strong>{{ cnt }}</strong>
              </div>
              <div class="stat-cell"><span>附件还原</span><strong>{{ restoreSummary.assets_restored }}</strong></div>
              <div class="stat-cell"><span>待重建向量</span><strong>{{ restoreSummary.reindex_queued }}</strong></div>
            </div>
            <button type="button" @click="router.push('/login')">前往登录</button>
          </div>
          <p v-if="error" class="error">{{ error }}</p>
          <div v-if="!restoreSummary" class="actions">
            <button type="button" class="ghost" :disabled="previewBusy || restoreBusy" @click="previewRestore">
              {{ previewBusy ? '校验中…' : '预校验清单' }}
            </button>
            <button type="button" :disabled="restoreBusy || previewBusy" @click="submitRestore">
              {{ restoreBusy ? '校验与恢复中…' : '开始恢复' }}
            </button>
          </div>
        </template>
      </div>

      <form v-else class="form" @submit.prevent="next">
        <p class="muted">第 {{ displayStep }} / {{ totalSteps }} 步</p>
        <p v-if="skipDBStep && auth.dbSource === 'env'" class="muted">数据库已由环境变量托管，已跳过配库步骤。</p>
        <p v-else-if="skipDBStep && auth.dbSource === 'file'" class="muted">数据库配置已从本地 config.json 加载。</p>

        <template v-if="!skipDBStep && step === 1">
          <label v-if="auth.setupTokenRequired">Setup Token<input v-model="setupToken" required /></label>
          <label>Host<input v-model="dbHost" required /></label>
          <label>Port<input v-model.number="dbPort" type="number" required /></label>
          <label>Database<input v-model="dbName" required /></label>
          <label>User<input v-model="dbUser" required /></label>
          <label>Password<input v-model="dbPassword" type="password" /></label>
          <label>SSL Mode<input v-model="dbSSLMode" /></label>
          <label>或粘贴 DSN<input v-model="dbDSN" placeholder="postgres://user:pass@host:5432/db?sslmode=disable" /></label>
          <button type="button" class="ghost" :disabled="testing" @click="testDatabase">测试连接与检测扩展</button>
          <div v-if="probe" class="probe">
            <p>PostgreSQL {{ probe.postgres_version }} · {{ probe.schema_state === 'empty' ? '空库' : '已有业务表' }}</p>
            <p>已安装扩展：{{ probe.installed_extensions.join(', ') || '无' }}</p>
            <p v-if="probe.missing_extensions.length">缺失扩展：{{ probe.missing_extensions.join(', ') }}</p>
            <div v-if="probe.repair_sql" class="sql-box">
              <button type="button" class="ghost sql-copy" @click="copyRepairSQL">{{ copiedSQL ? '已复制 SQL' : '复制修复 SQL' }}</button>
              <pre>{{ probe.repair_sql }}</pre>
            </div>
          </div>
        </template>

        <template v-else-if="(skipDBStep && step === 1) || (!skipDBStep && step === 2)">
          <p v-if="auth.initialized" class="muted">检测到已初始化的数据库，请直接登录。</p>
          <template v-else>
            <label>邮箱<input v-model="email" type="email" required /></label>
            <label>用户名<input v-model="username" required /></label>
            <label>显示名<input v-model="displayName" required /></label>
            <label>密码<input v-model="password" type="password" minlength="8" required /></label>
          </template>
        </template>

        <template v-else-if="(skipDBStep && step === 2) || (!skipDBStep && step === 3)">
          <label>默认个人空间名称<input v-model="spaceName" required /></label>
          <label>空间标识<input v-model="spaceSlug" placeholder="personal-admin" /></label>
        </template>

        <template v-else>
          <p class="muted">可选：配置初始模型。也可以稍后在设置中完成。</p>
          <label>模型名称<input v-model="modelName" placeholder="可留空跳过" /></label>
          <label>提供方<input v-model="modelProvider" /></label>
          <label>Base URL<input v-model="modelBaseUrl" /></label>
          <label>模型标识<input v-model="modelIdentifier" /></label>
          <label>API Key<input v-model="modelApiKey" type="password" /></label>
        </template>

        <p v-if="error" class="error">{{ error }}</p>
        <div class="actions">
          <button v-if="step > 1" type="button" class="ghost" @click="prev">上一步</button>
          <button v-if="auth.initialized && ((skipDBStep && step === 1) || (!skipDBStep && step === 2))" type="button" @click="router.push('/login')">前往登录</button>
          <button v-else type="submit" :disabled="submitting">
            {{ (!skipDBStep && step === 1) || step < totalSteps ? (step === 1 && !skipDBStep ? '保存并继续' : '下一步') : '完成初始化' }}
          </button>
        </div>
      </form>
      <p v-if="auth.appVersionLabel" class="app-version">SynapWiki {{ auth.appVersionLabel }}</p>
    </section>
  </main>
</template>

<style scoped>
.page {
  min-height: 100vh; display: grid; place-items: center; padding: 24px;
  background:
    radial-gradient(circle at 20% 10%, var(--accent-soft), transparent 42%),
    radial-gradient(circle at 80% 90%, var(--accent-purple-soft), transparent 38%),
    var(--bg-canvas);
}
.card { width: min(720px, 100%); background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 28px; box-shadow: var(--shadow-lg); }
.brand { display: flex; align-items: center; gap: 10px; margin-bottom: 4px; }
.brand-icon { width: 32px; height: 32px; display: block; object-fit: contain; flex-shrink: 0; }
.eyebrow { margin: 0; color: var(--accent-primary); letter-spacing: 0.08em; text-transform: uppercase; font-size: 12px; }
h1 { margin: 8px 0 16px; }
.tabs, .actions { display: flex; gap: 8px; margin-bottom: 16px; }
.form { display: grid; gap: 12px; }
label { display: grid; gap: 6px; color: var(--text-muted); }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; }
button.active, .ghost { background: var(--bg-elevated); color: var(--text-primary); border: 1px solid var(--border-subtle); }
.muted { color: var(--text-muted); }
.error { color: #f87171; }
.probe { border: 1px solid var(--border-subtle); border-radius: 8px; padding: 12px; color: var(--text-muted); }
pre { white-space: pre-wrap; color: var(--text-primary); margin: 0; font-size: 12px; }
.sql-box { display: grid; gap: 6px; }
.sql-copy { justify-self: start; padding: 4px 10px; font-size: 12px; }
.stat-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(110px, 1fr)); gap: 6px; margin: 8px 0; }
.stat-cell { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 6px; padding: 6px 8px; display: grid; gap: 2px; font-size: 11px; }
.stat-cell span { color: var(--text-muted); }
.stat-cell strong { font-size: 14px; color: var(--text-primary); }
.app-version { margin: 16px 0 0; text-align: center; font-size: 11.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
