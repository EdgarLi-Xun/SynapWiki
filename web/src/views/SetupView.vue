<script setup lang="ts">
/**
 * 视图组件：系统初始化与备份恢复向导页面。
 * 支持全新初始化流程（数据库配置 -> 创建管理员 -> 创建默认空间 -> 可选模型配置）
 * 以及从备份文件或本地备份路径预览与恢复实例数据。
 */
// 引入 Vue 计算属性、挂载钩子与响应式引用
import { computed, onMounted, ref } from 'vue'
// 引入路由实例用于初始化/恢复完成后跳转
import { useRouter } from 'vue-router'
// 引入国际化翻译钩子
import { useI18n } from 'vue-i18n'
// 引入认证状态仓库
import { useAuthStore } from '../stores/auth'
// 引入接口请求封装与错误类
import { api, ApiClientError } from '../lib/api'
// 引入日期时间格式化工具
import { formatDateTime } from '../i18n'
// 引入语言切换组件
import LocaleToggle from '../components/ui/LocaleToggle.vue'

/**
 * 数据库连通性与扩展探测结果。
 */
type ProbeResult = {
  /** 探测是否通过 */
  ok: boolean
  /** 目标 PostgreSQL 版本号 */
  postgres_version: string
  /** 已安装的数据库扩展列表 */
  installed_extensions: string[]
  /** 缺失的必需扩展列表 */
  missing_extensions: string[]
  /** 可供管理员手动执行的修复 SQL */
  repair_sql?: string
  /** 当前数据库表结构状态（empty 或已有结构） */
  schema_state: string
}

/**
 * 备份恢复完成后的结果汇总。
 */
type RestoreSummary = {
  /** 恢复后的数据库结构版本 */
  schema_version: number
  /** 备份对应的应用版本号 */
  app_version: string
  /** 各数据表恢复的行数映射 */
  row_counts: Record<string, number>
  /** 成功恢复的静态资源文件数 */
  assets_restored: number
  /** 排队等待重建索引的任务数 */
  reindex_queued: number
}

// 获取翻译函数、认证状态仓库与路由实例
const { t } = useI18n()
const auth = useAuthStore()
const router = useRouter()
// 当前向导标签页（全新初始化 init 或从备份恢复 restore）
const tab = ref<'init' | 'restore'>('init')
// 上传的备份压缩包文件对象
const restoreFile = ref<File | null>(null)
// 服务器本地备份文件路径或文件名
const restoreLocalPath = ref('')
// 加密备份包解密口令
const restorePassphrase = ref('')

/**
 * 备份包清单预览校验结果。
 */
type ManifestPreview = {
  /** 备份文件格式标识 */
  format: string
  /** 备份类型（full 全量 / space 单空间） */
  backup_type: string
  /** 空间级备份对应的空间 ID */
  scope_space_id?: string
  /** 备份包内的数据库结构版本 */
  schema_version: number
  /** 当前服务端支持的数据库结构版本 */
  server_schema_version: number
  /** 生成备份时的应用版本 */
  app_version: string
  /** 备份创建时间字符串 */
  created_at: string
  /** 备份包是否包含向量数据 */
  include_vectors: boolean
  /** 备份包是否经过加密 */
  is_encrypted: boolean
  /** 备份包校验和是否通过 */
  checksums_ok: boolean
  /** 归档文件总数 */
  file_count: number
  /** 附件资源文件总数 */
  asset_count: number
  /** 各数据表预计恢复行数映射 */
  row_counts: Record<string, number>
}

// 是否正在执行恢复提交
const restoreBusy = ref(false)
// 是否正在执行备份清单预览校验
const previewBusy = ref(false)
// 备份包预览解析结果
const previewData = ref<ManifestPreview | null>(null)
// 恢复完成后的汇总数据
const restoreSummary = ref<RestoreSummary | null>(null)
// 修复 SQL 是否处于“已复制”临时提示态
const copiedSQL = ref(false)
// 初始化向导当前所在步骤索引（从 1 开始）
const step = ref(1)

/**
 * 复制数据库缺失扩展修复 SQL 至剪贴板，并展示 1.8 秒已复制反馈。
 */
function copyRepairSQL() {
  // 无修复 SQL 时直接返回
  if (!probe.value?.repair_sql) return
  // 写入系统剪贴板并在成功后切换提示状态
  void navigator.clipboard?.writeText(probe.value.repair_sql).then(() => {
    copiedSQL.value = true
    window.setTimeout(() => { copiedSQL.value = false }, 1800)
  })
}
// 全局错误提示文本
const error = ref('')
// 初始化或保存数据库表单是否正在提交
const submitting = ref(false)
// 数据库连接测试是否正在执行
const testing = ref(false)
// 最近一次数据库探测结果
const probe = ref<ProbeResult | null>(null)

// 数据库连接表单字段（安装口令、主机、端口、库名、用户名、密码、SSL 模式、完整 DSN）
const setupToken = ref('')
const dbHost = ref('127.0.0.1')
const dbPort = ref(5432)
const dbName = ref('synapwiki')
const dbUser = ref('synapwiki')
const dbPassword = ref('')
const dbSSLMode = ref('disable')
const dbDSN = ref('')

// 管理员账号表单字段
const email = ref('')
const username = ref('')
const displayName = ref('')
const password = ref('')
// 首个个人空间名称与标识
const spaceName = ref(t('auth.setup.defaultSpaceName'))
const spaceSlug = ref('')
// 可选初始 AI 模型配置字段
const modelName = ref('')
const modelProvider = ref('ollama')
const modelBaseUrl = ref('http://127.0.0.1:11434')
const modelIdentifier = ref('')
const modelApiKey = ref('')

// 若后端已配置数据库，则跳过数据库配置步骤
const skipDBStep = computed(() => auth.dbConfigured === true)
// 向导总步骤数（跳过数据库时为 3 步，否则 4 步）
const totalSteps = computed(() => (skipDBStep.value ? 3 : 4))
// 界面展示的当前步骤编号
const displayStep = computed(() => (skipDBStep.value ? step.value : step.value))

// 挂载时拉取系统初始化状态；若已配置数据库则直接定位至第 1 步（管理员配置）
onMounted(async () => {
  await auth.loadSetupStatus()
  if (auth.dbConfigured) {
    step.value = 1
  }
})

/**
 * 组装数据库连接测试与保存共用的请求载荷。
 */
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

/**
 * 调用后端测试当前填报的数据库连接及 pgvector 等扩展状态。
 */
async function testDatabase() {
  // 清空旧错误并开启测试态
  error.value = ''
  testing.value = true
  try {
    // 发起数据库探测请求并保存结果
    probe.value = await api<ProbeResult>('/api/v1/setup/db/test', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
  } catch (err) {
    // 探测失败时清空旧结果并提示原因
    probe.value = null
    error.value = err instanceof ApiClientError ? err.message : t('auth.setup.errors.dbTestFailed')
  } finally {
    // 结束测试态
    testing.value = false
  }
}

/**
 * 保存数据库连接配置，若检测系统已完成初始化则直接跳转登录页。
 */
async function saveDatabase() {
  // 清空旧错误并开启提交态
  error.value = ''
  submitting.value = true
  try {
    // 提交数据库连接配置
    await api('/api/v1/setup/db/save', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
    // 清除探测缓存并刷新服务端初始化状态
    probe.value = null
    await auth.loadSetupStatus()
    // 若所连数据库已初始化完毕，引导用户直接前往登录
    if (auth.initialized) {
      await router.push('/login')
      return
    }
    // loadSetupStatus() 将 dbConfigured 置为 true 后 skipDBStep 生效，step 1 即「创建管理员账号」。
    step.value = 1
  } catch (err) {
    // 展示保存失败错误信息
    error.value = err instanceof ApiClientError ? err.message : t('auth.setup.errors.dbSaveFailed')
  } finally {
    // 复位提交态
    submitting.value = false
  }
}

/**
 * 提交管理员账号、首个默认空间与可选初始模型，完成系统初始化。
 */
async function submitInit() {
  // 清空旧错误并开启提交态
  error.value = ''
  submitting.value = true
  try {
    // 组装初始化请求载荷并调用 auth store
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
      // 仅在填写模型名称时随初始化一同创建默认对话模型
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
    // 初始化成功后进入工作区
    await router.push('/app')
  } catch (err) {
    // 展示初始化失败原因
    error.value = err instanceof ApiClientError ? err.message : t('auth.setup.errors.initFailed')
  } finally {
    // 复位提交态
    submitting.value = false
  }
}

/**
 * 向导下一步或表单提交调度：数据库步骤先保存，末步执行系统初始化。
 */
function next() {
  // 清空旧错误
  error.value = ''
  // 未跳过数据库配置且处于第 1 步时先保存数据库配置
  if (!skipDBStep.value && step.value === 1) {
    void saveDatabase()
    return
  }
  // 计算末步编号并决定推进或提交初始化
  const last = skipDBStep.value ? 3 : 4
  if (step.value < last) {
    step.value += 1
    return
  }
  // 到达最后一步时提交初始化请求
  void submitInit()
}

/**
 * 向导返回上一步。
 */
function prev() {
  // 防止步骤号低于 1
  if (step.value > 1) {
    step.value -= 1
  }
}

/**
 * 处理备份文件上传选择器变更，重置旧的预览校验结果。
 */
function onRestoreFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  // 提取首个选中文件并清空既有预览数据
  restoreFile.value = input.files?.[0] ?? null
  previewData.value = null
}

/**
 * 统一发送备份预览或恢复请求，优先上传文件，否则使用服务器本地路径。
 */
async function runRestoreRequest<T>(endpoint: string): Promise<T | null> {
  // 优先走 multipart 文件上传分支
  if (restoreFile.value) {
    const form = new FormData()
    form.append('file', restoreFile.value)
    // 若用户填写了解密口令则随表单一并上传
    if (restorePassphrase.value) {
      form.append('passphrase', restorePassphrase.value)
    }
    return api<T>(endpoint, { method: 'POST', body: form })
  }
  // 其次走服务器本地文件路径 JSON 分支
  if (restoreLocalPath.value.trim()) {
    return api<T>(endpoint, {
      method: 'POST',
      body: JSON.stringify({
        local_path: restoreLocalPath.value.trim(),
        passphrase: restorePassphrase.value || undefined,
      }),
    })
  }
  // 均未提供来源时提示必填错误
  error.value = t('auth.setup.errors.restoreSourceRequired')
  return null
}

/**
 * 预检并展示备份包清单信息（表行数、版本兼容性、加密状态等）。
 */
async function previewRestore() {
  // 清空旧结果与错误并开启预览中状态
  error.value = ''
  previewData.value = null
  previewBusy.value = true
  try {
    // 发起预览校验请求并写入结果
    const res = await runRestoreRequest<ManifestPreview>('/api/v1/setup/restore/preview')
    if (res) previewData.value = res
  } catch (err) {
    // 展示预览失败原因
    error.value = err instanceof ApiClientError ? err.message : t('auth.setup.errors.previewFailed')
  } finally {
    // 复位预览加载态
    previewBusy.value = false
  }
}

/**
 * 执行备份恢复并刷新服务端初始化状态。
 */
async function submitRestore() {
  // 清空旧汇总与错误并开启恢复中状态
  error.value = ''
  restoreSummary.value = null
  restoreBusy.value = true
  try {
    // 发起恢复请求；无来源提前返回
    const summary = await runRestoreRequest<RestoreSummary>('/api/v1/setup/restore')
    if (!summary) return
    // 保存恢复汇总并重新同步系统初始化状态
    restoreSummary.value = summary
    await auth.loadSetupStatus()
  } catch (err) {
    // 展示恢复失败原因
    error.value = err instanceof ApiClientError ? err.message : t('auth.setup.errors.restoreFailed')
  } finally {
    // 复位恢复加载态
    restoreBusy.value = false
  }
}
</script>

<template>
  <!-- 初始化向导居中背景容器 -->
  <main class="page">
    <!-- 主卡片容器 -->
    <section class="card">
      <!-- 顶部品牌标识与语言切换区 -->
      <div class="brand">
        <img class="brand-icon" src="/synapwiki-icon.png" alt="SynapWiki" width="32" height="32" />
        <p class="eyebrow">{{ t('auth.setup.eyebrow') }}</p>
        <LocaleToggle class="locale-toggle" variant="segmented" />
      </div>
      <!-- 向导主标题 -->
      <h1>{{ t('auth.setup.title') }}</h1>
      <!-- 模式切换按钮组：全新初始化 / 从备份恢复 -->
      <div class="tabs">
        <button type="button" :class="{ active: tab === 'init' }" @click="tab = 'init'">{{ t('auth.setup.tabs.init') }}</button>
        <button type="button" :class="{ active: tab === 'restore' }" @click="tab = 'restore'">{{ t('auth.setup.tabs.restore') }}</button>
      </div>

      <!-- 模式分支：备份恢复面板与全新初始化多步表单 -->
      <div v-if="tab === 'restore'" class="form">
        <!-- 恢复前置条件检查：未配库、已初始化或可恢复表单 -->
        <p v-if="!auth.dbConfigured" class="muted">{{ t('auth.setup.restore.configureDbFirst') }}</p>
        <p v-else-if="auth.initialized && !restoreSummary" class="muted">{{ t('auth.setup.restore.alreadyInitialized') }}</p>
        <template v-else>
          <!-- 备份来源说明与表单输入项 -->
          <p class="muted">{{ t('auth.setup.restore.hint') }}</p>
          <label>{{ t('auth.setup.restore.uploadLabel') }}<input type="file" accept=".gz,.tar.gz,.enc" @change="onRestoreFileChange" /></label>
          <label>{{ t('auth.setup.restore.localPathLabel') }}<input v-model="restoreLocalPath" placeholder="synapwiki-20261225-xxxxxx.sw-backup.tar.gz" /></label>
          <label>{{ t('auth.setup.restore.passphraseLabel') }}<input v-model="restorePassphrase" type="password" :placeholder="t('auth.setup.restore.passphrasePlaceholder')" /></label>
          <!-- 备份清单预览结果面板（未完成恢复时展示） -->
          <div v-if="previewData && !restoreSummary" class="probe">
            <p><strong>{{ t('auth.setup.restore.previewPassed') }}</strong> · {{ previewData.backup_type === 'space' ? t('auth.setup.restore.backupTypeSpace') : t('auth.setup.restore.backupTypeFull') }} · {{ t('auth.setup.restore.previewVersions', { schema: previewData.schema_version, server: previewData.server_schema_version, app: previewData.app_version }) }}</p>
            <p class="muted">{{ t('auth.setup.restore.previewMeta', { time: formatDateTime(previewData.created_at), files: previewData.file_count, assets: previewData.asset_count, encryption: previewData.is_encrypted ? t('auth.setup.restore.encrypted') : t('auth.setup.restore.plaintext'), vectors: previewData.include_vectors ? t('auth.setup.restore.withVectors') : t('auth.setup.restore.reindexAfterRestore') }) }}</p>
            <!-- 各数据表预计恢复行数网格 -->
            <div class="stat-grid">
              <div v-for="[tbl, cnt] in Object.entries(previewData.row_counts || {})" :key="tbl" class="stat-cell">
                <span>{{ tbl }}</span><strong>{{ cnt }}</strong>
              </div>
            </div>
          </div>
          <!-- 备份恢复完成汇总卡片 -->
          <div v-if="restoreSummary" class="probe">
            <p><strong>{{ t('auth.setup.restore.completeTitle') }}</strong> · {{ t('auth.setup.restore.completeMeta', { schema: restoreSummary.schema_version, app: restoreSummary.app_version }) }}</p>
            <!-- 各表实际恢复行数与资源、重建索引统计网格 -->
            <div class="stat-grid">
              <div v-for="[tbl, cnt] in Object.entries(restoreSummary.row_counts)" :key="tbl" class="stat-cell">
                <span>{{ tbl }}</span><strong>{{ cnt }}</strong>
              </div>
              <div class="stat-cell"><span>{{ t('auth.setup.restore.assetsRestored') }}</span><strong>{{ restoreSummary.assets_restored }}</strong></div>
              <div class="stat-cell"><span>{{ t('auth.setup.restore.reindexQueued') }}</span><strong>{{ restoreSummary.reindex_queued }}</strong></div>
            </div>
            <!-- 前往登录页按钮 -->
            <button type="button" @click="router.push('/login')">{{ t('auth.setup.goToLogin') }}</button>
          </div>
          <!-- 恢复流程错态提示 -->
          <p v-if="error" class="error">{{ error }}</p>
          <!-- 预览与开始恢复操作按钮组 -->
          <div v-if="!restoreSummary" class="actions">
            <button type="button" class="ghost" :disabled="previewBusy || restoreBusy" @click="previewRestore">
              {{ previewBusy ? t('auth.setup.restore.previewing') : t('auth.setup.restore.previewBtn') }}
            </button>
            <button type="button" :disabled="restoreBusy || previewBusy" @click="submitRestore">
              {{ restoreBusy ? t('auth.setup.restore.restoring') : t('auth.setup.restore.restoreBtn') }}
            </button>
          </div>
        </template>
      </div>

      <form v-else class="form" @submit.prevent="next">
        <!-- 当前步骤进度提示 -->
        <p class="muted">{{ t('auth.setup.stepProgress', { current: displayStep, total: totalSteps }) }}</p>
        <!-- 数据库配置来源说明（环境变量或本地配置文件） -->
        <p v-if="skipDBStep && auth.dbSource === 'env'" class="muted">{{ t('auth.setup.dbFromEnv') }}</p>
        <p v-else-if="skipDBStep && auth.dbSource === 'file'" class="muted">{{ t('auth.setup.dbFromFile') }}</p>

        <!-- 多步表单区域：数据库配置 / 管理员账号 / 默认空间 / 可选模型 -->
        <template v-if="!skipDBStep && step === 1">
          <!-- 步骤：数据库连接参数配置与探测 -->
          <label v-if="auth.setupTokenRequired">{{ t('auth.setup.db.setupToken') }}<input v-model="setupToken" required /></label>
          <label>{{ t('auth.setup.db.host') }}<input v-model="dbHost" required /></label>
          <label>{{ t('auth.setup.db.port') }}<input v-model.number="dbPort" type="number" required /></label>
          <label>{{ t('auth.setup.db.database') }}<input v-model="dbName" required /></label>
          <label>{{ t('auth.setup.db.user') }}<input v-model="dbUser" required /></label>
          <label>{{ t('auth.setup.db.password') }}<input v-model="dbPassword" type="password" /></label>
          <label>{{ t('auth.setup.db.sslMode') }}<input v-model="dbSSLMode" /></label>
          <label>{{ t('auth.setup.db.dsnLabel') }}<input v-model="dbDSN" :placeholder="t('auth.setup.db.dsnPlaceholder')" /></label>
          <!-- 测试数据库连接按钮 -->
          <button type="button" class="ghost" :disabled="testing" @click="testDatabase">{{ t('auth.setup.db.testBtn') }}</button>
          <!-- 数据库探测结果与缺失扩展修复 SQL 展示框 -->
          <div v-if="probe" class="probe">
            <p>PostgreSQL {{ probe.postgres_version }} · {{ probe.schema_state === 'empty' ? t('auth.setup.db.schemaEmpty') : t('auth.setup.db.schemaExisting') }}</p>
            <p>{{ t('auth.setup.db.installedExtensions', { list: probe.installed_extensions.join(', ') || t('common.actions.none') }) }}</p>
            <p v-if="probe.missing_extensions.length">{{ t('auth.setup.db.missingExtensions', { list: probe.missing_extensions.join(', ') }) }}</p>
            <!-- 可一键复制的修复 SQL 区块 -->
            <div v-if="probe.repair_sql" class="sql-box">
              <button type="button" class="ghost sql-copy" @click="copyRepairSQL">{{ copiedSQL ? t('auth.setup.db.sqlCopied') : t('auth.setup.db.copySql') }}</button>
              <pre>{{ probe.repair_sql }}</pre>
            </div>
          </div>
        </template>

        <template v-else-if="(skipDBStep && step === 1) || (!skipDBStep && step === 2)">
          <!-- 步骤：创建初始管理员账号（已初始化时仅显示提示） -->
          <p v-if="auth.initialized" class="muted">{{ t('auth.setup.admin.alreadyInitialized') }}</p>
          <template v-else>
            <!-- 管理员邮箱、用户名、显示名称与密码输入框 -->
            <label>{{ t('auth.register.emailLabel') }}<input v-model="email" type="email" required /></label>
            <label>{{ t('auth.register.usernameLabel') }}<input v-model="username" required /></label>
            <label>{{ t('auth.register.displayNameLabel') }}<input v-model="displayName" required /></label>
            <label>{{ t('auth.login.passwordLabel') }}<input v-model="password" type="password" minlength="8" required /></label>
          </template>
        </template>

        <template v-else-if="(skipDBStep && step === 2) || (!skipDBStep && step === 3)">
          <!-- 步骤：创建管理员默认个人知识空间 -->
          <label>{{ t('auth.setup.space.nameLabel') }}<input v-model="spaceName" required /></label>
          <label>{{ t('auth.setup.space.slugLabel') }}<input v-model="spaceSlug" placeholder="personal-admin" /></label>
        </template>

        <template v-else>
          <!-- 步骤：可选配置首个 AI 对话模型 -->
          <p class="muted">{{ t('auth.setup.model.hint') }}</p>
          <label>{{ t('auth.setup.model.nameLabel') }}<input v-model="modelName" :placeholder="t('auth.setup.model.namePlaceholder')" /></label>
          <label>{{ t('auth.setup.model.providerLabel') }}<input v-model="modelProvider" /></label>
          <label>{{ t('auth.setup.model.baseUrlLabel') }}<input v-model="modelBaseUrl" /></label>
          <label>{{ t('auth.setup.model.identifierLabel') }}<input v-model="modelIdentifier" /></label>
          <label>{{ t('auth.setup.model.apiKeyLabel') }}<input v-model="modelApiKey" type="password" /></label>
        </template>

        <!-- 当前步骤错误提示 -->
        <p v-if="error" class="error">{{ error }}</p>
        <!-- 向导底部操作按钮组：上一步、去登录或下一步/完成 -->
        <div class="actions">
          <button v-if="step > 1" type="button" class="ghost" @click="prev">{{ t('auth.setup.prev') }}</button>
          <button v-if="auth.initialized && ((skipDBStep && step === 1) || (!skipDBStep && step === 2))" type="button" @click="router.push('/login')">{{ t('auth.setup.goToLogin') }}</button>
          <button v-else type="submit" :disabled="submitting">
            {{ (!skipDBStep && step === 1) || step < totalSteps ? (step === 1 && !skipDBStep ? t('auth.setup.saveAndContinue') : t('auth.setup.next')) : t('auth.setup.finish') }}
          </button>
        </div>
      </form>
      <!-- 应用版本号脚注 -->
      <p v-if="auth.appVersionLabel" class="app-version">SynapWiki {{ auth.appVersionLabel }}</p>
    </section>
  </main>
</template>

<style scoped>
/* 页面全屏居中与双色光晕背景 */
.page {
  min-height: 100vh; display: grid; place-items: center; padding: 24px;
  background:
    radial-gradient(circle at 20% 10%, var(--accent-soft), transparent 42%),
    radial-gradient(circle at 80% 90%, var(--accent-purple-soft), transparent 38%),
    var(--bg-canvas);
}
/* 向导主卡片容器 */
.card { width: min(720px, 100%); background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 28px; box-shadow: var(--shadow-lg); }
/* 顶部品牌条与语言切换器布局 */
.brand { display: flex; align-items: center; gap: 10px; margin-bottom: 4px; }
.locale-toggle { margin-left: auto; flex-shrink: 0; }
.brand-icon { width: 32px; height: 32px; display: block; object-fit: contain; flex-shrink: 0; }
.eyebrow { margin: 0; color: var(--accent-primary); letter-spacing: 0.08em; text-transform: uppercase; font-size: 12px; }
/* 标题、页签与按钮栏 */
h1 { margin: 8px 0 16px; }
.tabs, .actions { display: flex; gap: 8px; margin-bottom: 16px; }
/* 表单与控件基础样式 */
.form { display: grid; gap: 12px; }
label { display: grid; gap: 6px; color: var(--text-muted); }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 10px 12px; }
button { border: 0; border-radius: 8px; padding: 10px 12px; background: var(--accent-primary); color: #fff; cursor: pointer; }
button.active, .ghost { background: var(--bg-elevated); color: var(--text-primary); border: 1px solid var(--border-subtle); }
/* 提示文案与错误颜色 */
.muted { color: var(--text-muted); }
.error { color: #f87171; }
/* 数据库探测与备份预览/恢复结果框 */
.probe { border: 1px solid var(--border-subtle); border-radius: 8px; padding: 12px; color: var(--text-muted); }
pre { white-space: pre-wrap; color: var(--text-primary); margin: 0; font-size: 12px; }
.sql-box { display: grid; gap: 6px; }
.sql-copy { justify-self: start; padding: 4px 10px; font-size: 12px; }
/* 备份表行数统计网格与单元格 */
.stat-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(110px, 1fr)); gap: 6px; margin: 8px 0; }
.stat-cell { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 6px; padding: 6px 8px; display: grid; gap: 2px; font-size: 11px; }
.stat-cell span { color: var(--text-muted); }
.stat-cell strong { font-size: 14px; color: var(--text-primary); }
/* 底部版本号样式 */
.app-version { margin: 16px 0 0; text-align: center; font-size: 11.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
