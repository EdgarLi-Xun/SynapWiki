/**
 * 简体中文文案表入口：聚合 common / auth / workspace / qa / views / modals / settings / roadmap 分组。
 */
import common from './common'
import auth from './auth'
import workspace from './workspace'
import qa from './qa'
import views from './views'
import modals from './modals'
import settings from './settings'
import roadmap from './roadmap'

const zhCN = {
  common,
  auth,
  workspace,
  qa,
  views,
  modals,
  settings,
  roadmap,
}

export default zhCN
export type MessageSchema = typeof zhCN
