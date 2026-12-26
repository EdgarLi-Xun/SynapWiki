/**
 * 简体中文通用文案：应用名、语言切换、通用操作、对话框、角色、主题、错误与计量单位。
 */
export default {
  appName: 'SynapWiki',
  // 语言切换相关文案
  lang: {
    label: '语言',
    zhCN: '简体中文',
    enUS: 'English',
    switchToEn: 'Switch to English',
    switchToZh: '切换为简体中文',
    toggleTitle: '切换界面语言（中文 / English）',
  },
  // 通用操作按钮文案
  actions: {
    confirm: '确认',
    ok: '确定',
    cancel: '取消',
    close: '关闭',
    save: '保存',
    saving: '保存中…',
    create: '新建',
    creating: '创建中…',
    edit: '编辑',
    delete: '删除',
    deleting: '删除中…',
    confirmDelete: '确认删除',
    remove: '移除',
    refresh: '刷新',
    loading: '加载中…',
    search: '搜索',
    reset: '重置',
    apply: '应用',
    copy: '复制',
    copied: '已复制',
    export: '导出',
    import: '导入',
    upload: '上传',
    download: '下载',
    retry: '重试',
    back: '返回',
    backToWorkspace: '返回工作台',
    all: '全部',
    none: '无',
    enable: '启用',
    disable: '禁用',
    submit: '提交',
    submitting: '提交中…',
    done: '完成',
    preview: '预览',
    expand: '展开',
    collapse: '收起',
    restore: '恢复',
    view: '查看',
    add: '添加',
    clear: '清空',
  },
  // 全局对话框文案
  dialog: {
    confirmDangerTitle: '确认危险操作',
    confirmWarningTitle: '请确认操作',
    confirmTitle: '确认',
    confirmDelete: '确认删除',
    confirm: '确认',
    ok: '确定',
    cancel: '取消',
    close: '关闭',
  },
  // 角色与认证通用文案
  auth: {
    admin: '管理员',
    member: '成员',
    owner: '所有者',
    editor: '编辑者',
    viewer: '只读',
    bootstrapError: '无法连接后端服务，请稍后重试',
  },
  // 主题与外观文案
  theme: {
    toggleMode: '切换亮/暗模式',
    light: '亮色',
    dark: '暗色',
    system: '跟随系统',
    // 主题预设名称
    presets: {
      midnight: '午夜蓝',
      emerald: '翡翠绿',
      slate: '岩灰',
      paper: '暖纸',
    },
    importInvalidObject: '主题 JSON 必须是对象结构',
    importParseFailed: 'JSON 解析失败，请检查格式',
  },
  // 通用错误提示
  errors: {
    network: '网络请求失败，请稍后重试',
    unknown: '操作失败，请稍后重试',
  },
  // 带数量插值的计量单位
  units: {
    // docs：含插值或特殊占位，翻译时需保留花括号内容
    docs: '{count} 篇',
    // items：含插值或特殊占位，翻译时需保留花括号内容
    items: '{count} 项',
    // days：含插值或特殊占位，翻译时需保留花括号内容
    days: '{count} 天',
  },
}
