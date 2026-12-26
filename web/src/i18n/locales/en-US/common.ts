/**
 * 英文通用文案：应用名、语言切换、通用操作、对话框、角色、主题、错误与计量单位。
 */
import type commonZh from '../zh-CN/common'

const common: typeof commonZh = {
  appName: 'SynapWiki',
  // 语言切换相关文案
  lang: {
    label: 'Language',
    zhCN: '简体中文',
    enUS: 'English',
    switchToEn: 'Switch to English',
    switchToZh: '切换为简体中文',
    toggleTitle: 'Switch UI language (中文 / English)',
  },
  // 通用操作按钮文案
  actions: {
    confirm: 'Confirm',
    ok: 'OK',
    cancel: 'Cancel',
    close: 'Close',
    save: 'Save',
    saving: 'Saving…',
    create: 'Create',
    creating: 'Creating…',
    edit: 'Edit',
    delete: 'Delete',
    deleting: 'Deleting…',
    confirmDelete: 'Confirm Delete',
    remove: 'Remove',
    refresh: 'Refresh',
    loading: 'Loading…',
    search: 'Search',
    reset: 'Reset',
    apply: 'Apply',
    copy: 'Copy',
    copied: 'Copied',
    export: 'Export',
    import: 'Import',
    upload: 'Upload',
    download: 'Download',
    retry: 'Retry',
    back: 'Back',
    backToWorkspace: 'Back to Workspace',
    all: 'All',
    none: 'None',
    enable: 'Enable',
    disable: 'Disable',
    submit: 'Submit',
    submitting: 'Submitting…',
    done: 'Done',
    preview: 'Preview',
    expand: 'Expand',
    collapse: 'Collapse',
    restore: 'Restore',
    view: 'View',
    add: 'Add',
    clear: 'Clear',
  },
  // 全局对话框文案
  dialog: {
    confirmDangerTitle: 'Confirm Dangerous Action',
    confirmWarningTitle: 'Please Confirm',
    confirmTitle: 'Confirm',
    confirmDelete: 'Confirm Delete',
    confirm: 'Confirm',
    ok: 'OK',
    cancel: 'Cancel',
    close: 'Close',
  },
  // 角色与认证通用文案
  auth: {
    admin: 'Admin',
    member: 'Member',
    owner: 'Owner',
    editor: 'Editor',
    viewer: 'Viewer',
    bootstrapError: 'Unable to connect to the backend service. Please try again later.',
  },
  // 主题与外观文案
  theme: {
    toggleMode: 'Toggle light/dark mode',
    light: 'Light',
    dark: 'Dark',
    system: 'System',
    // 主题预设名称
    presets: {
      midnight: 'Midnight',
      emerald: 'Emerald',
      slate: 'Slate',
      paper: 'Paper',
    },
    importInvalidObject: 'Theme JSON must be an object.',
    importParseFailed: 'Failed to parse JSON. Please check the syntax.',
  },
  // 通用错误提示
  errors: {
    network: 'Network request failed. Please try again later.',
    unknown: 'Operation failed. Please try again later.',
  },
  // 带数量插值的计量单位
  units: {
    // docs：含插值或特殊占位，翻译时需保留花括号内容
    docs: '{count} docs',
    // items：含插值或特殊占位，翻译时需保留花括号内容
    items: '{count} items',
    // days：含插值或特殊占位，翻译时需保留花括号内容
    days: '{count} days',
  },
}

export default common
