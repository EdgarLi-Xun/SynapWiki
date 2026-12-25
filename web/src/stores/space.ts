import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'

export type SpaceItem = {
  id: string
  slug: string
  name: string
  description?: string | null
  space_type: 'personal' | 'team'
  visibility: string
  default_view: string
  owner_id?: string
  settings?: Record<string, unknown>
  can_manage?: boolean
  can_manage_members?: boolean
}

type GroupedSpaces = {
  personal: SpaceItem[]
  team: SpaceItem[]
}

export const useSpaceStore = defineStore('space', () => {
  const personal = ref<SpaceItem[]>([])
  const team = ref<SpaceItem[]>([])
  const currentId = ref<string>('')

  const current = computed(() => [...personal.value, ...team.value].find((item) => item.id === currentId.value) ?? null)

  async function load() {
    const data = await api<GroupedSpaces>('/api/v1/spaces')
    personal.value = data.personal
    team.value = data.team
    const all = [...data.personal, ...data.team]
    if (!currentId.value || !all.some((item) => item.id === currentId.value)) {
      currentId.value = data.personal[0]?.id || data.team[0]?.id || ''
    }
  }

  function select(id: string) {
    currentId.value = id
  }

  async function createTeam(
    name: string,
    slug: string,
    opts?: { description?: string; visibility?: string; default_view?: string },
  ) {
    const created = await api<SpaceItem>('/api/v1/spaces', {
      method: 'POST',
      body: JSON.stringify({
        name,
        slug,
        description: opts?.description ?? '',
        visibility: opts?.visibility ?? 'internal',
        default_view: opts?.default_view ?? 'tech_doc',
      }),
    })
    await load()
    return created
  }

  return { personal, team, currentId, current, load, select, createTeam }
})
