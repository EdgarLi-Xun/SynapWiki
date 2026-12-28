<script setup lang="ts">
/**
 * Excel / CSV 表格预览：多 Sheet 切换、固定表头与超大表截断。
 */
import { computed, onMounted, ref, watch } from 'vue'
import { pt } from './previewI18n'

const props = defineProps<{ data: ArrayBuffer; filename: string; downloadUrl: string }>()
const sheets = ref<Array<{ name: string; rows: string[][] }>>([])
const active = ref(0)
const loading = ref(true)
const error = ref('')
const truncated = ref(false)
const MAX_ROWS = 200
const MAX_COLS = 40

function parseCsv(text: string): string[][] {
  const rows: string[][] = []
  let row: string[] = []
  let cell = ''
  let quoted = false
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i]
    if (quoted) {
      if (ch === '"' && text[i + 1] === '"') {
        cell += '"'
        i += 1
      } else if (ch === '"') {
        quoted = false
      } else {
        cell += ch
      }
      continue
    }
    if (ch === '"') quoted = true
    else if (ch === ',') {
      row.push(cell.trim())
      cell = ''
    } else if (ch === '\n') {
      row.push(cell.trim())
      if (row.some((item) => item.length)) rows.push(row)
      row = []
      cell = ''
    } else if (ch !== '\r') {
      cell += ch
    }
  }
  row.push(cell.trim())
  if (row.some((item) => item.length)) rows.push(row)
  return rows
}

function cellText(cell: { text?: string; value?: unknown }): string {
  try {
    if (typeof cell.text === 'string' && cell.text) return cell.text
  } catch {
    // exceljs 在部分富文本单元格上读取 text 可能抛错，回退到原始值
  }
  return cell.value == null ? '' : String(cell.value)
}

async function loadSheet() {
  loading.value = true
  error.value = ''
  truncated.value = false
  try {
    if (props.filename.toLowerCase().endsWith('.csv')) {
      const text = new TextDecoder('utf-8').decode(props.data)
      sheets.value = [{ name: 'CSV', rows: clip(parseCsv(text)) }]
    } else {
      const ExcelJS = await import('exceljs')
      const wb = new ExcelJS.Workbook()
      await wb.xlsx.load(props.data.slice(0))
      sheets.value = wb.worksheets.map((ws) => {
        const rows: string[][] = []
        ws.eachRow({ includeEmpty: false }, (row, rowNumber) => {
          if (rowNumber > MAX_ROWS) {
            truncated.value = true
            return
          }
          const values: string[] = []
          row.eachCell({ includeEmpty: true }, (cell, col) => {
            if (col > MAX_COLS) {
              truncated.value = true
              return
            }
            values[col - 1] = cellText(cell)
          })
          rows.push(values)
        })
        if (ws.rowCount > MAX_ROWS) truncated.value = true
        return { name: ws.name, rows }
      })
    }
    active.value = 0
  } catch {
    error.value = pt('loadFailed')
  } finally {
    loading.value = false
  }
}

function clip(rows: string[][]): string[][] {
  if (rows.length > MAX_ROWS || rows.some((row) => row.length > MAX_COLS)) truncated.value = true
  return rows.slice(0, MAX_ROWS).map((row) => row.slice(0, MAX_COLS))
}

const current = computed(() => sheets.value[active.value])

onMounted(() => { void loadSheet() })
watch(() => props.data, () => { void loadSheet() })
</script>

<template>
  <div class="sheet-viewer">
    <div class="toolbar">
      <button v-for="(sheet, idx) in sheets" :key="sheet.name" type="button" :class="{ active: idx === active }" @click="active = idx">{{ sheet.name }}</button>
      <a :href="downloadUrl">{{ pt('download') }}</a>
    </div>
    <p v-if="loading" class="muted">{{ pt('loading') }}</p>
    <p v-else-if="error" class="err">{{ error }}</p>
    <p v-if="truncated" class="muted">{{ pt('sheetLimit', { rows: MAX_ROWS, cols: MAX_COLS }) }}</p>
    <div v-if="current" class="table-wrap">
      <table>
        <tbody>
          <tr v-for="(row, r) in current.rows" :key="r">
            <td v-for="(cell, c) in row" :key="c">{{ cell }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style scoped>
.sheet-viewer { display: grid; gap: 8px; min-width: 0; }
.toolbar { display: flex; flex-wrap: wrap; gap: 6px; }
.toolbar button, .toolbar a { border: 1px solid var(--border-subtle, #2a3548); background: var(--bg-canvas, #0f141e); color: var(--text-primary, #e2e8f0); border-radius: 6px; padding: 4px 8px; font-size: 12px; text-decoration: none; }
.toolbar button.active { border-color: var(--accent-primary, #3b82f6); color: var(--accent-primary, #3b82f6); }
.table-wrap { overflow: auto; max-height: 72vh; border: 1px solid var(--border-subtle, #2a3548); border-radius: 8px; }
table { border-collapse: collapse; min-width: 100%; }
td { border: 1px solid var(--border-subtle, #2a3548); padding: 4px 8px; font-size: 12px; white-space: nowrap; }
tr:first-child td { position: sticky; top: 0; background: var(--bg-surface, #161d2b); font-weight: 600; }
.muted { color: var(--text-muted, #94a3b8); font-size: 12px; }
.err { color: #f87171; }
</style>
