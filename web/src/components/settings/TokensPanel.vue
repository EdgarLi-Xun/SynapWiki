<script setup lang="ts">
/**
 * 个人访问令牌（PAT）与 MCP 接入配置设置面板组件。
 *
 * 负责列出当前用户的 API/MCP 访问令牌、创建带权限作用域与空间限制的新令牌、
 * 仅在生成当次展示明文令牌供复制、撤销已有令牌，以及实时生成对应的 MCP JSON 配置片段。
 */
// 引入 Vue 响应式与生命周期钩子
import { computed, onMounted, ref } from 'vue'
// 引入国际化文案工具
import { useI18n } from 'vue-i18n'
// 引入复制、密钥、新增与删除图标组件
import { Copy, KeyRound, Plus, Trash2 } from 'lucide-vue-next'
// 引入统一 API 请求封装与错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入本地化日期与日期时间格式化工具
import { formatDate, formatDateTime } from '../../i18n'
// 引入空间状态仓库（用于令牌可访问空间授权多选）
import { useSpaceStore } from '../../stores/space'
// 引入通用确认弹窗工具
import { confirmDialog } from '../ui/dialog'

/**
 * 令牌列表展示视图模型（不含明文 Token）。
 */
type TokenView = {
  /** 令牌记录唯一 ID */
  id: string
  /** 令牌自定义名称 */
  name: string
  /** 令牌明文脱敏前缀 */
  token_prefix: string
  /** 授予的权限作用域列表（如 read / mcp / write / inbox / checkin） */
  scopes: string[]
  /** 允许访问的空间 ID 白名单，空数组表示全部空间 */
  allowed_spaces: string[]
  /** 最近一次使用时间，未使用时为 null */
  last_used_at: string | null
  /** 令牌过期时间，永久有效时为 null */
  expires_at: string | null
  /** 令牌创建时间 */
  created_at: string
}

/**
 * 创建令牌接口返回模型（扩展携带一次性明文 Token）。
 */
type CreatedToken = TokenView & { /** 仅在创建响应中返回一次的明文令牌 */ token: string }

// 获取翻译函数 t
const { t } = useI18n()
// 获取空间状态仓库实例
const spaces = useSpaceStore()
// 当前用户的令牌列表数据
const items = ref<TokenView[]>([])
// 列表与空间数据加载中状态
const loading = ref(false)
// 页面级错误提示文案
const err = ref('')
// 页面级成功提示文案
const notice = ref('')
// 刚刚创建成功的一次性明文令牌（为空时不展示明文提示框）
const createdPlaintext = ref('')

// 新建令牌表单卡片展开状态
const formOpen = ref(false)
// 待创建令牌名称
const name = ref('')
// 待创建令牌选中的作用域列表，默认勾选 read 与 mcp
const scopes = ref<string[]>(['read', 'mcp'])
// 待创建令牌限定的空间 ID 列表（空数组表示不限空间）
const selectedSpaces = ref<string[]>([])
// 待创建令牌有效期天数，默认 90 天
const expiresInDays = ref<number | undefined>(90)
// 生成令牌请求提交中状态
const saving = ref(false)

// 计算属性：合并个人空间与团队空间供授权多选
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])
// 计算属性：生成可直接粘贴到 MCP 客户端配置中的 JSON 示例片段
const mcpConfigSnippet = computed(() =>
  // 格式化为 2 空格缩进的 JSON 字符串
  JSON.stringify(
    {
      mcpServers: {
        synapwiki: {
          // 使用当前站点 origin 拼接 /mcp 端点地址
          url: `${window.location.origin}/mcp`,
          headers: {
            // 优先填入新生成的明文令牌，否则使用占位符
            Authorization: `Bearer ${createdPlaintext.value || 'sw_pat_xxxxxxxx'}`,
          },
        },
      },
    },
    null,
    2,
  ),
)

/**
 * 并行加载当前用户的令牌列表与可授权空间列表。
 */
async function load() {
  // 标记进入加载态并清空旧错误
  loading.value = true
  err.value = ''
  try {
    // 并行拉取令牌列表与刷新空间列表
    const [list] = await Promise.all([api<TokenView[]>('/api/v1/tokens'), spaces.load()])
    // 保存最新令牌列表
    items.value = list
  } catch (e) {
    // 写入加载失败提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.tokens.loadFailed')
  } finally {
    // 结束加载态
    loading.value = false
  }
}

/**
 * 切换指定权限作用域的勾选状态。
 *
 * @param s 权限作用域名称
 */
function toggleScope(s: string) {
  // 已选中则移除，未选中则追加
  if (scopes.value.includes(s)) scopes.value = scopes.value.filter((x) => x !== s)
  else scopes.value = [...scopes.value, s]
}

/**
 * 切换指定授权空间的勾选状态。
 *
 * @param id 目标空间 ID
 */
function toggleSpace(id: string) {
  // 已选中则移除，未选中则追加
  if (selectedSpaces.value.includes(id)) selectedSpaces.value = selectedSpaces.value.filter((x) => x !== id)
  else selectedSpaces.value = [...selectedSpaces.value, id]
}

/**
 * 提交创建新的个人访问令牌，并在成功后展示一次性明文令牌与刷新列表。
 */
async function createToken() {
  // 进入保存中状态并清空旧提示与旧明文
  saving.value = true
  err.value = ''
  notice.value = ''
  createdPlaintext.value = ''
  try {
    // 调用创建令牌接口
    const res = await api<CreatedToken>('/api/v1/tokens', {
      method: 'POST',
      body: JSON.stringify({
        // 去除令牌名称首尾空白
        name: name.value.trim(),
        // 传递选中的作用域数组
        scopes: scopes.value,
        // 传递允许访问的空间 ID 数组
        allowed_spaces: selectedSpaces.value,
        // 有效天数为空或 0 时传递 null
        expires_in_days: expiresInDays.value || null,
      }),
    })
    // 记录返回的一次性明文令牌用于横幅及 MCP 配置展示
    createdPlaintext.value = res.token
    // 重置表单名称与已选空间
    name.value = ''
    selectedSpaces.value = []
    // 收起新建令牌表单
    formOpen.value = false
    // 显示创建成功提示
    notice.value = t('settings.tokens.createdNotice')
    // 重新加载令牌列表
    await load()
  } catch (e) {
    // 写入创建失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.tokens.createFailed')
  } finally {
    // 结束提交中状态
    saving.value = false
  }
}

/**
 * 二次确认后撤销指定的访问令牌并刷新列表。
 *
 * @param item 待撤销的令牌记录
 */
async function revoke(item: TokenView) {
  // 弹出危险操作确认弹窗
  const confirmed = await confirmDialog({
    title: t('settings.tokens.revokeTitle'),
    message: t('settings.tokens.revokeMessage', { name: item.name }),
    detail: t('settings.tokens.revokeDetail'),
    confirmText: t('settings.tokens.revokeConfirm'),
    tone: 'danger',
  })
  // 用户取消时直接返回
  if (!confirmed) return
  // 清空旧错误提示
  err.value = ''
  try {
    // 调用删除/撤销令牌接口
    await api(`/api/v1/tokens/${item.id}`, { method: 'DELETE' })
    // 刷新令牌列表
    await load()
  } catch (e) {
    // 写入撤销失败错误提示
    err.value = e instanceof ApiClientError ? e.message : t('settings.tokens.revokeFailed')
  }
}

/**
 * 将指定文本写入系统剪贴板并在成功后显示提示。
 *
 * @param text 待复制的明文字符串
 */
function copy(text: string) {
  // 调用浏览器剪贴板 API 并在完成后提示已复制
  void navigator.clipboard?.writeText(text).then(() => {
    notice.value = t('settings.common.copiedClipboard')
  })
}

// 组件挂载时自动拉取令牌与空间数据
onMounted(() => void load())
</script>

<template>
  <!-- API / MCP 访问令牌管理主面板 -->
  <div class="panel">
    <!-- 顶部标题与新建令牌按钮区 -->
    <div class="head-row">
      <div>
        <h1>{{ t('settings.tokens.title') }}</h1>
        <p class="muted">{{ t('settings.tokens.subtitlePrefix') }} <code>/mcp</code> {{ t('settings.tokens.subtitleSuffix') }}</p>
      </div>
      <!-- 切换展开新建令牌表单按钮 -->
      <button type="button" class="primary" @click="formOpen = !formOpen">
        <Plus :size="15" />
        {{ t('settings.tokens.createBtn') }}
      </button>
    </div>

    <!-- 错误提示横幅 -->
    <p v-if="err" class="err-banner">{{ err }}</p>
    <!-- 成功提示横幅 -->
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <!-- 新创建令牌的一次性明文展示框 -->
    <section v-if="createdPlaintext" class="secret-box">
      <strong>{{ t('settings.tokens.secretBannerTitle') }}</strong>
      <!-- 明文令牌值与一键复制按钮行 -->
      <div class="secret-line">
        <code>{{ createdPlaintext }}</code>
        <button type="button" class="ghost" @click="copy(createdPlaintext)">
          <Copy :size="14" />
          {{ t('common.actions.copy') }}
        </button>
      </div>
    </section>

    <!-- 新建令牌折叠卡片表单 -->
    <section v-if="formOpen" class="card">
      <!-- 令牌创建提交表单 -->
      <form class="form" @submit.prevent="createToken">
        <!-- 令牌名称输入 -->
        <label>{{ t('settings.tokens.nameLabel') }}<input v-model="name" required maxlength="80" :placeholder="t('settings.tokens.namePlaceholder')" /></label>
        <!-- 权限作用域多选区及说明 -->
        <div class="field">
          <span>{{ t('settings.tokens.scopesLabel') }}</span>
          <div class="checks">
            <label v-for="s in ['read', 'mcp', 'write', 'inbox', 'checkin']" :key="s" class="chk">
              <input type="checkbox" :checked="scopes.includes(s)" @change="toggleScope(s)" />
              {{ s }}
            </label>
          </div>
          <small class="muted">{{ t('settings.tokens.scopesHintPrefix') }}<code>kb_search</code> / <code>kb_read_document</code> / <code>kb_ask</code>{{ t('settings.tokens.scopesHintReadNeed') }} <code>read</code> {{ t('settings.tokens.scopesHintOr') }} <code>mcp</code>{{ t('settings.tokens.scopesHintWriteMid') }}<code>kb_create_doc</code> {{ t('settings.tokens.scopesHintNeed') }} <code>write</code>, <code>kb_inbox_add</code> {{ t('settings.tokens.scopesHintNeed') }} <code>inbox</code>, <code>kb_checkin</code> {{ t('settings.tokens.scopesHintNeed') }} <code>checkin</code>{{ t('settings.tokens.scopesHintSuffix') }}</small>
        </div>
        <!-- 可访问空间白名单多选区 -->
        <div class="field">
          <span>{{ t('settings.tokens.allowedSpacesLabel') }}</span>
          <div class="checks">
            <label v-for="sp in allSpaces" :key="sp.id" class="chk">
              <input type="checkbox" :checked="selectedSpaces.includes(sp.id)" @change="toggleSpace(sp.id)" />
              {{ sp.name }} ({{ sp.space_type === 'personal' ? t('settings.spaceTypes.personal') : t('settings.spaceTypes.team') }})
            </label>
          </div>
        </div>
        <!-- 过期天数输入 -->
        <label>{{ t('settings.tokens.expiresLabel') }}<input v-model.number="expiresInDays" type="number" min="1" max="3650" /></label>
        <!-- 表单取消与生成按钮组 -->
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="submit" class="primary" :disabled="saving">{{ saving ? t('settings.tokens.generating') : t('settings.tokens.generateBtn') }}</button>
        </div>
      </form>
    </section>

    <!-- 已有令牌列表加载态、空态与卡片列表 -->
    <div v-if="loading" class="muted">{{ t('common.actions.loading') }}</div>
    <div v-else-if="!items.length" class="card muted">{{ t('settings.tokens.empty') }}</div>
    <div v-else class="list">
      <!-- 单条令牌卡片行 -->
      <article v-for="item in items" :key="item.id" class="card row">
        <!-- 令牌名称、脱敏前缀及元信息 -->
        <div>
          <div class="title-line">
            <KeyRound :size="14" />
            <strong>{{ item.name }}</strong>
            <code>{{ item.token_prefix }}…</code>
          </div>
          <p class="meta">
            Scopes: {{ item.scopes.join(', ') }} ·
            {{ t('settings.tokens.metaSpaces') }}: {{ item.allowed_spaces.length ? t('settings.tokens.limitedSpaces', { count: item.allowed_spaces.length }) : t('settings.tokens.allSpaces') }} ·
            {{ t('settings.tokens.metaLastUsed') }}: {{ item.last_used_at ? formatDateTime(item.last_used_at) : t('settings.tokens.neverUsed') }}
            <!-- 存在到期时间时追加展示 -->
            <template v-if="item.expires_at"> · {{ t('settings.tokens.metaExpires') }}: {{ formatDate(item.expires_at) }}</template>
          </p>
        </div>
        <!-- 撤销令牌危险操作按钮 -->
        <button type="button" class="ghost danger" @click="revoke(item)">
          <Trash2 :size="14" />
          {{ t('settings.tokens.revokeBtn') }}
        </button>
      </article>
    </div>

    <!-- MCP 客户端 JSON 配置示例卡片 -->
    <section class="card">
      <!-- 示例标题与复制 JSON 按钮行 -->
      <div class="snippet-head">
        <strong>{{ t('settings.tokens.snippetTitle') }}</strong>
        <button type="button" class="ghost" @click="copy(mcpConfigSnippet)">
          <Copy :size="14" />
          {{ t('settings.tokens.copyJson') }}
        </button>
      </div>
      <!-- 格式化后的 JSON 配置代码块 -->
      <pre>{{ mcpConfigSnippet }}</pre>
    </section>
  </div>
</template>

<style scoped>
/* 面板根容器与基础网格间距 */
.panel { display: grid; gap: 16px; }
/* 头部、配置示例标题与明文令牌行弹性对齐布局 */
.head-row, .snippet-head, .secret-line { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
/* 通用卡片与明文提示框基础外观 */
.card, .secret-box { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
/* 一次性明文令牌警示配色与长串换行 */
.secret-box { border-color: var(--accent-warning); background: color-mix(in srgb, var(--accent-warning) 10%, var(--bg-surface)); }
.secret-line code { flex: 1; background: var(--bg-canvas); padding: 8px 10px; border-radius: 8px; word-break: break-all; }
/* 新建令牌表单及多选组样式 */
.form { display: grid; gap: 12px; }
.form label, .field { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
.checks { display: flex; flex-wrap: wrap; gap: 10px; color: var(--text-primary); font-size: 13px; }
.chk { display: inline-flex; align-items: center; gap: 6px; color: var(--text-primary); }
/* 文本与数字输入框外观 */
input[type='text'], input[type='number'], input:not([type]) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
/* 令牌列表与行内元素布局 */
.list { display: grid; gap: 10px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.title-line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.title-line code { font-size: 12px; background: var(--bg-canvas); padding: 2px 6px; border-radius: 4px; }
.meta { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
/* MCP JSON 配置代码块滚动容器 */
pre { margin: 0; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 12px; overflow: auto; font-size: 12px; }
/* 错误与成功提示横幅样式 */
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
/* 主按钮与次级/危险按钮样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
</style>