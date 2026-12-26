/**
 * 简体中文认证与初始化文案：登录、注册、安装向导与数据库探测提示。
 */
export default {
  brandBadge: '自托管 AI 知识库',
  // 标签页文案
  tabs: {
    login: '账号登录',
    register: '账号注册',
    inviteRegister: '邀请注册',
  },
  // 登录表单文案
  login: {
    title: '进入工作台',
    usernameLabel: '用户名或邮箱',
    // usernamePlaceholder：含插值或特殊占位，翻译时需保留花括号内容
    usernamePlaceholder: "you{'@'}company.com",
    passwordLabel: '密码',
    submit: '登录',
    submitting: '登录中…',
    // ssoButton：含插值或特殊占位，翻译时需保留花括号内容
    ssoButton: '使用 {provider} 单点登录',
    ssoError: '单点登录失败或已取消，请重试或使用账号密码登录',
    failed: '登录失败',
  },
  // 注册表单文案
  register: {
    title: '加入 SynapWiki',
    disabledTitle: '注册已关闭',
    disabledTip: '当前站点已禁止注册，仅允许管理员直接创建账号。如已有账号请返回登录。',
    backToLogin: '返回登录',
    inviteOnlyTip: '当前站点仅允许邀请注册，请填写管理员提供的邀请码。',
    inviteLabel: '邀请码',
    inviteLabelOptional: '邀请码（选填）',
    invitePlaceholder: '粘贴管理员生成的邀请码',
    invitePlaceholderOptional: '选填：填写管理员邀请码可按邀请角色加入',
    emailLabel: '邮箱',
    usernameLabel: '用户名',
    displayNameLabel: '显示名',
    passwordLabel: '密码（8~128 位）',
    submit: '注册并进入工作台',
    submitting: '注册中…',
    failed: '注册失败',
  },
  // 初始化向导文案
  setup: {
    eyebrow: '初始化',
    title: '欢迎使用 SynapWiki',
    defaultSpaceName: '个人空间',
    // stepProgress：含插值或特殊占位，翻译时需保留花括号内容
    stepProgress: '第 {current} / {total} 步',
    dbFromEnv: '数据库已由环境变量托管，已跳过配库步骤。',
    dbFromFile: '数据库配置已从本地 config.json 加载。',
    goToLogin: '前往登录',
    prev: '上一步',
    next: '下一步',
    saveAndContinue: '保存并继续',
    finish: '完成初始化',
    // 标签页文案
    tabs: {
      init: '从零开始',
      restore: '从备份恢复',
    },
    // restore 分组文案
    restore: {
      configureDbFirst: '请先在「从零开始」第 1 步完成数据库连接配置并保存，再切换至此处执行恢复。',
      alreadyInitialized: '当前数据库已初始化，恢复入口已锁定，请直接前往登录。',
      hint: '仅未初始化数据库开放。校验 manifest 与逐文件 SHA-256 后批量灌库并自动入队重建向量索引。',
      uploadLabel: '上传备份包（.sw-backup.tar.gz 或 .enc）',
      localPathLabel: '或指定服务器 DATA_DIR/backups/ 内的文件名',
      passphraseLabel: '解密口令（恢复加密备份 .enc 时必填）',
      passphrasePlaceholder: '明文备份留空',
      previewPassed: '清单预校验通过',
      backupTypeSpace: '单空间包',
      backupTypeFull: '全量包',
      // previewVersions：含插值或特殊占位，翻译时需保留花括号内容
      previewVersions: 'Schema v{schema} / 服务 v{server} · App {app}',
      // previewMeta：含插值或特殊占位，翻译时需保留花括号内容
      previewMeta: '打包时间 {time} · 文件 {files} 个（附件 {assets}） · {encryption} · {vectors}',
      encrypted: 'SWENC1 加密',
      plaintext: '明文归档',
      withVectors: '含向量',
      reindexAfterRestore: '恢复后自动重建向量',
      completeTitle: '恢复完成',
      // completeMeta：含插值或特殊占位，翻译时需保留花括号内容
      completeMeta: 'Schema v{schema} · App v{app}',
      assetsRestored: '附件还原',
      reindexQueued: '待重建向量',
      previewBtn: '预校验清单',
      previewing: '校验中…',
      restoreBtn: '开始恢复',
      restoring: '校验与恢复中…',
    },
    // db 分组文案
    db: {
      setupToken: '安装口令',
      host: '主机',
      port: '端口',
      database: '数据库',
      user: '用户',
      password: '密码',
      sslMode: 'SSL 模式',
      dsnLabel: '或粘贴 DSN',
      // dsnPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
      dsnPlaceholder: "postgres://user:pass{'@'}host:5432/db?sslmode=disable",
      testBtn: '测试连接与检测扩展',
      schemaEmpty: '空库',
      schemaExisting: '已有业务表',
      // installedExtensions：含插值或特殊占位，翻译时需保留花括号内容
      installedExtensions: '已安装扩展：{list}',
      // missingExtensions：含插值或特殊占位，翻译时需保留花括号内容
      missingExtensions: '缺失扩展：{list}',
      copySql: '复制修复 SQL',
      sqlCopied: '已复制 SQL',
    },
    // admin 分组文案
    admin: {
      alreadyInitialized: '检测到已初始化的数据库，请直接登录。',
    },
    // 空间相关文案
    space: {
      nameLabel: '默认个人空间名称',
      slugLabel: '空间标识',
    },
    // model 分组文案
    model: {
      hint: '可选：配置初始模型。也可以稍后在设置中完成。',
      nameLabel: '模型名称',
      namePlaceholder: '可留空跳过',
      providerLabel: '提供方',
      baseUrlLabel: '接口地址',
      identifierLabel: '模型标识',
      apiKeyLabel: 'API 密钥',
    },
    // 通用错误提示
    errors: {
      dbTestFailed: '数据库检测失败',
      dbSaveFailed: '保存数据库配置失败',
      initFailed: '初始化失败',
      restoreSourceRequired: '请上传 .sw-backup.tar.gz / .enc 文件或输入 DATA_DIR/backups/ 下的文件名',
      previewFailed: '预校验失败',
      restoreFailed: '恢复失败',
    },
  },
}
