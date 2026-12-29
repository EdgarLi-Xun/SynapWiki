<script setup lang="ts">
/**
 * 模型配置表单组件
 * 支持新增或行内编辑模型连接配置，包含能力矩阵多选、默认能力设置、供应商预设填充与聊天扩展参数编辑。
 */
// 引入 Vue 计算属性、响应式引用与侦听器
import { computed, ref, watch } from 'vue'
// 引入国际化文案方法
import { useI18n } from 'vue-i18n'
// 引入全局警告确认弹窗
import { confirmDialog } from '../ui/dialog'

/**
 * 支持的模型能力类型枚举
 */
export type ModelType = 'chat' | 'embedding' | 'rerank' | 'vlm'

/**
 * 模型供应商预设配置类型
 */
export type ModelPreset = {
  /** 预设唯一标识 */
  id: string
  /** 预设按钮展示名称 */
  label: string
  /** 供应商协议标识 */
  provider: string
  /** 默认服务基础地址 */
  base_url: string
  /** 是否默认标记为本地部署 */
  is_local: boolean
  /** 预设默认对话模型标识 */
  default_chat: string
  /** 预设默认向量模型标识 */
  default_embed: string
  /** 预设默认向量维度（可选） */
  default_embed_dim?: number
  /** 预设默认重排模型标识（可选） */
  default_rerank?: string
  /** 预设默认视觉语言模型标识（可选） */
  default_vlm?: string
}

/**
 * 表单初始化数据结构
 */
export type ModelFormInitial = {
  /** 显示名称（可选） */
  name?: string
  /** 已启用的模型能力类型列表 */
  model_types: ModelType[]
  /** 设为默认的能力类型列表 */
  default_for: ModelType[]
  /** 供应商标识（可选） */
  provider?: string
  /** 服务基础地址（可选） */
  base_url?: string
  /** 模型标识（可选） */
  model_identifier?: string
  /** 向量维度（可选，可为 null） */
  embedding_dim?: number | null
  /** 是否为本地模型（可选） */
  is_local?: boolean
  /** 扩展配置对象（可选，可为 null） */
  extra_config?: Record<string, unknown> | null
}

/**
 * 组件入参定义
 */
const props = defineProps<{
  /** 是否为编辑模式（true: 编辑，false: 新增） */
  isEdit: boolean
  /** 可选供应商预设列表 */
  presets: ModelPreset[]
  /** 表单初始化数据 */
  initial: ModelFormInitial
  /** 是否处于保存提交中 */
  saving: boolean
}>()

/**
 * 组件事件定义
 */
const emit = defineEmits<{
  /** 提交表单时抛出清洗后的配置载荷 */
  (e: 'submit', payload: Record<string, unknown>): void
  /** 点击取消或收起时通知父组件 */
  (e: 'cancel'): void
}>()

// 解构国际化翻译函数
const { t } = useI18n()

// 四类模型能力的元信息定义（随语言环境动态计算）
const typeMeta = computed<{ id: ModelType; short: string; label: string; desc: string }[]>(() => [
  // 对话能力元信息
  { id: 'chat', short: 'Chat', label: t('settings.models.types.chat.label'), desc: t('settings.models.types.chat.formDesc') },
  // 向量嵌入能力元信息
  { id: 'embedding', short: 'Embedding', label: t('settings.models.types.embedding.label'), desc: t('settings.models.types.embedding.formDesc') },
  // 重排能力元信息
  { id: 'rerank', short: 'Rerank', label: t('settings.models.types.rerank.label'), desc: t('settings.models.types.rerank.formDesc') },
  // 视觉语言能力元信息
  { id: 'vlm', short: 'VLM', label: t('settings.models.types.vlm.label'), desc: t('settings.models.types.vlm.formDesc') },
])

// 模型能力标准展示与提交排序
const typeOrder: ModelType[] = ['chat', 'embedding', 'rerank', 'vlm']

// 表单字段：显示名称
const formName = ref('')
// 表单字段：供应商标识，默认 ollama
const formProvider = ref('ollama')
// 表单字段：服务基础地址，默认本地 Ollama 地址
const formBaseURL = ref('http://127.0.0.1:11434')
// 表单字段：模型标识符
const formIdentifier = ref('')
// 表单字段：API Key（编辑态留空则不覆盖原值）
const formAPIKey = ref('')
// 表单字段：向量嵌入维度
const formEmbedDim = ref<number | undefined>(undefined)
// 表单字段：对话模型思考强度扩展参数
const formReasoningEffort = ref('')
// 表单字段：对话模型最大输出 Token 扩展参数
const formMaxTokens = ref<number | undefined>(undefined)
// 表单字段：是否为本地部署模型
const formIsLocal = ref(true)
// 表单字段：已启用能力类型集合
const formModelTypes = ref<ModelType[]>(['chat'])
// 表单字段：设为默认的能力类型集合
const formDefaultFor = ref<ModelType[]>([])
// 表单约束或校验内联提示文案
const formHint = ref('')
// 检测是否混选了生成类（chat/vlm）与向量/精排类（embedding/rerank），防止将对话模型误设为 Embedding 或 Rerank
const hasProtocolMixWarning = computed(() => {
  const types = formModelTypes.value
  return (types.includes('embedding') || types.includes('rerank')) && (types.includes('chat') || types.includes('vlm'))
})

/**
 * 按标准顺序对能力类型列表进行过滤与排序
 * @param list 待排序的能力类型数组
 * @return 按 typeOrder 排列后的去重能力列表
 */
function orderTypes(list: ModelType[]): ModelType[] {
  // 依据标准顺序保留存在于输入数组中的类型
  return typeOrder.filter((t) => list.includes(t))
}

/**
 * 使用外部传入的 initial 属性回填并重置全部表单状态
 */
function hydrate() {
  // 规范化初始启用能力列表，缺省时回退到对话能力
  const initTypes = props.initial.model_types?.length ? orderTypes(props.initial.model_types) : (['chat'] as ModelType[])
  // 回填显示名称
  formName.value = props.initial.name ?? ''
  // 回填供应商标识
  formProvider.value = props.initial.provider ?? 'ollama'
  // 回填基础地址
  formBaseURL.value = props.initial.base_url ?? 'http://127.0.0.1:11434'
  // 回填模型标识，缺失时根据能力生成默认标识
  formIdentifier.value = props.initial.model_identifier ?? defaultIdentifierFor(initTypes)
  // 重置 API Key 输入框，防止编辑态残留旧输入
  formAPIKey.value = ''
  // 回填向量维度，启用向量能力且缺省时默认 1024
  formEmbedDim.value = props.initial.embedding_dim ?? (initTypes.includes('embedding') ? 1024 : undefined)
  // 安全提取扩展配置对象
  const extra = props.initial.extra_config && typeof props.initial.extra_config === 'object' ? props.initial.extra_config : {}
  // 提取思考强度字符串参数
  formReasoningEffort.value = typeof extra.reasoning_effort === 'string' ? extra.reasoning_effort : ''
  // 提取正整数类型的最大输出 Token 参数
  formMaxTokens.value = typeof extra.max_tokens === 'number' && Number.isInteger(extra.max_tokens) && extra.max_tokens > 0 ? extra.max_tokens : undefined
  // 回填是否本地模型标记
  formIsLocal.value = props.initial.is_local ?? true
  // 回填已启用能力类型列表
  formModelTypes.value = initTypes
  // 仅保留同时属于已启用列表的默认能力项
  formDefaultFor.value = orderTypes((props.initial.default_for ?? []).filter((t) => initTypes.includes(t)))
  // 清空内联提示文案
  formHint.value = ''
}

/**
 * 根据能力类型集合返回推荐的默认模型标识符
 * @param types 当前启用的能力类型列表
 * @return 默认模型标识字符串
 */
function defaultIdentifierFor(types: ModelType[]): string {
  // 单一能力时按对应类型返回常见默认模型名
  if (types.length === 1) {
    if (types[0] === 'embedding') return 'bge-m3'
    if (types[0] === 'rerank') return 'bge-reranker-v2-m3'
    if (types[0] === 'vlm') return 'qwen2.5vl:7b'
  }
  // 对话或多能力组合默认回退到 qwen2.5-coder:7b
  return 'qwen2.5-coder:7b'
}

// 监听编辑模式或初始化数据变更并立即同步回填表单
watch(
  () => [props.isEdit, props.initial],
  () => hydrate(),
  { immediate: true },
)

/**
 * 切换指定模型能力类型的启用状态
 * @param target 目标模型能力类型
 * @param event 复选框变更事件
 */
function toggleType(target: ModelType, event: Event) {
  // 获取触发变更的复选框元素
  const input = event.target as HTMLInputElement
  // 清空上次操作提示
  formHint.value = ''
  // 已启用时尝试取消勾选
  if (formModelTypes.value.includes(target)) {
    // 至少保留一种能力类型
    if (formModelTypes.value.length === 1) {
      // 保持选中态与清晰高亮，不置灰，改用内联提示说明约束。
      input.checked = true
      formHint.value = t('settings.models.form.minOneType')
      return
    }
    // 移除目标启用能力及对应的默认能力标记
    formModelTypes.value = formModelTypes.value.filter((t) => t !== target)
    formDefaultFor.value = formDefaultFor.value.filter((t) => t !== target)
    return
  }
  // 未启用时加入并按标准顺序排列
  formModelTypes.value = orderTypes([...formModelTypes.value, target])
}

/**
 * 切换指定模型能力类型的默认选中状态
 * @param target 目标模型能力类型
 */
function toggleDefault(target: ModelType) {
  // 清空上次操作提示
  formHint.value = ''
  // 已是默认时取消该类型的默认状态
  if (formDefaultFor.value.includes(target)) {
    formDefaultFor.value = formDefaultFor.value.filter((t) => t !== target)
    return
  }
  // 若目标能力尚未启用则自动一并启用
  if (!formModelTypes.value.includes(target)) {
    formModelTypes.value = orderTypes([...formModelTypes.value, target])
  }
  // 将目标类型加入默认能力列表并排序
  formDefaultFor.value = orderTypes([...formDefaultFor.value, target])
}

/**
 * 一键启用全部四种模型能力类型
 */
function selectAllTypes() {
  // 清空提示文案
  formHint.value = ''
  // 克隆标准顺序数组作为全选结果
  formModelTypes.value = [...typeOrder]
}

/**
 * 应用用户点击的供应商预设以快速填充连接参数与默认模型
 * @param preset 选中的供应商预设配置
 */
function applyPreset(preset: ModelPreset) {
  // 清空提示并填入基础连接信息
  formHint.value = ''
  formProvider.value = preset.provider
  formBaseURL.value = preset.base_url
  formIsLocal.value = preset.is_local

  // 读取当前启用的能力列表以决定默认模型标识填充策略
  const types = formModelTypes.value
  if (types.length === 1) {
    // 单能力模式下精准匹配预设中的对应模型名与推荐显示名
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
    // 多能力组合模式下仅在字段为空时回填首个可用默认模型与预设名
    if (!formIdentifier.value) {
      formIdentifier.value = preset.default_chat || preset.default_vlm || preset.default_embed || preset.default_rerank || ''
    }
    if (!formName.value) formName.value = preset.label
  }

  // 包含向量能力且维度未填时补齐预设默认向量维度
  if (types.includes('embedding') && !formEmbedDim.value && preset.default_embed_dim) {
    formEmbedDim.value = preset.default_embed_dim
  }
}

/**
 * 校验并组装提交载荷，通过 submit 事件抛出给父组件
 */
async function handleSubmit() {
  // 校验至少启用了一种模型能力
  if (formModelTypes.value.length === 0) {
    formHint.value = t('settings.models.form.minOneType')
    return
  }
  // 混选对话/视觉与向量/精排能力时弹出二次确认，避免将纯 Chat 模型误配为 Embedding 或 Rerank
  if (hasProtocolMixWarning.value) {
    const confirmed = await confirmDialog({
      title: t('settings.models.form.protocolMixConfirmTitle'),
      message: t('settings.models.form.protocolMixConfirmMsg'),
      confirmText: t('settings.models.form.protocolMixConfirmBtn'),
      tone: 'warning',
    })
    if (!confirmed) return
  }
  // 规范化已选能力及与之匹配的默认能力集合
  const selectedTypes = orderTypes(formModelTypes.value)
  const selectedDefaults = orderTypes(formDefaultFor.value.filter((t) => selectedTypes.includes(t)))
  // 组装基础提交载荷
  const payload: Record<string, unknown> = {
    name: formName.value.trim(),
    model_types: selectedTypes,
    default_for: selectedDefaults,
    provider: formProvider.value.trim(),
    base_url: formBaseURL.value.trim(),
    model_identifier: formIdentifier.value.trim(),
    is_local: formIsLocal.value,
  }
  // 仅在启用向量能力且填写有效维度时附带 embedding_dim
  if (selectedTypes.includes('embedding') && formEmbedDim.value) {
    payload.embedding_dim = Number(formEmbedDim.value)
  }
  // 浅拷贝原有扩展配置以保留未知键
  const nextExtra: Record<string, unknown> =
    props.initial.extra_config && typeof props.initial.extra_config === 'object' && !Array.isArray(props.initial.extra_config)
      ? { ...props.initial.extra_config }
      : {}
  // 启用对话能力时同步更新或清理思考强度与最大 Token 配置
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
  // 将合并后的扩展配置写回载荷
  payload.extra_config = nextExtra
  // 新增态始终附带 api_key；编辑态仅在用户填写了新值时提交
  if (!props.isEdit || formAPIKey.value.trim()) {
    payload.api_key = formAPIKey.value.trim()
  }
  // 通知父组件执行保存接口调用
  emit('submit', payload)
}
</script>

<template>
  <!-- 模型配置表单面板容器（编辑态附加 inline 样式） -->
  <section class="form-panel" :class="{ inline: isEdit }">
    <!-- 表单顶部标题与收起按钮栏 -->
    <div class="form-head">
      <h3>{{ isEdit ? t('settings.models.form.editTitle') : t('settings.models.form.createTitle') }}</h3>
      <button type="button" class="link-btn" @click="emit('cancel')">{{ t('common.actions.collapse') }}</button>
    </div>

    <!-- 供应商快捷预设按钮组 -->
    <div class="presets">
      <span class="muted">{{ t('settings.models.form.presetsLabel') }}</span>
      <button v-for="p in presets" :key="p.id" type="button" class="chip" @click="applyPreset(p)">
        {{ p.label }}
      </button>
    </div>

    <!-- 模型配置主表单 -->
    <form class="grid-form" @submit.prevent="handleSubmit">
      <!-- 模型能力矩阵与默认能力配置区 -->
      <div class="full cap-section">
        <div class="cap-section-head">
          <span class="group-label">{{ t('settings.models.form.capSectionLabel') }}</span>
          <!-- 尚未全选时展示一键全选按钮 -->
          <button
            v-if="formModelTypes.length < typeOrder.length"
            type="button"
            class="link-btn"
            @click="selectAllTypes"
          >
            {{ t('settings.models.form.selectAllTypes') }}
          </button>
        </div>
        <!-- 四类能力卡片网格 -->
        <div class="cap-matrix">
          <div
            v-for="meta in typeMeta"
            :key="meta.id"
            class="cap-card"
            :class="{ enabled: formModelTypes.includes(meta.id), defaulted: formDefaultFor.includes(meta.id) }"
          >
            <!-- 能力名称与用途说明 -->
            <div class="cap-card-top">
              <strong>{{ meta.label }}</strong>
              <span>{{ meta.desc }}</span>
            </div>
            <!-- 启用该能力开关 -->
            <label class="cap-toggle">
              <input
                type="checkbox"
                :checked="formModelTypes.includes(meta.id)"
                @change="toggleType(meta.id, $event)"
              />
              <span>{{ t('settings.models.form.enableType') }}</span>
            </label>
            <!-- 设为默认能力开关 -->
            <label class="cap-toggle default-toggle">
              <input
                type="checkbox"
                :checked="formDefaultFor.includes(meta.id)"
                @change="toggleDefault(meta.id)"
              />
              <span>{{ t('settings.models.form.setDefault') }}</span>
            </label>
          </div>
        </div>
        <!-- 能力约束警告、协议混选警告或多能力组合提示 -->
        <p v-if="formHint" class="hint-warn">{{ formHint }}</p>
        <p v-else-if="hasProtocolMixWarning" class="hint-warn">
          {{ t('settings.models.form.protocolMixWarning') }}
        </p>
        <p v-else-if="formModelTypes.length > 1" class="hint-note">
          {{ t('settings.models.form.multiTypeHint', { count: formModelTypes.length }) }}
        </p>
      </div>

      <!-- 显示名称输入 -->
      <label>{{ t('settings.models.form.displayName') }}<input v-model="formName" required :placeholder="t('settings.models.form.displayNamePlaceholder')" /></label>
      <!-- 供应商协议输入 -->
      <label>{{ t('settings.models.form.provider') }}<input v-model="formProvider" required :placeholder="t('settings.models.form.providerPlaceholder')" /></label>
      <!-- 服务基础地址输入 -->
      <label class="full">Base URL<input v-model="formBaseURL" required :placeholder="t('settings.models.form.baseUrlPlaceholder')" /></label>
      <!-- 模型标识符输入 -->
      <label :class="{ full: !formModelTypes.includes('embedding') }">
        {{ t('settings.models.form.modelIdentifier') }}
        <input v-model="formIdentifier" required :placeholder="t('settings.models.form.modelIdentifierPlaceholder')" />
      </label>
      <!-- 向量模型专属：向量维度输入 -->
      <label v-if="formModelTypes.includes('embedding')">
        {{ t('settings.models.form.embeddingDim') }}
        <input v-model.number="formEmbedDim" type="number" min="1" :placeholder="t('settings.models.form.embeddingDimPlaceholder')" />
      </label>
      <!-- 对话模型专属：推理思考强度与最大输出 Token 参数 -->
      <template v-if="formModelTypes.includes('chat')">
        <label>
          {{ t('settings.models.form.reasoningEffort') }}
          <select v-model="formReasoningEffort">
            <option value="">{{ t('settings.models.form.reasoningEffortDefault') }}</option>
            <option value="low">low</option>
            <option value="medium">medium</option>
            <option value="high">high</option>
            <option value="xhigh">xhigh</option>
            <option value="max">max</option>
          </select>
        </label>
        <label>
          {{ t('settings.models.form.maxTokens') }}
          <input v-model.number="formMaxTokens" type="number" min="1" step="1" :placeholder="t('settings.models.form.maxTokensPlaceholder')" />
        </label>
      </template>
      <!-- API Key 密文输入 -->
      <label class="full">
        API Key {{ isEdit ? t('settings.models.form.apiKeyEditHint') : t('settings.models.form.apiKeyCreateHint') }}
        <input v-model="formAPIKey" type="password" autocomplete="new-password" placeholder="sk-..." />
      </label>
      <!-- 本地部署模型勾选项 -->
      <label class="checkbox full"><input v-model="formIsLocal" type="checkbox" /> {{ t('settings.models.form.isLocal') }}</label>

      <!-- 表单底部取消与保存按钮组 -->
      <div class="form-actions full">
        <button type="button" class="ghost" @click="emit('cancel')">{{ t('common.actions.cancel') }}</button>
        <button type="submit" class="primary" :disabled="saving">{{ saving ? t('common.actions.saving') : t('settings.models.form.saveConfig') }}</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
/* 表单外框与行内展开样式 */
.form-panel { background: var(--bg-surface); border: 1px solid var(--border-strong); border-radius: 12px; padding: 16px; display: grid; gap: 12px; }
/* 行内编辑时与上方卡片无缝衔接 */
.form-panel.inline { border-top: 0; border-top-left-radius: 0; border-top-right-radius: 0; background: color-mix(in srgb, var(--bg-elevated) 55%, var(--bg-surface)); border-color: var(--border-subtle); }
/* 表单头部标题栏 */
.form-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
/* 表单标题文本样式 */
.form-head h3 { margin: 0; font-size: 14px; color: var(--text-primary); }
/* 文本链接风格按钮 */
.link-btn { border: 0; background: transparent; color: var(--text-secondary); font-size: 12px; cursor: pointer; padding: 2px 4px; text-decoration: underline; text-underline-offset: 2px; }
/* 链接按钮悬停高亮 */
.link-btn:hover { color: var(--text-primary); }
/* 次要说明文案 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }

/* 供应商预设按钮组 */
.presets { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
/* 预设胶囊按钮 */
.chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
/* 预设按钮悬停态 */
.chip:hover { border-color: var(--border-strong); background: var(--bg-elevated); }

/* 双列主表单布局 */
.grid-form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
/* 表单字段标签纵向排布 */
.grid-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
/* 跨整行区域 */
.grid-form label.full, .form-actions.full, .cap-section.full { grid-column: 1 / -1; }
/* 复选框标签横排对齐 */
.grid-form label.checkbox { display: flex; align-items: center; gap: 8px; color: var(--text-primary); }
/* 文本、密码、数字及下拉控件统一外观 */
.grid-form input[type='text'], .grid-form input[type='password'], .grid-form input[type='number'], .grid-form input:not([type]), .grid-form select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }

/* 能力矩阵配置区域 */
.cap-section { display: grid; gap: 8px; }
/* 能力矩阵顶部标题与全选操作栏 */
.cap-section-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 分组标题文本 */
.group-label { font-size: 12px; color: var(--text-muted); }
/* 桌面端四列等宽能力卡片网格 */
.cap-matrix { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
/* 单个能力卡片默认样式 */
.cap-card { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: 10px; padding: 10px; display: grid; gap: 7px; }
/* 已启用能力卡片强调背景与边框 */
.cap-card.enabled { border-color: var(--border-strong); background: var(--accent-soft); }
/* 已设为默认的能力卡片使用成功色边框 */
.cap-card.defaulted { border-color: var(--accent-success); }
/* 卡片顶部标题与说明 */
.cap-card-top { display: grid; gap: 2px; }
/* 能力卡片主标题 */
.cap-card-top strong { font-size: 12px; color: var(--text-primary); }
/* 能力卡片描述文本 */
.cap-card-top span { font-size: 11px; color: var(--text-muted); }
/* 卡片内开关标签横排并禁用文字选中 */
.grid-form .cap-toggle { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-primary); cursor: pointer; user-select: none; }
/* 默认能力开关次级配色 */
.grid-form .cap-toggle.default-toggle { color: var(--text-secondary); }
/* 默认态激活时高亮开关文本 */
.cap-card.defaulted .cap-toggle.default-toggle { color: var(--accent-success); font-weight: 500; }

/* 表单提示与底部按钮组 */
.hint-note, .hint-warn { margin: 0; font-size: 12px; }
/* 普通提示配色 */
.hint-note { color: var(--text-muted); }
/* 约束警告提示配色 */
.hint-warn { color: var(--accent-warning); }
/* 底部按钮右对齐 */
.form-actions { display: flex; justify-content: flex-end; gap: 8px; }
/* 主次按钮公共样式 */
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
/* 主提交按钮 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 主按钮禁用态 */
.primary:disabled { opacity: 0.65; cursor: not-allowed; }
/* 取消次级按钮 */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }

/* 响应式断点：平板宽度改为双列能力卡片与单列表单 */
@media (max-width: 900px) {
  .cap-matrix { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .grid-form { grid-template-columns: 1fr; }
}
/* 响应式断点：窄屏手机宽度改为单列能力卡片 */
@media (max-width: 520px) {
  .cap-matrix { grid-template-columns: 1fr; }
}
</style>
