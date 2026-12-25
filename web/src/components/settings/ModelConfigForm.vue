<script setup lang="ts">
import { ref, watch } from 'vue'

export type ModelType = 'chat' | 'embedding' | 'rerank' | 'vlm'

export type ModelPreset = {
  id: string
  label: string
  provider: string
  base_url: string
  is_local: boolean
  default_chat: string
  default_embed: string
  default_embed_dim?: number
  default_rerank?: string
  default_vlm?: string
}

export type ModelFormInitial = {
  name?: string
  model_types: ModelType[]
  default_for: ModelType[]
  provider?: string
  base_url?: string
  model_identifier?: string
  embedding_dim?: number | null
  is_local?: boolean
  extra_config?: Record<string, unknown> | null
}

const props = defineProps<{
  isEdit: boolean
  presets: ModelPreset[]
  initial: ModelFormInitial
  saving: boolean
}>()

const emit = defineEmits<{
  (e: 'submit', payload: Record<string, unknown>): void
  (e: 'cancel'): void
}>()

const typeMeta: { id: ModelType; short: string; label: string; desc: string }[] = [
  { id: 'chat', short: 'Chat', label: 'Chat 对话', desc: '流式问答与写作' },
  { id: 'embedding', short: 'Embedding', label: 'Embedding 向量', desc: '分块向量化检索' },
  { id: 'rerank', short: 'Rerank', label: 'Rerank 重排', desc: '混合检索精排' },
  { id: 'vlm', short: 'VLM', label: 'VLM 视觉', desc: 'OCR 与架构识别' },
]

const typeOrder: ModelType[] = ['chat', 'embedding', 'rerank', 'vlm']

const formName = ref('')
const formProvider = ref('ollama')
const formBaseURL = ref('http://127.0.0.1:11434')
const formIdentifier = ref('')
const formAPIKey = ref('')
const formEmbedDim = ref<number | undefined>(undefined)
const formReasoningEffort = ref('')
const formMaxTokens = ref<number | undefined>(undefined)
const formIsLocal = ref(true)
const formModelTypes = ref<ModelType[]>(['chat'])
const formDefaultFor = ref<ModelType[]>([])
const formHint = ref('')

function orderTypes(list: ModelType[]): ModelType[] {
  return typeOrder.filter((t) => list.includes(t))
}

function hydrate() {
  const initTypes = props.initial.model_types?.length ? orderTypes(props.initial.model_types) : (['chat'] as ModelType[])
  formName.value = props.initial.name ?? ''
  formProvider.value = props.initial.provider ?? 'ollama'
  formBaseURL.value = props.initial.base_url ?? 'http://127.0.0.1:11434'
  formIdentifier.value = props.initial.model_identifier ?? defaultIdentifierFor(initTypes)
  formAPIKey.value = ''
  formEmbedDim.value = props.initial.embedding_dim ?? (initTypes.includes('embedding') ? 1024 : undefined)
  const extra = props.initial.extra_config && typeof props.initial.extra_config === 'object' ? props.initial.extra_config : {}
  formReasoningEffort.value = typeof extra.reasoning_effort === 'string' ? extra.reasoning_effort : ''
  formMaxTokens.value = typeof extra.max_tokens === 'number' && Number.isInteger(extra.max_tokens) && extra.max_tokens > 0 ? extra.max_tokens : undefined
  formIsLocal.value = props.initial.is_local ?? true
  formModelTypes.value = initTypes
  formDefaultFor.value = orderTypes((props.initial.default_for ?? []).filter((t) => initTypes.includes(t)))
  formHint.value = ''
}

function defaultIdentifierFor(types: ModelType[]): string {
  if (types.length === 1) {
    if (types[0] === 'embedding') return 'bge-m3'
    if (types[0] === 'rerank') return 'bge-reranker-v2-m3'
    if (types[0] === 'vlm') return 'qwen2.5vl:7b'
  }
  return 'qwen2.5-coder:7b'
}

watch(
  () => [props.isEdit, props.initial],
  () => hydrate(),
  { immediate: true },
)

function toggleType(target: ModelType, event: Event) {
  const input = event.target as HTMLInputElement
  formHint.value = ''
  if (formModelTypes.value.includes(target)) {
    if (formModelTypes.value.length === 1) {
      // 保持选中态与清晰高亮，不置灰，改用内联提示说明约束。
      input.checked = true
      formHint.value = '至少需要保留 1 种支持类型'
      return
    }
    formModelTypes.value = formModelTypes.value.filter((t) => t !== target)
    formDefaultFor.value = formDefaultFor.value.filter((t) => t !== target)
    return
  }
  formModelTypes.value = orderTypes([...formModelTypes.value, target])
}

function toggleDefault(target: ModelType) {
  formHint.value = ''
  if (formDefaultFor.value.includes(target)) {
    formDefaultFor.value = formDefaultFor.value.filter((t) => t !== target)
    return
  }
  if (!formModelTypes.value.includes(target)) {
    formModelTypes.value = orderTypes([...formModelTypes.value, target])
  }
  formDefaultFor.value = orderTypes([...formDefaultFor.value, target])
}

function selectAllTypes() {
  formHint.value = ''
  formModelTypes.value = [...typeOrder]
}

function applyPreset(preset: ModelPreset) {
  formHint.value = ''
  formProvider.value = preset.provider
  formBaseURL.value = preset.base_url
  formIsLocal.value = preset.is_local

  const types = formModelTypes.value
  if (types.length === 1) {
    const only = types[0]
    if (only === 'chat' && preset.default_chat) {
      formIdentifier.value = preset.default_chat
      if (!formName.value) formName.value = `${preset.label} Chat`
    } else if (only === 'embedding' && preset.default_embed) {
      formIdentifier.value = preset.default_embed
      formEmbedDim.value = preset.default_embed_dim
      if (!formName.value) formName.value = `${preset.label} Embedding`
    } else if (only === 'rerank' && preset.default_rerank) {
      formIdentifier.value = preset.default_rerank
      if (!formName.value) formName.value = `${preset.label} Rerank`
    } else if (only === 'vlm' && preset.default_vlm) {
      formIdentifier.value = preset.default_vlm
      if (!formName.value) formName.value = `${preset.label} VLM`
    }
  } else {
    if (!formIdentifier.value) {
      formIdentifier.value = preset.default_chat || preset.default_vlm || preset.default_embed || preset.default_rerank || ''
    }
    if (!formName.value) formName.value = preset.label
  }

  if (types.includes('embedding') && !formEmbedDim.value && preset.default_embed_dim) {
    formEmbedDim.value = preset.default_embed_dim
  }
}

function handleSubmit() {
  if (formModelTypes.value.length === 0) {
    formHint.value = '至少需要保留 1 种支持类型'
    return
  }
  const selectedTypes = orderTypes(formModelTypes.value)
  const selectedDefaults = orderTypes(formDefaultFor.value.filter((t) => selectedTypes.includes(t)))
  const payload: Record<string, unknown> = {
    name: formName.value.trim(),
    model_types: selectedTypes,
    default_for: selectedDefaults,
    provider: formProvider.value.trim(),
    base_url: formBaseURL.value.trim(),
    model_identifier: formIdentifier.value.trim(),
    is_local: formIsLocal.value,
  }
  if (selectedTypes.includes('embedding') && formEmbedDim.value) {
    payload.embedding_dim = Number(formEmbedDim.value)
  }
  const nextExtra: Record<string, unknown> =
    props.initial.extra_config && typeof props.initial.extra_config === 'object' && !Array.isArray(props.initial.extra_config)
      ? { ...props.initial.extra_config }
      : {}
  if (selectedTypes.includes('chat')) {
    const effort = formReasoningEffort.value.trim()
    if (effort) {
      nextExtra.reasoning_effort = effort
    } else {
      delete nextExtra.reasoning_effort
    }
    const maxTok = Number(formMaxTokens.value)
    if (Number.isInteger(maxTok) && maxTok > 0) {
      nextExtra.max_tokens = maxTok
    } else {
      delete nextExtra.max_tokens
    }
  }
  payload.extra_config = nextExtra
  if (!props.isEdit || formAPIKey.value.trim()) {
    payload.api_key = formAPIKey.value.trim()
  }
  emit('submit', payload)
}
</script>

<template>
  <section class="form-panel" :class="{ inline: isEdit }">
    <div class="form-head">
      <h3>{{ isEdit ? '编辑模型配置' : '新增模型' }}</h3>
      <button type="button" class="link-btn" @click="emit('cancel')">收起</button>
    </div>

    <div class="presets">
      <span class="muted">快速预设：</span>
      <button v-for="p in presets" :key="p.id" type="button" class="chip" @click="applyPreset(p)">
        {{ p.label }}
      </button>
    </div>

    <form class="grid-form" @submit.prevent="handleSubmit">
      <div class="full cap-section">
        <div class="cap-section-head">
          <span class="group-label">能力与默认设置（可多选，共用同一地址与模型标识）</span>
          <button
            v-if="formModelTypes.length < typeOrder.length"
            type="button"
            class="link-btn"
            @click="selectAllTypes"
          >
            全选四种
          </button>
        </div>
        <div class="cap-matrix">
          <div
            v-for="meta in typeMeta"
            :key="meta.id"
            class="cap-card"
            :class="{ enabled: formModelTypes.includes(meta.id), defaulted: formDefaultFor.includes(meta.id) }"
          >
            <div class="cap-card-top">
              <strong>{{ meta.label }}</strong>
              <span>{{ meta.desc }}</span>
            </div>
            <label class="cap-toggle">
              <input
                type="checkbox"
                :checked="formModelTypes.includes(meta.id)"
                @change="toggleType(meta.id, $event)"
              />
              <span>启用此类型</span>
            </label>
            <label class="cap-toggle default-toggle">
              <input
                type="checkbox"
                :checked="formDefaultFor.includes(meta.id)"
                @change="toggleDefault(meta.id)"
              />
              <span>设为默认</span>
            </label>
          </div>
        </div>
        <p v-if="formHint" class="hint-warn">{{ formHint }}</p>
        <p v-else-if="formModelTypes.length > 1" class="hint-note">
          已启用 {{ formModelTypes.length }} 种能力，将共用下方 Base URL 与模型标识；请确认上游同一模型 ID 支持所选协议。
        </p>
      </div>

      <label>显示名称<input v-model="formName" required placeholder="例如：本地 Ollama bge-m3" /></label>
      <label>提供方标识<input v-model="formProvider" required placeholder="ollama / openai / deepseek" /></label>
      <label class="full">Base URL<input v-model="formBaseURL" required placeholder="http://127.0.0.1:11434 或 https://api.openai.com/v1" /></label>
      <label :class="{ full: !formModelTypes.includes('embedding') }">
        模型标识
        <input v-model="formIdentifier" required placeholder="bge-m3 / qwen2.5-coder:7b" />
      </label>
      <label v-if="formModelTypes.includes('embedding')">
        向量维度（可选，探活自动检测）
        <input v-model.number="formEmbedDim" type="number" min="1" placeholder="768 / 1024 / 1536" />
      </label>
      <template v-if="formModelTypes.includes('chat')">
        <label>
          思考强度 reasoning_effort（可选）
          <select v-model="formReasoningEffort">
            <option value="">默认（MiniMax-M4 自动为 low）</option>
            <option value="low">low</option>
            <option value="medium">medium</option>
            <option value="high">high</option>
            <option value="xhigh">xhigh</option>
            <option value="max">max</option>
          </select>
        </label>
        <label>
          最大输出 max_tokens（可选）
          <input v-model.number="formMaxTokens" type="number" min="1" step="1" placeholder="默认 4096（MiniMax-M4 为 16384）" />
        </label>
      </template>
      <label class="full">
        API Key {{ isEdit ? '（留空保留原密钥）' : '（本地 Ollama 可留空）' }}
        <input v-model="formAPIKey" type="password" autocomplete="new-password" placeholder="sk-..." />
      </label>
      <label class="checkbox full"><input v-model="formIsLocal" type="checkbox" /> 本地/内网私有模型（如 Ollama / vLLM）</label>

      <div class="form-actions full">
        <button type="button" class="ghost" @click="emit('cancel')">取消</button>
        <button type="submit" class="primary" :disabled="saving">{{ saving ? '保存中…' : '保存配置' }}</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.form-panel { background: var(--bg-surface); border: 1px solid var(--border-strong); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
.form-panel.inline { border-top: 0; border-top-left-radius: 0; border-top-right-radius: 0; background: color-mix(in srgb, var(--bg-elevated) 55%, var(--bg-surface)); border-color: var(--border-subtle); }
.form-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.form-head h3 { margin: 0; font-size: 14px; color: var(--text-primary); }
.link-btn { border: 0; background: transparent; color: var(--text-secondary); font-size: 12px; cursor: pointer; padding: 2px 4px; text-decoration: underline; text-underline-offset: 2px; }
.link-btn:hover { color: var(--text-primary); }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.presets { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
.chip:hover { border-color: var(--border-strong); background: var(--bg-elevated); }
.grid-form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.grid-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
.grid-form label.full, .form-actions.full, .cap-section.full { grid-column: 1 / -1; }
.grid-form label.checkbox { display: flex; align-items: center; gap: 8px; color: var(--text-primary); }
.grid-form input[type='text'], .grid-form input[type='password'], .grid-form input[type='number'], .grid-form input:not([type]), .grid-form select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
.cap-section { display: grid; gap: 8px; }
.cap-section-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.group-label { font-size: 12px; color: var(--text-muted); }
.cap-matrix { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
.cap-card { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 10px; padding: 10px; display: grid; gap: 7px; }
.cap-card.enabled { border-color: var(--border-strong); background: var(--accent-soft); }
.cap-card.defaulted { border-color: var(--accent-success); }
.cap-card-top { display: grid; gap: 2px; }
.cap-card-top strong { font-size: 12px; color: var(--text-primary); }
.cap-card-top span { font-size: 11px; color: var(--text-muted); }
.grid-form .cap-toggle { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-primary); cursor: pointer; user-select: none; }
.grid-form .cap-toggle.default-toggle { color: var(--text-secondary); }
.cap-card.defaulted .cap-toggle.default-toggle { color: var(--accent-success); font-weight: 500; }
.hint-note, .hint-warn { margin: 0; font-size: 12px; }
.hint-note { color: var(--text-muted); }
.hint-warn { color: var(--accent-warning); }
.form-actions { display: flex; justify-content: flex-end; gap: 8px; }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled { opacity: 0.65; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
@media (max-width: 900px) {
  .cap-matrix { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .grid-form { grid-template-columns: 1fr; }
}
@media (max-width: 520px) {
  .cap-matrix { grid-template-columns: 1fr; }
}
</style>
