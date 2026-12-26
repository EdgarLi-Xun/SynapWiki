/**
 * 英文文案表入口：聚合各业务分组，并以中文 MessageSchema 约束键结构。
 */
import type { MessageSchema } from '../zh-CN'
import common from './common'
import auth from './auth'
import workspace from './workspace'
import qa from './qa'
import views from './views'
import modals from './modals'
import settings from './settings'
import roadmap from './roadmap'

const enUS: MessageSchema = {
  common,
  auth,
  workspace,
  qa,
  views,
  modals,
  settings,
  roadmap,
}

export default enUS
