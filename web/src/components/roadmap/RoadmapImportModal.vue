<script setup lang="ts">
/**
 * @component RoadmapImportModal
 * @description Markdown 路线图导入弹窗组件，支持文本粘贴与本地文件上传（含拖拽），提供工时区间策略配置、结构解析预览、正式导入以及可选的原文档存档能力。
 */
// 导入 Vue 计算属性、响应式引用与监听器 API
import { computed, ref, watch } from 'vue'
// 导入 vue-i18n 国际化组合式函数
import { useI18n } from 'vue-i18n'
// 导入弹窗关闭图标组件
import { X } from 'lucide-vue-next'
// 导入接口请求函数与客户端异常类型
import { api, ApiClientError } from '../../lib/api'
// 导入 ESC 键分层关闭控制器
import { useEscapeLayer } from '../ui/dialog'

/** 解析得到的外部参考资源结构 */
type ParsedExternalResource = {
  /** 资源标题 */
  title: string
  /** 资源链接地址 */
  url: string
}

/** 解析得到的单个学习节点结构 */
type ParsedNode = {
  /** 节点标题 */
  title: string
  /** 节点学习目标（Markdown 文本），可选 */
  goal_md?: string
  /** 节点难度级别 */
  difficulty: 'required' | 'advanced' | 'project' | 'source_code'
  /** 预估学习工时（小时），可为空 */
  estimated_hours?: number | null
  /** 节点关联的外部资源列表 */
  external_resources: ParsedExternalResource[]
  /** 导入后的初始进度状态 */
  initial_status: 'todo' | 'mastered'
}

/** 解析得到的学习阶段结构 */
type ParsedStage = {
  /** 阶段标题 */
  title: string
  /** 阶段简介，可选 */
  description?: string
  /** 阶段预估总工时（小时），可为空 */
  estimated_hours?: number | null
  /** 阶段下属节点列表 */
  nodes: ParsedNode[]
}

/** 路线图解析预览响应结构 */
type ParsedRoadmap = {
  /** 解析出的路线图标题 */
  title: string
  /** 解析出的路线图描述，可选 */
  description?: string
  /** 有序阶段列表 */
  stages: ParsedStage[]
  /** 未归属任何阶段的游离节点列表 */
  unstaged_nodes: ParsedNode[]
  /** 原文中未被结构化吸收的额外章节标题列表 */
  extra_sections: string[]
  /** 解析得到的阶段总数 */
  total_stages: number
  /** 解析得到的节点总数 */
  total_nodes: number
  /** 本次解析使用的工时区间取值模式 */
  range_mode: 'min' | 'mid' | 'max'
}

/** 组件入参定义 */
const props = defineProps<{
  /** 弹窗是否打开 */
  open: boolean
  /** 目标知识空间标识 */
  spaceId: string
}>()

/** 组件对外派发的事件定义 */
const emit = defineEmits<{
  /** 请求关闭弹窗 */
  close: []
  /** 导入成功后回传新路线图 ID 与可选警告信息 */
  imported: [roadmapId: string, warning?: string]
}>()

// 获取国际化翻译函数
const { t } = useI18n()

// 当前导入输入方式页签（paste: 粘贴文本，file: 上传文件）
const tab = ref<'paste' | 'file'>('paste')
// 粘贴模式下的 Markdown 原文内容
const contentMd = ref('')
// 文件模式下的待导入本地文件对象
const file = ref<File | null>(null)
// 可选的自定义路线图标题覆盖值
const titleOverride = ref('')
// 工时区间估算取值模式（min: 下限，mid: 中值，max: 上限）
const rangeMode = ref<'min' | 'mid' | 'max'>('mid')
// 是否将本次导入的原文同步保存为空间内技术文档
const saveSourceDoc = ref(false)
// 文件拖拽区高亮状态
const dragging = ref(false)
// 是否正在执行预览解析或正式导入请求
const busy = ref(false)
// 校验或请求失败时的错误提示文本
const err = ref('')
// 最近一次解析返回的路线图预览结果，未解析时为 null
const preview = ref<ParsedRoadmap | null>(null)

// 计算各难度枚举值对应的国际化展示文案映射表
const diffLabels = computed<Record<string, string>>(() => ({
  // 必修难度标签
  required: t('roadmap.import.difficulty.required'),
  // 进阶难度标签
  advanced: t('roadmap.import.difficulty.advanced'),
  // 实战项目难度标签
  project: t('roadmap.import.difficulty.project'),
  // 源码研读难度标签
  source_code: t('roadmap.import.difficulty.source_code'),
}))

/**
 * 重置预览结果与错误提示，确保输入变更后需重新解析
 */
function resetPreview() {
  // 清空旧的预览结构
  preview.value = null
  // 清空当前错误提示
  err.value = ''
}

// 任一导入输入条件变化时立即失效旧预览
watch([tab, contentMd, file, titleOverride, rangeMode], resetPreview)

// 监听弹窗显隐状态变化
watch(
  () => props.open,
  (isOpen) => {
    // 每次重新打开弹窗时清空残留错误提示
    if (isOpen) {
      err.value = ''
    }
  },
)

/**
 * 处理原生文件选择器变更事件
 * @param e 文件输入变更事件
 */
function onFileChange(e: Event) {
  // 断言事件目标为文件输入元素
  const input = e.target as HTMLInputElement
  // 提取首个选中文件，未选择时置空
  file.value = input.files?.[0] ?? null
}

/**
 * 处理文件拖放释放事件
 * @param e 拖拽释放事件
 */
function onDropFiles(e: DragEvent) {
  // 取消拖拽高亮样式
  dragging.value = false
  // 读取拖入的第一个文件，无文件时置空
  file.value = e.dataTransfer?.files?.[0] ?? null
}

/**
 * 依据当前页签构造预览或导入请求的 fetch 参数
 * @returns 合法时返回 RequestInit，校验失败时写入错误提示并返回 null
 */
function buildRequestInit(): RequestInit | null {
  // 文件模式使用 multipart FormData 上传
  if (tab.value === 'file') {
    // 未选择文件时提示错误并中止
    if (!file.value) {
      err.value = t('roadmap.import.errors.selectFile')
      return null
    }
    // 构建表单数据载体
    const form = new FormData()
    // 追加待导入文件字段
    form.append('file', file.value)
    // 若填写了标题覆盖值则一并追加
    if (titleOverride.value.trim()) form.append('title', titleOverride.value.trim())
    // 追加当前选择的工时区间模式
    form.append('range_mode', rangeMode.value)
    // 返回 POST 表单请求配置
    return { method: 'POST', body: form }
  }
  // 粘贴模式校验 Markdown 原文非空
  if (!contentMd.value.trim()) {
    err.value = t('roadmap.import.errors.pasteContent')
    return null
  }
  // 返回 JSON 请求体配置
  return {
    method: 'POST',
    body: JSON.stringify({
      content_md: contentMd.value,
      title: titleOverride.value.trim(),
      range_mode: rangeMode.value,
    }),
  }
}

/**
 * 调用解析预览接口生成路线图结构摘要
 */
async function handlePreview() {
  // 缺少目标空间标识时直接返回
  if (!props.spaceId) return
  // 构建并校验请求参数
  const init = buildRequestInit()
  // 校验未通过时中止解析
  if (!init) return
  // 开启忙状态防止重复提交
  busy.value = true
  // 清除旧的错误提示
  err.value = ''
  try {
    // 发送解析预览请求获取结构化结果
    const res = await api<ParsedRoadmap>(`/api/v1/spaces/${props.spaceId}/roadmaps/import/preview`, init)
    // 写入预览结果以展开预览区与导入按钮
    preview.value = res
    // 当存在未被吸收的额外章节时默认勾选保存原文文档
    saveSourceDoc.value = res.extra_sections.length > 0
  } catch (e) {
    // 展示后端异常消息或回退到解析失败提示
    err.value = e instanceof ApiClientError ? e.message : t('roadmap.import.errors.parseFailed')
  } finally {
    // 请求结束后恢复交互可用状态
    busy.value = false
  }
}

/**
 * 确认执行路线图正式导入，并按需将原文归档为空间技术文档
 */
async function handleImport() {
  // 缺少空间标识或尚未完成预览时阻止正式导入
  if (!props.spaceId || !preview.value) return
  // 构建并校验导入请求参数
  const init = buildRequestInit()
  // 校验失败时中止导入
  if (!init) return
  // 开启忙状态锁住按钮
  busy.value = true
  // 清除旧的错误提示
  err.value = ''
  try {
    // 调用正式导入接口创建路线图
    const created = await api<{ id: string; title: string }>(`/api/v1/spaces/${props.spaceId}/roadmaps/import`, init)
    // 初始化非致命警告信息（仅原文归档失败时使用）
    let warning: string | undefined
    // 若用户勾选了同步保存原文则继续创建技术文档
    if (saveSourceDoc.value) {
      try {
        // 文件模式读取文件文本，粘贴模式直接取输入内容
        const rawText = tab.value === 'file' && file.value ? await file.value.text() : contentMd.value
        // 调用文档创建接口将导入原文存档
        await api(`/api/v1/spaces/${props.spaceId}/documents`, {
          method: 'POST',
          body: JSON.stringify({
            title: t('roadmap.import.sourceDocTitle', { title: created.title }),
            doc_type: 'tech_doc',
            content_md: rawText,
          }),
        })
      } catch (docErr) {
        // 原文存档失败不影响已创建的路线图，组装警告文案向上透传
        warning = docErr instanceof ApiClientError
          ? t('roadmap.import.errors.saveSourceFailedWithDetail', { message: docErr.message })
          : t('roadmap.import.errors.saveSourceFailed')
      }
    }
    // 派发导入完成事件并携带路线图 ID 与可选警告
    emit('imported', created.id, warning)
    // 重置粘贴文本输入
    contentMd.value = ''
    // 重置已选文件
    file.value = null
    // 重置标题覆盖输入
    titleOverride.value = ''
    // 清空预览结构
    preview.value = null
    // 重置原文保存勾选项
    saveSourceDoc.value = false
    // 关闭导入弹窗
    emit('close')
  } catch (e) {
    // 展示后端异常消息或回退到导入失败提示
    err.value = e instanceof ApiClientError ? e.message : t('roadmap.import.errors.importFailed')
  } finally {
    // 结束忙状态恢复按钮交互
    busy.value = false
  }
}

// 注册 ESC 键关闭弹窗，层级权重为 90 与遮罩 z-index 保持一致
useEscapeLayer(() => props.open, () => emit('close'), 90)
</script>

<template>
  <!-- 挂载到 body 的导入路线图弹窗 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <!-- 弹窗主体容器：具备无障碍对话框语义 -->
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('roadmap.import.dialogAria')">
          <!-- 弹窗头部：标题与关闭按钮 -->
          <header>
            <strong>{{ t('roadmap.import.title') }}</strong>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>

          <!-- 导入方式切换标签页 -->
          <div class="tabs">
            <button type="button" :class="{ active: tab === 'paste' }" @click="tab = 'paste'">{{ t('roadmap.import.tabs.paste') }}</button>
            <button type="button" :class="{ active: tab === 'file' }" @click="tab = 'file'">{{ t('roadmap.import.tabs.file') }}</button>
          </div>

          <!-- 导入元信息行：标题覆盖与工时区间模式选择 -->
          <div class="meta-row">
            <input v-model="titleOverride" :placeholder="t('roadmap.import.titleOverridePlaceholder')" />
            <select v-model="rangeMode" :aria-label="t('roadmap.import.rangeModeAria')">
              <option value="mid">{{ t('roadmap.import.rangeModes.mid') }}</option>
              <option value="min">{{ t('roadmap.import.rangeModes.min') }}</option>
              <option value="max">{{ t('roadmap.import.rangeModes.max') }}</option>
            </select>
          </div>

          <!-- 导入内容输入区：根据页签切换文本粘贴表单与文件拖拽上传区 -->
          <template v-if="tab === 'paste'">
            <!-- Markdown 文本粘贴输入框 -->
            <textarea
              v-model="contentMd"
              rows="8"
              :placeholder="t('roadmap.import.pastePlaceholder')"
            />
          </template>
          <template v-else>
            <!-- 文件拖拽与点击选择区域 -->
            <label
              class="drop-zone"
              :class="{ active: dragging }"
              @dragover.prevent="dragging = true"
              @dragleave="dragging = false"
              @drop.prevent="onDropFiles"
            >
              <strong>{{ file ? file.name : t('roadmap.import.dropZonePrompt') }}</strong>
              <span class="muted">{{ t('roadmap.import.dropZoneHint') }}</span>
              <input type="file" accept=".md,.markdown,.txt" @change="onFileChange" />
            </label>
          </template>

          <!-- 校验或接口异常错态提示 -->
          <p v-if="err" class="err">{{ err }}</p>

          <!-- 解析预览结果面板 -->
          <section v-if="preview" class="preview-box">
            <!-- 预览头部：路线图标题与阶段/节点统计胶囊 -->
            <div class="preview-head">
              <strong>{{ preview.title }}</strong>
              <span class="pill">{{ t('roadmap.import.summaryPill', { stages: preview.total_stages, nodes: preview.total_nodes }) }}</span>
            </div>
            <!-- 路线图描述摘要 -->
            <p v-if="preview.description" class="preview-desc">{{ preview.description }}</p>

            <!-- 额外未结构化章节提示条 -->
            <div v-if="preview.extra_sections.length" class="extra-tip">
              <span>{{ t('roadmap.import.extraSectionsTip') }}</span>
              <strong>{{ preview.extra_sections.join(t('roadmap.import.listSeparator')) }}</strong>
            </div>

            <!-- 可滚动的阶段与节点预览列表 -->
            <div class="preview-list">
              <!-- 各阶段分组卡片 -->
              <div v-for="(st, idx) in preview.stages" :key="idx" class="pv-stage">
                <!-- 阶段标题、节点数量与预估工时 -->
                <div class="pv-stage-head">
                  <strong>{{ st.title }}</strong>
                  <span class="muted">
                    {{ t('roadmap.import.nodeCount', { count: st.nodes.length }) }}<template v-if="st.estimated_hours"> · {{ st.estimated_hours }}h</template>
                  </span>
                </div>
                <!-- 阶段内节点预览行 -->
                <div v-for="(n, nIdx) in st.nodes" :key="nIdx" class="pv-node">
                  <span class="pv-diff">{{ diffLabels[n.difficulty] || n.difficulty }}</span>
                  <span class="pv-title">{{ n.title }}</span>
                  <span v-if="n.initial_status === 'mastered'" class="pv-done">{{ t('roadmap.import.nodeDone') }}</span>
                  <span v-if="n.estimated_hours" class="muted">{{ n.estimated_hours }}h</span>
                  <span v-if="n.external_resources.length" class="muted">{{ t('roadmap.import.linkCount', { count: n.external_resources.length }) }}</span>
                </div>
              </div>

              <!-- 未归属阶段的游离节点分组 -->
              <div v-if="preview.unstaged_nodes.length" class="pv-stage">
                <div class="pv-stage-head">
                  <strong>{{ t('roadmap.import.unstagedTitle') }}</strong>
                  <span class="muted">{{ t('roadmap.import.nodeCount', { count: preview.unstaged_nodes.length }) }}</span>
                </div>
                <div v-for="(n, nIdx) in preview.unstaged_nodes" :key="nIdx" class="pv-node">
                  <span class="pv-diff">{{ diffLabels[n.difficulty] || n.difficulty }}</span>
                  <span class="pv-title">{{ n.title }}</span>
                  <span v-if="n.estimated_hours" class="muted">{{ n.estimated_hours }}h</span>
                </div>
              </div>
            </div>

            <!-- 是否同步归档原文为技术文档的复选框 -->
            <label class="chk">
              <input v-model="saveSourceDoc" type="checkbox" />
              <span>{{ t('roadmap.import.saveSourceDoc') }}</span>
            </label>
          </section>

          <!-- 底部操作按钮组：取消、解析预览与确认导入 -->
          <div class="actions">
            <button type="button" class="ghost" @click="emit('close')">{{ t('common.actions.cancel') }}</button>
            <button type="button" class="ghost" :disabled="busy" @click="handlePreview">
              {{ busy && !preview ? t('roadmap.import.parseBusy') : t('roadmap.import.parsePreview') }}
            </button>
            <button v-if="preview" type="button" class="primary" :disabled="busy" @click="handleImport">
              {{ busy ? t('roadmap.import.importBusy') : t('roadmap.import.confirmImport') }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 弹窗全屏遮罩层：模糊背景并居中承载对话框 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
/* 导入弹窗主体卡片：限制最大宽高并允许内部滚动 */
.modal { width: min(680px, 100%); max-height: 88vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
/* 弹窗顶部标题栏两端对齐 */
header { display: flex; justify-content: space-between; align-items: center; }
/* 顶部关闭图标按钮 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
/* 关闭按钮悬停背景与前景色高亮 */
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 模式切换页签组 */
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
/* 页签默认按钮样式 */
.tabs button { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; cursor: pointer; font-size: 13px; }
/* 当前激活页签强调样式 */
.tabs button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
/* 标题覆盖与工时模式并排表单行 */
.meta-row { display: flex; gap: 8px; flex-wrap: wrap; }
/* 标题输入框自适应伸缩并保留最小宽度 */
.meta-row input { flex: 1; min-width: 220px; }
/* 通用文本输入、下拉选择与多行文本域样式 */
input, select, textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; font-family: inherit; }
/* Markdown 粘贴文本框占满宽度并仅允许纵向调整高度 */
textarea { width: 100%; resize: vertical; line-height: 1.5; }
/* 文件拖拽上传区虚线边框与居中内容布局 */
.drop-zone { display: grid; gap: 6px; justify-items: center; text-align: center; padding: 20px 14px; border: 1.5px dashed var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); cursor: pointer; font-size: 13px; }
/* 拖拽文件悬停时高亮上传区边框与底色 */
.drop-zone.active { border-color: var(--accent-primary); background: var(--accent-soft); }
/* 隐藏原生 file input，由外层 label 代理点击 */
.drop-zone input { display: none; }
/* 辅助说明文字 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
/* 校验与请求错误提示文字 */
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
/* 解析预览结果外框容器 */
.preview-box { border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); padding: 12px; display: grid; gap: 10px; }
/* 预览头部与阶段标题栏两端对齐 */
.preview-head, .pv-stage-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 阶段与节点总数统计胶囊徽标 */
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--accent-soft); color: var(--accent-primary); }
/* 预览路线图简介文本保留换行 */
.preview-desc { margin: 0; font-size: 12px; color: var(--text-muted); white-space: pre-line; line-height: 1.5; }
/* 未被吸收的额外章节警告提示条 */
.extra-tip { font-size: 12px; padding: 8px 10px; border-radius: 8px; background: color-mix(in srgb, var(--accent-warning) 12%, transparent); color: var(--text-primary); }
/* 预览列表最大高度与纵向滚动 */
.preview-list { max-height: 240px; overflow: auto; display: grid; gap: 8px; }
/* 单个预览阶段分隔容器 */
.pv-stage { display: grid; gap: 4px; padding-top: 6px; border-top: 1px solid var(--border-subtle); font-size: 12px; }
/* 首个阶段移除顶部分隔线与内边距 */
.pv-stage:first-child { border-top: 0; padding-top: 0; }
/* 单个预览节点横向信息行 */
.pv-node { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; padding: 2px 0; }
/* 节点难度小徽标 */
.pv-diff { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--bg-elevated); color: var(--accent-primary); }
/* 已掌握状态小徽标 */
.pv-done { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); }
/* 节点标题占据行内剩余宽度 */
.pv-title { flex: 1; min-width: 140px; }
/* 原文归档复选框标签行 */
.chk { display: flex; align-items: center; gap: 6px; font-size: 12px; cursor: pointer; }
/* 底部操作按钮组右对齐 */
.actions { display: flex; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
/* 主次按钮共享尺寸与圆角 */
.primary, .ghost { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
/* 主导入确认按钮 */
.primary { border: 0; background: var(--accent-primary); color: #fff; }
/* 次级描边按钮（取消、解析预览） */
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
/* 禁用态按钮降透明度并禁用鼠标手势 */
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
/* 可用态次级按钮悬停背景反馈 */
.ghost:hover:not(:disabled) { background: var(--bg-elevated); }
</style>
