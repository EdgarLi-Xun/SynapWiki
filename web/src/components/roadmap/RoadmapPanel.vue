<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { CheckCircle2, Clock, Flame, GitFork, Plus, Sparkles, Trash2 } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import RoadmapGraph from './RoadmapGraph.vue'
import { confirmDialog } from '../ui/dialog'

type RoadmapSummary = {
  id: string
  title: string
  description: string | null
  node_count: number
  mastered_count: number
}

type NodeView = {
  id: string
  stage_id: string | null
  title: string
  difficulty: 'required' | 'advanced' | 'project' | 'source_code'
  estimated_hours: number | null
  linked_doc_ids: string[]
  prerequisite_ids?: string[]
  graph_pos?: { x: number; y: number } | null
  external_resources: { title?: string; url?: string }[]
  progress_status: 'todo' | 'learning' | 'mastered' | 'review'
}

type StageView = {
  id: string
  title: string
  estimated_hours: number | null
  nodes: NodeView[]
}

type RoadmapDetail = {
  id: string
  title: string
  description: string | null
  stages: StageView[]
  unstaged_nodes: NodeView[]
  total_nodes: number
  mastered_nodes: number
}

type CheckinView = {
  id: string
  checkin_date: string
  duration_minutes: number
  reflection_md: string
  artifact_urls: string[]
}

const props = defineProps<{ spaceId: string }>()
const emit = defineEmits<{ openDoc: [id: string] }>()

const roadmaps = ref<RoadmapSummary[]>([])
const activeId = ref<string | null>(null)
const detail = ref<RoadmapDetail | null>(null)
const checkins = ref<CheckinView[]>([])
const teamProgress = ref<Array<{ user_id: string; display_name: string; mastered_count: number; learning_count: number; total_nodes: number }>>([])
const heatmap = ref<{ days: { date: string; minutes: number; count: number }[]; total_minutes: number; streak: number } | null>(null)
const displayMode = ref<'list' | 'graph' | 'timeline'>('list')
const weeklyGoalMin = ref<number>(Number(localStorage.getItem('roadmap_weekly_goal_min') || 180) || 180)
const quizOpen = ref(false)
const quizTitle = ref('')
const quizText = ref('')
const quizBusy = ref(false)

const thisWeekMinutes = computed(() => {
  const days = heatmap.value?.days ?? []
  const cutoff = new Date()
  cutoff.setDate(cutoff.getDate() - 6)
  const cutKey = cutoff.toISOString().slice(0, 10)
  return days.filter((d) => d.date >= cutKey).reduce((acc, d) => acc + d.minutes, 0)
})

const weeklyPct = computed(() => {
  if (!weeklyGoalMin.value) return 0
  return Math.min(100, Math.round((thisWeekMinutes.value / weeklyGoalMin.value) * 100))
})

function saveWeeklyGoal() {
  const val = Math.max(15, Math.min(2400, Number(weeklyGoalMin.value) || 180))
  weeklyGoalMin.value = val
  localStorage.setItem('roadmap_weekly_goal_min', String(val))
}

async function openNodeQuiz(node: NodeView) {
  quizOpen.value = true
  quizTitle.value = node.title
  quizText.value = ''
  quizBusy.value = true
  try {
    await postSSE(
      '/api/v1/ai/assist',
      {
        action: 'quiz',
        selection_md: `学习节点：${node.title}\n难度：${diffLabels[node.difficulty] || node.difficulty}\n预计学时：${node.estimated_hours ?? '未指定'} 小时`,
      },
      ({ event, data }) => {
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) quizText.value += payload.content
        }
      },
    )
  } catch (err) {
    quizText.value = err instanceof ApiClientError ? err.message : '生成自测题失败（请确认已配置 Chat 模型）'
  } finally {
    quizBusy.value = false
  }
}
const allGraphNodes = computed(() => {
  if (!detail.value) return []
  return [...detail.value.stages.flatMap((s) => s.nodes), ...detail.value.unstaged_nodes]
})
const error = ref('')

const newRMTitle = ref('')
const newStageTitle = ref('')
const newNodeTitle = ref('')
const newNodeStage = ref('')
const newNodeDiff = ref<'required' | 'advanced' | 'project' | 'source_code'>('required')
const newNodeHours = ref<number | undefined>(2)
const newNodeURL = ref('')

const checkinOpen = ref(false)
const checkinNodeId = ref<string | null>(null)
const checkinMinutes = ref(45)
const checkinArtifact = ref('')
const checkinReflection = ref('')
const checkinSaveNote = ref(false)

const diffLabels: Record<string, string> = {
  required: '必学',
  advanced: '进阶',
  project: '实战',
  source_code: '源码精读',
}

const statusLabels: Record<string, string> = {
  todo: '未开始',
  learning: '学习中',
  mastered: '已掌握',
  review: '需复习',
}

const progressPct = computed(() => {
  if (!detail.value || detail.value.total_nodes === 0) return 0
  return Math.round((detail.value.mastered_nodes / detail.value.total_nodes) * 100)
})

async function loadList() {
  if (!props.spaceId) return
  error.value = ''
  try {
    const [rms, hm] = await Promise.all([
      api<RoadmapSummary[]>(`/api/v1/spaces/${props.spaceId}/roadmaps`),
      api<{ days: { date: string; minutes: number; count: number }[]; total_minutes: number; streak: number }>('/api/v1/checkins/heatmap'),
    ])
    roadmaps.value = rms
    heatmap.value = hm
    if (!activeId.value && roadmaps.value.length) {
      await openRoadmap(roadmaps.value[0].id)
    } else if (activeId.value && !roadmaps.value.some((r) => r.id === activeId.value)) {
      activeId.value = null
      detail.value = null
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载路线图失败'
  }
}

async function forkRoadmap(id: string) {
  try {
    const res = await api<{ id: string }>(`/api/v1/roadmaps/${id}/fork`, {
      method: 'POST',
      body: JSON.stringify({ space_id: props.spaceId }),
    })
    await loadList()
    await openRoadmap(res.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : 'Fork 路线图失败'
  }
}

const heatCells = computed(() => {
  const map = new Map((heatmap.value?.days ?? []).map((d) => [d.date, d.minutes]))
  const cells: { date: string; level: number; minutes: number }[] = []
  const now = new Date()
  for (let i = 363; i >= 0; i--) {
    const dt = new Date(now)
    dt.setDate(now.getDate() - i)
    const key = dt.toISOString().slice(0, 10)
    const min = map.get(key) || 0
    const level = min === 0 ? 0 : min < 30 ? 1 : min < 60 ? 2 : min < 120 ? 3 : 4
    cells.push({ date: key, level, minutes: min })
  }
  return cells
})

function stageProgress(st: StageView) {
  const total = st.nodes.length
  const done = st.nodes.filter((n) => n.progress_status === 'mastered').length
  const pct = total ? Math.round((done / total) * 100) : 0
  return { done, total, pct }
}

async function openRoadmap(id: string) {
  activeId.value = id
  try {
    const [d, c, tp] = await Promise.all([
      api<RoadmapDetail>(`/api/v1/roadmaps/${id}`),
      api<CheckinView[]>(`/api/v1/checkins?roadmap_id=${id}`),
      api<Array<{ user_id: string; display_name: string; mastered_count: number; learning_count: number; total_nodes: number }>>(`/api/v1/roadmaps/${id}/team-progress`).catch(() => []),
    ])
    detail.value = d
    checkins.value = c
    teamProgress.value = tp
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载路线图详情失败'
  }
}

async function createRoadmap() {
  const title = newRMTitle.value.trim()
  if (!title) return
  try {
    const created = await api<RoadmapSummary>(`/api/v1/spaces/${props.spaceId}/roadmaps`, {
      method: 'POST',
      body: JSON.stringify({ title }),
    })
    newRMTitle.value = ''
    await loadList()
    await openRoadmap(created.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '创建路线图失败'
  }
}

async function deleteRoadmap(id: string) {
  const title = detail.value?.id === id ? detail.value.title : roadmaps.value.find((r) => r.id === id)?.title
  const confirmed = await confirmDialog({
    title: '删除路线图',
    message: title ? `确认删除路线图「${title}」？` : '确认删除此路线图？',
    detail: '路线图下的阶段与节点记录将一并移除。',
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  try {
    await api(`/api/v1/roadmaps/${id}`, { method: 'DELETE' })
    if (activeId.value === id) {
      activeId.value = null
      detail.value = null
    }
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除路线图失败'
  }
}

async function createStage() {
  if (!activeId.value || !newStageTitle.value.trim()) return
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/stages`, {
      method: 'POST',
      body: JSON.stringify({ title: newStageTitle.value.trim(), sort_order: (detail.value?.stages.length ?? 0) * 10 }),
    })
    newStageTitle.value = ''
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '添加阶段失败'
  }
}

async function createNode() {
  if (!activeId.value || !newNodeTitle.value.trim()) return
  try {
    const ext = newNodeURL.value.trim() ? [{ title: '参考链接', url: newNodeURL.value.trim() }] : []
    await api(`/api/v1/roadmaps/${activeId.value}/nodes`, {
      method: 'POST',
      body: JSON.stringify({
        stage_id: newNodeStage.value || null,
        title: newNodeTitle.value.trim(),
        difficulty: newNodeDiff.value,
        estimated_hours: newNodeHours.value ?? null,
        external_resources: ext,
      }),
    })
    newNodeTitle.value = ''
    newNodeURL.value = ''
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '添加节点失败'
  }
}

async function updateProgress(nodeId: string, status: string) {
  if (!activeId.value) return
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/nodes/${nodeId}/progress`, {
      method: 'PUT',
      body: JSON.stringify({ status }),
    })
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '更新进度失败'
  }
}

async function deleteNode(nodeId: string) {
  if (!activeId.value) return
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/nodes/${nodeId}`, { method: 'DELETE' })
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除节点失败'
  }
}

function openCheckin(nodeId: string | null) {
  checkinNodeId.value = nodeId
  checkinOpen.value = true
}

async function submitCheckin() {
  if (!activeId.value) return
  try {
    const urls = checkinArtifact.value.trim() ? [checkinArtifact.value.trim()] : []
    await api('/api/v1/checkins', {
      method: 'POST',
      body: JSON.stringify({
        roadmap_id: activeId.value,
        node_id: checkinNodeId.value,
        duration_minutes: Number(checkinMinutes.value) || 0,
        artifact_urls: urls,
        reflection_md: checkinReflection.value,
        source_channel: 'web',
      }),
    })
    if (checkinSaveNote.value) {
      const today = new Date().toISOString().slice(0, 10)
      const bodyLines = [
        `# 学习打卡 · ${today}`,
        '',
        `- 路线图：${detail.value?.title || ''}`,
        `- 时长：${Number(checkinMinutes.value) || 0} 分钟`,
        ...urls.map((u) => `- 产出：${u}`),
        '',
        checkinReflection.value || '（无心得备注）',
      ]
      await api(`/api/v1/spaces/${props.spaceId}/documents`, {
        method: 'POST',
        body: JSON.stringify({
          title: `学习打卡 · ${today}`,
          doc_type: 'tech_doc',
          content_md: bodyLines.join('\n'),
        }),
      }).catch(() => {})
    }
    checkinOpen.value = false
    checkinArtifact.value = ''
    checkinReflection.value = ''
    checkinSaveNote.value = false
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '打卡失败'
  }
}

watch(() => props.spaceId, () => {
  activeId.value = null
  detail.value = null
  void loadList()
})
onMounted(() => void loadList())
</script>

<template>
  <div class="rm-wrap">
    <p v-if="error" class="rm-err">{{ error }}</p>

    <section v-if="heatmap" class="stage-card">
      <div class="hm-head">
        <strong><Flame :size="14" /> 连续打卡 {{ heatmap.streak }} 天</strong>
        <span class="muted">近 52 周热力图 · 累计 {{ heatmap.total_minutes }} 分钟</span>
      </div>
      <div class="weekly-goal">
        <span class="muted">本周进度 {{ thisWeekMinutes }} /</span>
        <input v-model.number="weeklyGoalMin" type="number" min="15" max="2400" step="15" class="goal-input" aria-label="周学习目标分钟数" @blur="saveWeeklyGoal" />
        <span class="muted">分钟（{{ weeklyPct }}%）</span>
        <div class="goal-track"><div class="goal-fill" :style="{ width: `${weeklyPct}%` }" /></div>
      </div>
      <div class="hm-scroll">
        <div class="hm-grid">
          <div
            v-for="c in heatCells"
            :key="c.date"
            class="hm-cell"
            :class="`lv-${c.level}`"
            :title="`${c.date}: ${c.minutes} 分钟`"
          />
        </div>
      </div>
    </section>

    <div class="rm-create-bar">
      <input v-model="newRMTitle" placeholder="新路线图标题，例如：Go + pgvector 8周实战" @keydown.enter="createRoadmap" />
      <button type="button" class="primary" @click="createRoadmap">
        <Plus :size="14" />
        新建路线图
      </button>
    </div>

    <div v-if="roadmaps.length" class="rm-tabs">
      <button
        v-for="rm in roadmaps"
        :key="rm.id"
        type="button"
        :class="{ active: rm.id === activeId }"
        @click="openRoadmap(rm.id)"
      >
        {{ rm.title }} ({{ rm.mastered_count }}/{{ rm.node_count }})
      </button>
    </div>

    <template v-if="detail">
      <div class="rm-head">
        <div>
          <h2>{{ detail.title }}</h2>
          <p class="muted">总进度：{{ detail.mastered_nodes }} / {{ detail.total_nodes }} ({{ progressPct }}%)</p>
        </div>
        <div class="rm-head-actions">
          <button type="button" class="ghost" :class="{ active: displayMode === 'list' }" @click="displayMode = 'list'">清单</button>
          <button type="button" class="ghost" :class="{ active: displayMode === 'graph' }" @click="displayMode = 'graph'">流程图</button>
          <button type="button" class="ghost" :class="{ active: displayMode === 'timeline' }" @click="displayMode = 'timeline'">时间轴</button>
          <button type="button" class="ghost" @click="forkRoadmap(detail.id)">
            <GitFork :size="14" />
            Fork
          </button>
          <button type="button" class="ghost" @click="openCheckin(null)">
            <CheckCircle2 :size="14" />
            学习打卡
          </button>
          <button type="button" class="ghost danger" @click="deleteRoadmap(detail.id)">
            <Trash2 :size="14" />
          </button>
        </div>
      </div>

      <div class="progress-bar"><div class="fill" :style="{ width: `${progressPct}%` }" /></div>

      <RoadmapGraph v-if="displayMode === 'graph'" :roadmap-id="detail.id" :nodes="allGraphNodes" />

      <section v-else-if="displayMode === 'timeline'" class="timeline-wrap">
        <div v-for="(st, idx) in detail.stages" :key="st.id" class="tl-item">
          <div class="tl-marker">{{ idx + 1 }}</div>
          <div class="tl-body">
            <div class="stage-head">
              <strong>{{ st.title }}</strong>
              <span class="stage-pct">{{ stageProgress(st).done }}/{{ stageProgress(st).total }} · {{ stageProgress(st).pct }}%</span>
            </div>
            <div class="tl-nodes">
              <span v-for="n in st.nodes" :key="n.id" class="tl-chip" :class="`st-${n.progress_status}`">
                {{ n.title }}
                <template v-if="n.estimated_hours"> · {{ n.estimated_hours }}h</template>
              </span>
            </div>
          </div>
        </div>
        <p v-if="!detail.stages.length" class="muted">暂无阶段，先添加阶段以生成时间轴。</p>
      </section>

      <div class="add-row">
        <input v-model="newStageTitle" placeholder="添加阶段/周次（如：Week 1 基础底座）" />
        <button type="button" class="ghost" @click="createStage">加阶段</button>
      </div>

      <div class="add-row">
        <select v-model="newNodeStage">
          <option value="">未分阶段</option>
          <option v-for="st in detail.stages" :key="st.id" :value="st.id">{{ st.title }}</option>
        </select>
        <input v-model="newNodeTitle" placeholder="学习节点标题" />
        <select v-model="newNodeDiff">
          <option value="required">必学</option>
          <option value="advanced">进阶</option>
          <option value="project">实战</option>
          <option value="source_code">源码精读</option>
        </select>
        <input v-model.number="newNodeHours" type="number" min="0.5" step="0.5" style="width:76px" placeholder="学时" />
        <input v-model="newNodeURL" placeholder="可选 GitHub / 外链" />
        <button type="button" class="primary" @click="createNode">加节点</button>
      </div>

      <div class="rm-split">
        <div class="rm-split-main">
          <section v-for="st in detail.stages" :key="st.id" class="stage-card">
            <div class="stage-head">
              <h3>{{ st.title }}</h3>
              <span class="stage-pct">{{ stageProgress(st).done }}/{{ stageProgress(st).total }} · {{ stageProgress(st).pct }}%</span>
            </div>
            <div v-for="node in st.nodes" :key="node.id" class="node-row">
              <select :value="node.progress_status" @change="updateProgress(node.id, ($event.target as HTMLSelectElement).value)">
                <option v-for="(label, key) in statusLabels" :key="key" :value="key">{{ label }}</option>
              </select>
              <span class="diff-pill">{{ diffLabels[node.difficulty] }}</span>
              <strong class="node-title">{{ node.title }}</strong>
              <span v-if="node.estimated_hours" class="muted"><Clock :size="12" /> {{ node.estimated_hours }}h</span>
              <a v-for="(res, i) in node.external_resources" :key="i" :href="res.url" target="_blank" rel="noopener noreferrer" class="ext-link">外链</a>
              <button v-for="docId in node.linked_doc_ids" :key="docId" type="button" class="mini-btn" @click="emit('openDoc', docId)">笔记</button>
              <button type="button" class="mini-btn" title="AI 生成本节点自测题" @click="openNodeQuiz(node)"><Sparkles :size="11" />自测</button>
              <button type="button" class="mini-btn" @click="openCheckin(node.id)">打卡</button>
              <button type="button" class="mini-btn danger" @click="deleteNode(node.id)">删</button>
            </div>
          </section>

          <section v-if="detail.unstaged_nodes.length" class="stage-card">
            <h3>未分阶段节点</h3>
            <div v-for="node in detail.unstaged_nodes" :key="node.id" class="node-row">
              <select :value="node.progress_status" @change="updateProgress(node.id, ($event.target as HTMLSelectElement).value)">
                <option v-for="(label, key) in statusLabels" :key="key" :value="key">{{ label }}</option>
              </select>
              <span class="diff-pill">{{ diffLabels[node.difficulty] }}</span>
              <strong class="node-title">{{ node.title }}</strong>
              <button type="button" class="mini-btn" @click="openCheckin(node.id)">打卡</button>
              <button type="button" class="mini-btn danger" @click="deleteNode(node.id)">删</button>
            </div>
          </section>
        </div>

        <aside class="rm-split-side">
          <section v-if="quizOpen" class="stage-card">
            <div class="stage-head">
              <h3><Sparkles :size="13" /> 节点自测 · {{ quizTitle }}</h3>
              <button type="button" class="mini-btn" @click="quizOpen = false">关闭</button>
            </div>
            <pre class="quiz-out">{{ quizText || (quizBusy ? 'AI 出题中…' : '') }}</pre>
          </section>

          <section v-if="checkinOpen" class="stage-card">
            <h3>提交学习打卡</h3>
            <div class="checkin-form">
              <label>时长（分钟）<input v-model.number="checkinMinutes" type="number" min="0" max="1440" /></label>
              <label>实战产出链接（Commit / PR / Demo URL）<input v-model="checkinArtifact" placeholder="https://github.com/..." /></label>
              <label>学习心得（Markdown）<textarea v-model="checkinReflection" rows="3" placeholder="记录关键收获与踩坑…" /></label>
              <label class="save-note-chk"><input v-model="checkinSaveNote" type="checkbox" /> 同步沉淀为正式技术笔记</label>
              <div class="rm-head-actions">
                <button type="button" class="ghost" @click="checkinOpen = false">取消</button>
                <button type="button" class="primary" @click="submitCheckin">提交打卡</button>
              </div>
            </div>
          </section>

          <section v-if="teamProgress.length" class="stage-card">
            <h3>团队共学进度看板</h3>
            <div v-for="m in teamProgress" :key="m.user_id" class="team-row">
              <strong>{{ m.display_name }}</strong>
              <div class="team-track"><div class="team-fill" :style="{ width: `${m.total_nodes ? Math.round((m.mastered_count / m.total_nodes) * 100) : 0}%` }" /></div>
              <span class="muted">已掌握 {{ m.mastered_count }}/{{ m.total_nodes }} · 学习中 {{ m.learning_count }}</span>
            </div>
          </section>

          <section class="stage-card">
            <h3>近期打卡记录</h3>
            <p v-if="!checkins.length" class="muted">暂无打卡记录。</p>
            <div v-for="c in checkins" :key="c.id" class="checkin-row">
              <strong>{{ c.checkin_date }} · {{ c.duration_minutes }} 分钟</strong>
              <p v-if="c.reflection_md">{{ c.reflection_md }}</p>
              <a v-for="(u, i) in c.artifact_urls" :key="i" :href="u" target="_blank" rel="noopener noreferrer" class="ext-link">{{ u }}</a>
            </div>
          </section>
        </aside>
      </div>
    </template>
    <p v-else class="muted">还没有学习路线图，在上方输入标题创建第一条技术栈学习路径。</p>
  </div>
</template>

<style scoped>
.rm-wrap { display: grid; gap: 14px; }
.rm-create-bar, .add-row, .rm-head-actions, .rm-tabs { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.rm-create-bar input { flex: 1; min-width: 220px; }
.rm-tabs button { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 999px; padding: 5px 12px; cursor: pointer; font-size: 13px; }
.rm-tabs button.active { border-color: var(--accent-primary); color: var(--accent-primary); }
.rm-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; }
.rm-head h2 { margin: 0; }
.progress-bar { height: 8px; border-radius: 999px; background: var(--bg-elevated); overflow: hidden; }
.progress-bar .fill { height: 100%; background: var(--accent-success); transition: width 0.2s; }
.rm-split { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: 14px; align-items: start; }
.rm-split-main, .rm-split-side { display: grid; gap: 14px; min-width: 0; }
@media (max-width: 1100px) { .rm-split { grid-template-columns: 1fr; } }
.stage-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 8px; }
.stage-card h3 { margin: 0; font-size: 15px; }
.stage-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.stage-pct { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); }
.save-note-chk { display: flex !important; align-items: center; gap: 6px; font-size: 12px; color: var(--text-primary) !important; }
.node-row { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; padding: 6px 8px; background: var(--bg-canvas); border-radius: 8px; font-size: 13px; }
.node-title { flex: 1; min-width: 140px; }
.diff-pill { font-size: 11px; padding: 2px 6px; border-radius: 4px; background: var(--bg-elevated); color: var(--accent-primary); }
.ext-link { color: var(--accent-primary); font-size: 12px; }
.mini-btn { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 6px; padding: 2px 8px; font-size: 12px; cursor: pointer; }
.mini-btn.danger, .ghost.danger { color: #f87171; }
.checkin-form { display: grid; gap: 8px; }
.checkin-form label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
.checkin-row { border-top: 1px solid var(--border-subtle); padding-top: 8px; font-size: 13px; }
.checkin-row p { margin: 4px 0; white-space: pre-wrap; }
input, select, textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; display: inline-flex; align-items: center; gap: 4px; }
.rm-err { margin: 0; color: #f87171; font-size: 13px; }
.hm-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 13px; }
.hm-head strong { display: inline-flex; align-items: center; gap: 5px; color: var(--accent-warning); }
.hm-scroll { overflow-x: auto; padding-bottom: 2px; }
.hm-grid { display: grid; grid-auto-flow: column; grid-template-rows: repeat(7, 10px); grid-auto-columns: 10px; gap: 3px; width: max-content; }
.hm-cell { width: 10px; height: 10px; border-radius: 2px; background: var(--bg-elevated); }
.hm-cell.lv-1 { background: color-mix(in srgb, var(--accent-success) 30%, var(--bg-elevated)); }
.hm-cell.lv-2 { background: color-mix(in srgb, var(--accent-success) 55%, var(--bg-elevated)); }
.hm-cell.lv-3 { background: color-mix(in srgb, var(--accent-success) 80%, var(--bg-elevated)); }
.hm-cell.lv-4 { background: var(--accent-success); }
.team-row { display: grid; grid-template-columns: 110px minmax(0, 1fr) auto; align-items: center; gap: 10px; font-size: 12px; }
.team-track { height: 7px; border-radius: 999px; background: var(--bg-elevated); overflow: hidden; }
.team-fill { height: 100%; background: var(--accent-primary); }
.ghost.active { border-color: var(--accent-primary); color: var(--accent-primary); }
.weekly-goal { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; font-size: 12px; }
.goal-input { width: 64px; padding: 3px 6px; font-size: 12px; }
.goal-track { flex: 1; min-width: 120px; height: 6px; border-radius: 999px; background: var(--bg-elevated); overflow: hidden; }
.goal-fill { height: 100%; background: var(--accent-primary); transition: width 0.2s; }
.timeline-wrap { display: grid; gap: 10px; }
.tl-item { display: grid; grid-template-columns: 32px minmax(0, 1fr); gap: 10px; align-items: start; }
.tl-marker { width: 28px; height: 28px; border-radius: 999px; background: var(--accent-primary); color: #fff; font-size: 12px; font-weight: 700; display: grid; place-items: center; }
.tl-body { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.tl-nodes { display: flex; flex-wrap: wrap; gap: 6px; }
.tl-chip { font-size: 12px; padding: 3px 8px; border-radius: 6px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); }
.tl-chip.st-mastered { border-color: var(--accent-success); color: var(--accent-success); }
.tl-chip.st-learning { border-color: var(--accent-primary); color: var(--accent-primary); }
.quiz-out { margin: 0; white-space: pre-wrap; word-break: break-word; font-size: 12px; line-height: 1.55; max-height: 360px; overflow: auto; font-family: inherit; }
</style>
