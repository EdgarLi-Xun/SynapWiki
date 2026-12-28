<script setup lang="ts">
/**
 * 知识库导入弹窗组件。
 * 支持通过多文件上传、Obsidian 压缩包、Confluence 导出包、网页 URL 以及 Git 仓库五种方式向指定空间导入文档。
 */
// Vue 响应式引用工具。
import { ref } from 'vue'
// 国际化文案钩子。
import { useI18n } from 'vue-i18n'
// 关闭弹窗图标。
import { X } from 'lucide-vue-next'
// 统一 API 请求封装与自定义错误类。
import { api, ApiClientError } from '../../lib/api'
// 弹窗 Esc 键层级管理钩子。
import { useEscapeLayer } from '../ui/dialog'

/**
 * 组件入参定义。
 * - open: 控制弹窗是否显示。
 * - spaceId: 目标导入空间 ID；未传入时提交操作会直接跳过。
 */
const props = defineProps<{ open: boolean; spaceId?: string }>()
/**
 * 组件事件定义。
 * - close: 请求关闭弹窗。
 * - imported: 任一导入方式执行成功后通知父级刷新数据。
 */
const emit = defineEmits<{ close: []; imported: [] }>()
// 解构国际化翻译函数。
const { t } = useI18n()

// 当前激活的导入方式标签页：file/obsidian/confluence/url/git，默认多文件导入。
const tab = ref<'file' | 'obsidian' | 'confluence' | 'url' | 'git'>('file')
// 当前通过选择框或拖拽获取的待上传文件列表。
const files = ref<File[]>([])
// 网页 URL 导入模式下输入的目标链接。
const urlInput = ref('')
// Git 仓库导入模式下的仓库地址。
const repoURL = ref('')
// Git 仓库导入模式下的目标分支名，默认 main。
const branch = ref('main')
// Git 仓库导入模式下的文档子目录路径（可选）。
const subpath = ref('')
// Git 仓库导入模式下的认证令牌（可选，提交成功后清空）。
const authToken = ref('')
// 导入请求是否正在进行，用于禁用提交按钮并显示处理中文案。
const busy = ref(false)
// 文件是否正悬停在拖拽投放区域上方。
const dragging = ref(false)
// 导入成功后的反馈消息。
const msg = ref('')
// 参数校验失败或接口调用失败时的错误消息。
const err = ref('')
// 是否在导入 PDF/Office 时保留原文件以支持在线预览，默认勾选。
const keepOriginal = ref(true)

/**
 * 处理文件选择框变更事件，将选中文件列表同步到响应式状态。
 * @param e 原生 input change 事件对象。
 */
function onFileChange(e: Event) {
  // 断言事件目标为文件输入控件。
  const input = e.target as HTMLInputElement
  // 将 FileList（为空时回退空数组）转为普通数组保存。
  files.value = Array.from(input.files ?? [])
}

/**
 * 处理拖拽放下文件事件，重置高亮状态并保存拖入的文件列表。
 * @param e 原生 DragEvent 拖拽事件对象。
 */
function onDropFiles(e: DragEvent) {
  // 放下文件后关闭拖拽激活态样式。
  dragging.value = false
  // 从 dataTransfer 提取文件集合（为空时回退空数组）并转为数组。
  files.value = Array.from(e.dataTransfer?.files ?? [])
}

/**
 * 按当前选中的导入方式校验输入并调用对应后端导入接口。
 */
async function submit() {
  // 缺少目标空间 ID 时直接终止，避免发出无效请求。
  if (!props.spaceId) return
  // 进入提交中状态，防止重复点击。
  busy.value = true
  // 清空上一次的成功提示。
  msg.value = ''
  // 清空上一次的错误提示。
  err.value = ''
  try {
    // 分支一：通用多文件导入。
    if (tab.value === 'file') {
      // 未选择任何文件时提示错误并提前返回。
      if (!files.value.length) {
        err.value = t('modals.import.errSelectFile')
        return
      }
      // 构造多文件上传表单数据。
      const form = new FormData()
      // 将全部已选文件以同名字段 files 依次附加。
      files.value.forEach((f) => form.append('files', f))
      form.append('keep_original', keepOriginal.value ? 'true' : 'false')
      // 调用空间多文件导入接口并获取成功导入数量。
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/files`, { method: 'POST', body: form })
      // 写入包含导入篇数的成功提示。
      msg.value = t('modals.import.msgFileImported', { count: res.count })
    // 分支二：Obsidian 压缩包导入。
    } else if (tab.value === 'obsidian') {
      // 未选择压缩包文件时提示错误并提前返回。
      if (!files.value.length) {
        err.value = t('modals.import.errSelectObsidian')
        return
      }
      // 构造单文件上传表单数据。
      const form = new FormData()
      // 仅取列表中的首个文件作为 Obsidian 压缩包上传。
      form.append('file', files.value[0])
      // 调用 Obsidian 导入接口并获取导入数量。
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/obsidian`, { method: 'POST', body: form })
      // 写入 Obsidian 导入成功提示。
      msg.value = t('modals.import.msgObsidianImported', { count: res.count })
    // 分支三：Confluence 导出包导入。
    } else if (tab.value === 'confluence') {
      // 未选择导出文件时提示错误并提前返回。
      if (!files.value.length) {
        err.value = t('modals.import.errSelectConfluence')
        return
      }
      // 构造单文件上传表单数据。
      const form = new FormData()
      // 仅取列表中的首个文件作为 Confluence 导出包上传。
      form.append('file', files.value[0])
      // 调用 Confluence 导入接口并获取导入数量。
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/confluence`, { method: 'POST', body: form })
      // 写入 Confluence 导入成功提示。
      msg.value = t('modals.import.msgConfluenceImported', { count: res.count })
    // 分支四：单个网页 URL 抓取导入。
    } else if (tab.value === 'url') {
      // 提交去除首尾空格后的目标 URL。
      await api(`/api/v1/spaces/${props.spaceId}/import/url`, {
        method: 'POST',
        body: JSON.stringify({ url: urlInput.value.trim() }),
      })
      // 写入网页导入成功提示。
      msg.value = t('modals.import.msgUrlImported')
      // 清空 URL 输入框便于继续导入下一个链接。
      urlInput.value = ''
    // 分支五：Git 仓库批量导入。
    } else {
      // 提交仓库地址、分支、文档子路径与认证令牌（均去除首尾空格）。
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/git`, {
        method: 'POST',
        body: JSON.stringify({
          repo_url: repoURL.value.trim(),
          branch: branch.value.trim(),
          docs_subpath: subpath.value.trim(),
          auth_token: authToken.value.trim(),
        }),
      })
      // 写入 Git 导入成功提示与导入数量。
      msg.value = t('modals.import.msgGitImported', { count: res.count })
      // 导入成功后立即清空内存中的认证令牌，降低敏感信息滞留风险。
      authToken.value = ''
    }
    // 通知父组件导入已完成以触发列表或目录树刷新。
    emit('imported')
  } catch (e) {
    // 优先展示业务接口返回的具体错误信息，否则回退通用失败文案。
    err.value = e instanceof ApiClientError ? e.message : t('modals.import.errFailed')
  } finally {
    // 无论成功或失败均解除提交中禁用状态。
    busy.value = false
  }
}

// 注册 Esc 键关闭弹窗监听，层级 90 与遮罩 z-index 保持一致。
useEscapeLayer(() => props.open, () => emit('close'), 90)
</script>

<template>
  <!-- 将导入弹窗挂载到 body 下以避免父级层叠上下文裁切 -->
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <!-- 导入弹窗主体对话框 -->
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('modals.import.title')">
          <!-- 弹窗头部：标题与关闭按钮 -->
          <header>
            <strong>{{ t('modals.import.title') }}</strong>
            <button type="button" class="icon" :aria-label="t('common.actions.close')" @click="emit('close')"><X :size="16" /></button>
          </header>
          <!-- 导入来源切换标签栏 -->
          <div class="tabs">
            <button type="button" :class="{ active: tab === 'file' }" @click="tab = 'file'">{{ t('modals.import.tabs.file') }}</button>
            <button type="button" :class="{ active: tab === 'obsidian' }" @click="tab = 'obsidian'">{{ t('modals.import.tabs.obsidian') }}</button>
            <button type="button" :class="{ active: tab === 'confluence' }" @click="tab = 'confluence'">{{ t('modals.import.tabs.confluence') }}</button>
            <button type="button" :class="{ active: tab === 'url' }" @click="tab = 'url'">{{ t('modals.import.tabs.url') }}</button>
            <button type="button" :class="{ active: tab === 'git' }" @click="tab = 'git'">{{ t('modals.import.tabs.git') }}</button>
          </div>
          <!-- 导入参数表单：按当前标签页渲染对应输入区 -->
          <form class="form" @submit.prevent="submit">
            <!-- 多文件 / Confluence / Obsidian / URL / Git 条件分支表单区 -->
            <template v-if="tab === 'file'">
              <!-- 多文件拖拽与点击选择区域 -->
              <label
                class="drop-zone"
                :class="{ active: dragging }"
                @dragover.prevent="dragging = true"
                @dragleave="dragging = false"
                @drop.prevent="onDropFiles"
              >
                <strong>{{ t('modals.import.fileDropTitle') }}</strong>
                <span class="muted">{{ t('modals.import.fileDropHint') }}</span>
                <input type="file" multiple accept=".md,.markdown,.txt,.html,.htm,.docx,.pdf,.xlsx,.pptx,.srt,.vtt,.zip" @change="onFileChange" />
              </label>
              <label class="keep-original">
                <input v-model="keepOriginal" type="checkbox" />
                {{ t('modals.import.keepOriginal') }}
              </label>
              <!-- 已选文件名称标签列表 -->
              <div v-if="files.length" class="file-chips">
                <span v-for="f in files" :key="f.name" class="fchip">{{ f.name }}</span>
              </div>
            </template>
            <template v-else-if="tab === 'confluence'">
              <!-- Confluence 导出包拖拽与选择区域 -->
              <label
                class="drop-zone"
                :class="{ active: dragging }"
                @dragover.prevent="dragging = true"
                @dragleave="dragging = false"
                @drop.prevent="onDropFiles"
              >
                <strong>{{ t('modals.import.confluenceDropTitle') }}</strong>
                <span class="muted">{{ t('modals.import.confluenceDropHint') }}</span>
                <input type="file" accept=".zip,.html,.htm,.xml" @change="onFileChange" />
              </label>
              <!-- 已选 Confluence 文件名称标签列表 -->
              <div v-if="files.length" class="file-chips">
                <span v-for="f in files" :key="f.name" class="fchip">{{ f.name }}</span>
              </div>
            </template>
            <template v-else-if="tab === 'obsidian'">
              <!-- Obsidian 压缩包拖拽与选择区域 -->
              <label
                class="drop-zone"
                :class="{ active: dragging }"
                @dragover.prevent="dragging = true"
                @dragleave="dragging = false"
                @drop.prevent="onDropFiles"
              >
                <strong>{{ t('modals.import.obsidianDropTitle') }}</strong>
                <span class="muted">{{ t('modals.import.obsidianDropHint') }}</span>
                <input type="file" accept=".zip" @change="onFileChange" />
              </label>
              <!-- 已选 Obsidian 压缩包名称标签列表 -->
              <div v-if="files.length" class="file-chips">
                <span v-for="f in files" :key="f.name" class="fchip">{{ f.name }}</span>
              </div>
            </template>
            <template v-else-if="tab === 'url'">
              <!-- 网页 URL 导入提示与地址输入框 -->
              <p class="muted">{{ t('modals.import.urlHint') }}</p>
              <input v-model="urlInput" type="url" required placeholder="https://example.com/docs/guide" />
            </template>
            <template v-else>
              <!-- Git 仓库地址、分支、子路径与访问令牌输入框组 -->
              <input v-model="repoURL" type="url" required placeholder="https://github.com/org/repo.git" />
              <input v-model="branch" :placeholder="t('modals.import.branchPlaceholder')" />
              <input v-model="subpath" :placeholder="t('modals.import.subpathPlaceholder')" />
              <input v-model="authToken" type="password" :placeholder="t('modals.import.tokenPlaceholder')" />
            </template>
            <!-- 错误态提示文本 -->
            <p v-if="err" class="err">{{ err }}</p>
            <!-- 成功态提示文本 -->
            <p v-if="msg" class="ok">{{ msg }}</p>
            <!-- 底部操作按钮组：关闭与提交导入 -->
            <div class="actions">
              <button type="button" class="ghost" @click="emit('close')">{{ t('common.actions.close') }}</button>
              <button type="submit" class="primary" :disabled="busy">{{ busy ? t('modals.import.importing') : t('modals.import.submit') }}</button>
            </div>
          </form>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
/* 弹窗遮罩与居中容器 */
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
/* 弹窗主体卡片与内部滚动限制 */
.modal { width: min(480px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
/* 弹窗头部两端对齐布局 */
header { display: flex; justify-content: space-between; align-items: center; }
/* 图标按钮基础尺寸与过渡效果 */
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
/* 图标按钮悬停态 */
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 导入来源标签页容器 */
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
/* 单个标签按钮默认态 */
.tabs button { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; cursor: pointer; font-size: 13px; }
/* 当前选中标签按钮高亮态 */
.tabs button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
/* 表单纵向网格布局与通用输入框样式 */
.form { display: grid; gap: 10px; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
/* 辅助说明文本 */
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
/* 文件拖拽投放区域 */
.drop-zone { display: grid; gap: 6px; justify-items: center; text-align: center; padding: 20px 14px; border: 1.5px dashed var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); cursor: pointer; font-size: 13px; }
/* 拖拽文件悬停高亮态 */
.drop-zone.active { border-color: var(--accent-primary); background: var(--accent-soft); }
/* 隐藏原生 file 输入控件，由 label 包裹触发 */
.drop-zone input { display: none; }
.keep-original { display: flex; gap: 8px; align-items: center; font-size: 12px; color: var(--text-muted); }
/* 已选文件标签容器与单个文件徽章 */
.file-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.fchip { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-primary); }
/* 错误与成功反馈文本 */
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
/* 底部按钮栏与主次按钮样式 */
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.primary, .ghost { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
</style>
