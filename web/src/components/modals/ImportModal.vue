<script setup lang="ts">
import { ref } from 'vue'
import { X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useEscapeLayer } from '../ui/dialog'

const props = defineProps<{ open: boolean; spaceId?: string }>()
const emit = defineEmits<{ close: []; imported: [] }>()

const tab = ref<'file' | 'obsidian' | 'url' | 'git'>('file')
const files = ref<File[]>([])
const urlInput = ref('')
const repoURL = ref('')
const branch = ref('main')
const subpath = ref('')
const authToken = ref('')
const busy = ref(false)
const dragging = ref(false)
const msg = ref('')
const err = ref('')

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  files.value = Array.from(input.files ?? [])
}

function onDropFiles(e: DragEvent) {
  dragging.value = false
  files.value = Array.from(e.dataTransfer?.files ?? [])
}

async function submit() {
  if (!props.spaceId) return
  busy.value = true
  msg.value = ''
  err.value = ''
  try {
    if (tab.value === 'file') {
      if (!files.value.length) {
        err.value = '请选择至少一个文件'
        return
      }
      const form = new FormData()
      files.value.forEach((f) => form.append('files', f))
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/files`, { method: 'POST', body: form })
      msg.value = `成功导入 ${res.count} 篇文档并已入队索引`
    } else if (tab.value === 'obsidian') {
      if (!files.value.length) {
        err.value = '请选择 Obsidian Vault .zip 文件'
        return
      }
      const form = new FormData()
      form.append('file', files.value[0])
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/obsidian`, { method: 'POST', body: form })
      msg.value = `Obsidian Vault 已导入 ${res.count} 篇文档并完成图片重写与双链同步`
    } else if (tab.value === 'url') {
      await api(`/api/v1/spaces/${props.spaceId}/import/url`, {
        method: 'POST',
        body: JSON.stringify({ url: urlInput.value.trim() }),
      })
      msg.value = 'URL 正文抓取导入成功'
      urlInput.value = ''
    } else {
      const res = await api<{ count: number }>(`/api/v1/spaces/${props.spaceId}/import/git`, {
        method: 'POST',
        body: JSON.stringify({
          repo_url: repoURL.value.trim(),
          branch: branch.value.trim(),
          docs_subpath: subpath.value.trim(),
          auth_token: authToken.value.trim(),
        }),
      })
      msg.value = `Git 仓库已导入 ${res.count} 篇 Markdown 文档`
      authToken.value = ''
    }
    emit('imported')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '导入失败'
  } finally {
    busy.value = false
  }
}

useEscapeLayer(() => props.open, () => emit('close'), 90)
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" aria-label="多源导入">
          <header>
            <strong>多源导入</strong>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>
          <div class="tabs">
            <button type="button" :class="{ active: tab === 'file' }" @click="tab = 'file'">本地文件</button>
            <button type="button" :class="{ active: tab === 'obsidian' }" @click="tab = 'obsidian'">Obsidian Vault</button>
            <button type="button" :class="{ active: tab === 'url' }" @click="tab = 'url'">网页 URL</button>
            <button type="button" :class="{ active: tab === 'git' }" @click="tab = 'git'">Git 仓库</button>
          </div>
          <form class="form" @submit.prevent="submit">
            <template v-if="tab === 'file'">
              <label
                class="drop-zone"
                :class="{ active: dragging }"
                @dragover.prevent="dragging = true"
                @dragleave="dragging = false"
                @drop.prevent="onDropFiles"
              >
                <strong>拖拽文件到此处，或点击选择</strong>
                <span class="muted">支持 .md / .txt / .html / .docx / 纯文本 .pdf / .zip</span>
                <input type="file" multiple accept=".md,.markdown,.txt,.html,.htm,.docx,.pdf,.zip" @change="onFileChange" />
              </label>
              <div v-if="files.length" class="file-chips">
                <span v-for="f in files" :key="f.name" class="fchip">{{ f.name }}</span>
              </div>
            </template>
            <template v-else-if="tab === 'obsidian'">
              <label
                class="drop-zone"
                :class="{ active: dragging }"
                @dragover.prevent="dragging = true"
                @dragleave="dragging = false"
                @drop.prevent="onDropFiles"
              >
                <strong>拖拽 Obsidian Vault .zip 到此处，或点击选择</strong>
                <span class="muted">保留目录层级、Frontmatter、相对图片与 [[WikiLink]] 映射。</span>
                <input type="file" accept=".zip" @change="onFileChange" />
              </label>
              <div v-if="files.length" class="file-chips">
                <span v-for="f in files" :key="f.name" class="fchip">{{ f.name }}</span>
              </div>
            </template>
            <template v-else-if="tab === 'url'">
              <p class="muted">仅允许抓取公网 http/https 页面，自动保留代码块语言标注。</p>
              <input v-model="urlInput" type="url" required placeholder="https://example.com/docs/guide" />
            </template>
            <template v-else>
              <input v-model="repoURL" type="url" required placeholder="https://github.com/org/repo.git" />
              <input v-model="branch" placeholder="分支（默认 main）" />
              <input v-model="subpath" placeholder="子目录（可选，如 docs/）" />
              <input v-model="authToken" type="password" placeholder="可选私有仓库 Access Token（不落日志）" />
            </template>
            <p v-if="err" class="err">{{ err }}</p>
            <p v-if="msg" class="ok">{{ msg }}</p>
            <div class="actions">
              <button type="button" class="ghost" @click="emit('close')">关闭</button>
              <button type="submit" class="primary" :disabled="busy">{{ busy ? '导入中…' : '开始导入' }}</button>
            </div>
          </form>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
.modal { width: min(480px, 100%); max-height: 86vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
header { display: flex; justify-content: space-between; align-items: center; }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
.tabs button { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; cursor: pointer; font-size: 13px; }
.tabs button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
.form { display: grid; gap: 10px; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.drop-zone { display: grid; gap: 6px; justify-items: center; text-align: center; padding: 20px 14px; border: 1.5px dashed var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); cursor: pointer; font-size: 13px; }
.drop-zone.active { border-color: var(--accent-primary); background: var(--accent-soft); }
.drop-zone input { display: none; }
.file-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.fchip { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-primary); }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.primary, .ghost { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost:hover { background: var(--bg-elevated); }
</style>
