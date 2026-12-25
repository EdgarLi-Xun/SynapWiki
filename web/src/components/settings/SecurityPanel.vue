<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { CheckCircle2, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore, type SpaceItem } from '../../stores/space'

type StaleDocItem = {
  id: string
  space_id: string
  space_name: string
  title: string
  status: string
  review_cycle_days: number | null
  last_verified_at: string | null
  next_review_at: string | null
  secret_scan_state: string
}

const spaces = useSpaceStore()
const router = useRouter()
const staleDocs = ref<StaleDocItem[]>([])
const loading = ref(false)
const err = ref('')
const notice = ref('')

const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

function readPolicy(sp: SpaceItem, key: 'secret_scan_enabled' | 'cloud_redaction_enabled'): boolean {
  const settings = (sp as SpaceItem & { settings?: Record<string, unknown> }).settings
  if (!settings || typeof settings[key] !== 'boolean') return true
  return settings[key] as boolean
}

function readStrSetting(sp: SpaceItem, key: 'custom_domain' | 'brand_accent' | 'brand_logo'): string {
  const settings = (sp as SpaceItem & { settings?: Record<string, unknown> }).settings
  return settings && typeof settings[key] === 'string' ? (settings[key] as string) : ''
}

async function saveStrSetting(sp: SpaceItem, key: 'custom_domain' | 'brand_accent' | 'brand_logo', value: string) {
  err.value = ''
  notice.value = ''
  const currentSettings = { ...(((sp as SpaceItem & { settings?: Record<string, unknown> }).settings) || {}) }
  currentSettings[key] = value.trim()
  try {
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ settings: currentSettings }),
    })
    const label = key === 'custom_domain' ? '自定义域名' : key === 'brand_logo' ? '公开站 Logo' : '品牌主色'
    notice.value = `已保存空间「${sp.name}」${label}`
    await spaces.load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '保存失败（需空间管理权限）'
  }
}

async function load() {
  loading.value = true
  err.value = ''
  try {
    const [, stale] = await Promise.all([
      spaces.load(),
      api<StaleDocItem[]>('/api/v1/documents/stale'),
    ])
    staleDocs.value = stale
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载安全与保鲜状态失败'
  } finally {
    loading.value = false
  }
}

async function togglePolicy(sp: SpaceItem, key: 'secret_scan_enabled' | 'cloud_redaction_enabled') {
  err.value = ''
  notice.value = ''
  const currentSettings = { ...(((sp as SpaceItem & { settings?: Record<string, unknown> }).settings) || {}) }
  const nextVal = !readPolicy(sp, key)
  currentSettings[key] = nextVal
  try {
    await api(`/api/v1/spaces/${sp.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ settings: currentSettings }),
    })
    notice.value = `已更新空间「${sp.name}」安全策略`
    await spaces.load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '更新空间安全策略失败（需空间管理权限）'
  }
}

async function verifyDoc(docId: string) {
  err.value = ''
  try {
    await api(`/api/v1/documents/${docId}/verify`, { method: 'POST', body: JSON.stringify({}) })
    notice.value = '已标记为仍有效并续期复审周期'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '续期失败'
  }
}

function openDoc(docId: string) {
  void router.push({ path: '/app', query: { doc: docId } })
}

onMounted(() => void load())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>安全与文档保鲜</h1>
        <p class="muted">配置各空间 Secret Scanning 阻断与云端 LLM 动态脱敏代理，并统一复核过期或废弃文档。</p>
      </div>
      <button type="button" class="ghost" @click="load">
        <RefreshCw :size="14" />
        刷新
      </button>
    </div>

    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <section class="card">
      <div class="card-title"><ShieldCheck :size="16" /><strong>空间安全策略</strong></div>
      <p v-if="!allSpaces.length" class="muted">暂无可管理空间。</p>
      <div v-for="sp in allSpaces" :key="sp.id" class="space-row">
        <div>
          <strong>{{ sp.name }}</strong>
          <span class="pill">{{ sp.space_type === 'personal' ? '个人' : '团队' }}</span>
        </div>
        <div class="toggles">
          <label class="chk">
            <input type="checkbox" :checked="readPolicy(sp, 'secret_scan_enabled')" @change="togglePolicy(sp, 'secret_scan_enabled')" />
            发布/分享/导出前密钥扫描
          </label>
          <label class="chk">
            <input type="checkbox" :checked="readPolicy(sp, 'cloud_redaction_enabled')" @change="togglePolicy(sp, 'cloud_redaction_enabled')" />
            云端 LLM 脱敏代理
          </label>
          <input
            class="sm-input"
            :value="readStrSetting(sp, 'custom_domain')"
            placeholder="自定义公开域名（如 docs.example.com）"
            @blur="saveStrSetting(sp, 'custom_domain', ($event.target as HTMLInputElement).value)"
          />
          <input
            class="sm-input"
            :value="readStrSetting(sp, 'brand_logo')"
            placeholder="公开站 Logo URL（https:// 或 /p/...）"
            @blur="saveStrSetting(sp, 'brand_logo', ($event.target as HTMLInputElement).value)"
          />
          <input
            class="sm-input color-in"
            type="color"
            :value="readStrSetting(sp, 'brand_accent') || '#3B82F6'"
            title="空间品牌主色"
            @change="saveStrSetting(sp, 'brand_accent', ($event.target as HTMLInputElement).value)"
          />
        </div>
      </div>
    </section>

    <section class="card">
      <strong>待复核 / 过期文档清单</strong>
      <div v-if="loading" class="muted">加载中…</div>
      <p v-else-if="!staleDocs.length" class="muted">所有可访问文档均在有效期内。</p>
      <div v-else class="stale-list">
        <div v-for="item in staleDocs" :key="item.id" class="stale-row">
          <div class="stale-info">
            <button type="button" class="link-btn" @click="openDoc(item.id)">{{ item.title }}</button>
            <span class="meta">
              {{ item.space_name }} · 状态 {{ item.status }}
              <template v-if="item.next_review_at"> · 应复审 {{ new Date(item.next_review_at).toLocaleDateString() }}</template>
            </span>
          </div>
          <button type="button" class="ghost" @click="verifyDoc(item.id)">
            <CheckCircle2 :size="14" />
            验证仍有效
          </button>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .space-row, .stale-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { margin: 0; font-size: 13px; color: var(--text-muted); }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
.card-title { display: inline-flex; align-items: center; gap: 6px; }
.space-row, .stale-row { border-top: 1px solid var(--border-subtle); padding-top: 10px; }
.toggles { display: flex; flex-wrap: wrap; gap: 14px; font-size: 13px; }
.chk { display: inline-flex; align-items: center; gap: 6px; }
.sm-input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 4px 8px; font-size: 12px; width: 220px; }
.sm-input.color-in { width: 34px; height: 26px; padding: 2px; cursor: pointer; }
.pill { margin-left: 6px; font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
.stale-list { display: grid; gap: 6px; }
.stale-info { display: grid; gap: 2px; }
.link-btn { border: 0; background: transparent; color: var(--accent-primary); text-align: left; padding: 0; font-weight: 600; cursor: pointer; font-size: 14px; }
.meta { font-size: 12px; color: var(--text-muted); }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
.ghost { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; cursor: pointer; font-size: 12px; }
</style>