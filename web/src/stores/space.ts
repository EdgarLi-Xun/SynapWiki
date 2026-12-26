/**
 * 空间（Space）状态 Store：维护个人空间与团队空间列表、当前选中空间及团队空间创建操作。
 */
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '../lib/api'

/**
 * 单个知识空间的数据结构。
 */
export type SpaceItem = {
  /** 空间唯一标识 */
  id: string
  /** 空间短标识（URL 别名） */
  slug: string
  /** 空间显示名称 */
  name: string
  /** 空间简介描述，可选或为 null */
  description?: string | null
  /** 空间类型：personal 个人空间、team 团队空间 */
  space_type: 'personal' | 'team'
  /** 可见性范围（如 'internal'、'private'、'public'） */
  visibility: string
  /** 默认视图模式（如 'tech_doc'） */
  default_view: string
  /** 空间所有者用户 ID，可选 */
  owner_id?: string
  /** 空间扩展配置对象，可选 */
  settings?: Record<string, unknown>
  /** 当前用户是否拥有空间管理权限，可选 */
  can_manage?: boolean
  /** 当前用户是否拥有成员管理权限，可选 */
  can_manage_members?: boolean
  /** 当前用户是否拥有写入权限，可选（未下发时不视为只读） */
  can_write?: boolean
}

/**
 * 按空间类型分组的后端列表响应结构。
 */
type GroupedSpaces = {
  /** 个人空间列表 */
  personal: SpaceItem[]
  /** 团队空间列表 */
  team: SpaceItem[]
}

/**
 * 空间列表与当前上下文管理 Store。
 */
export const useSpaceStore = defineStore('space', () => {
  // 个人空间列表
  const personal = ref<SpaceItem[]>([])
  // 团队空间列表
  const team = ref<SpaceItem[]>([])
  // 当前选中的空间 ID，未选中时为空字符串
  const currentId = ref<string>('')

  // 当前选中的完整空间对象，在全部空间中未匹配到时返回 null
  const current = computed(() => [...personal.value, ...team.value].find((item) => item.id === currentId.value) ?? null)
  // 当前用户可写入的团队空间列表（显式为 false 的空间会被过滤）
  const writableTeams = computed(() => team.value.filter((item) => item.can_write !== false))
  // 是否存在至少一个可写入的团队空间
  const hasWritableTeam = computed(() => writableTeams.value.length > 0)
  /**
   * 判断指定空间 ID 是否属于个人空间。
   */
  const isPersonalSpace = (spaceId?: string | null) =>
    // 传入 ID 非空且命中个人空间列表时返回 true
    Boolean(spaceId && personal.value.some((item) => item.id === spaceId))

  /**
   * 从后端重新拉取个人与团队空间列表，并在当前选中空间失效时自动回退到首个可用空间。
   */
  async function load() {
    // 请求分组空间列表接口
    const data = await api<GroupedSpaces>('/api/v1/spaces')
    // 更新个人空间与团队空间列表
    personal.value = data.personal
    team.value = data.team
    // 合并全部空间用于校验当前选中项有效性
    const all = [...data.personal, ...data.team]
    // 若尚未选中空间或原选中空间已不存在，则优先回退到首个个人空间，其次首个团队空间，否则置空
    if (!currentId.value || !all.some((item) => item.id === currentId.value)) {
      currentId.value = data.personal[0]?.id || data.team[0]?.id || ''
    }
  }

  /**
   * 切换当前激活的空间 ID。
   */
  function select(id: string) {
    // 更新当前空间标识
    currentId.value = id
  }

  /**
   * 创建新的团队空间并刷新本地空间列表。
   */
  async function createTeam(
    name: string,
    slug: string,
    opts?: { description?: string; visibility?: string; default_view?: string },
  ) {
    // 调用创建空间接口，未传的可选参数使用默认空描述、internal 可见性与 tech_doc 默认视图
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
    // 创建完成后重新拉取完整空间列表以同步权限和分组
    await load()
    // 返回服务端创建的空间实体
    return created
  }

  // 暴露空间状态、派生属性及空间操作方法
  return { personal, team, writableTeams, hasWritableTeam, isPersonalSpace, currentId, current, load, select, createTeam }
})
