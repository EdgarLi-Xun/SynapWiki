import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'

export type SpaceItem = {
  id: string
  slug: string
  name: string
  space_type: 'personal' | 'team'
  visibility: string
  default_view: string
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
    if (!currentId.value) {
      currentId.value = data.personal[0]?.id || data.team[0]?.id || ''
    }
  }

  function select(id: string) {
    currentId.value = id
  }

  async function createTeam(name: string, slug: string) {
    await api('/api/v1/spaces', {
      method: 'POST',
      body: JSON.stringify({ name, slug, visibility: 'internal' }),
    })
    await load()
  }

  return { personal, team, currentId, current, load, select, createTeam }
})
