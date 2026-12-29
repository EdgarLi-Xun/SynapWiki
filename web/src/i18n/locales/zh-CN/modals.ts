/**
 * 简体中文弹窗文案：导入、分享、同步、扫描、修订、回收站、收集箱与模板。
 */
export default {
  // 导入弹窗文案
  import: {
    title: '多源导入',
    // 标签页文案
    tabs: {
      file: '本地文件',
      obsidian: 'Obsidian Vault',
      confluence: 'Confluence',
      url: '网页 URL',
      git: 'Git 仓库',
    },
    fileDropTitle: '拖拽文件到此处，或点击选择',
    fileDropHint: '支持 .md / .txt / .html / .docx / 纯文本 .pdf / .xlsx / .pptx / .srt / .vtt / .zip',
    keepOriginal: '保留原始 PDF / Word / Excel 文件以支持在线预览',
    confluenceDropTitle: '拖拽 Confluence 导出包到此处，或点击选择',
    confluenceDropHint: '支持 Space 导出的 .zip（entities.xml / HTML）及单页 .html / .xml。',
    obsidianDropTitle: '拖拽 Obsidian Vault .zip 到此处，或点击选择',
    obsidianDropHint: '保留目录层级、Frontmatter、相对图片与 [[WikiLink]] 映射。',
    urlHint: '仅允许抓取公网 http/https 页面，自动保留代码块语言标注。',
    branchPlaceholder: '分支（默认 main）',
    subpathPlaceholder: '子目录（可选，如 docs/）',
    tokenPlaceholder: '可选私有仓库 Access Token（不落日志）',
    importing: '导入中…',
    submit: '开始导入',
    errSelectFile: '请选择至少一个文件',
    // msgFileImported：含插值或特殊占位，翻译时需保留花括号内容
    msgFileImported: '成功导入 {count} 篇文档并已入队索引',
    errSelectObsidian: '请选择 Obsidian Vault .zip 文件',
    // msgObsidianImported：含插值或特殊占位，翻译时需保留花括号内容
    msgObsidianImported: 'Obsidian Vault 已导入 {count} 篇文档并完成图片重写与双链同步',
    errSelectConfluence: '请选择 Confluence 导出包 (.zip / .html / .xml)',
    // msgConfluenceImported：含插值或特殊占位，翻译时需保留花括号内容
    msgConfluenceImported: 'Confluence 已导入 {count} 篇文档并转换 code 宏',
    msgUrlImported: 'URL 正文抓取导入成功',
    // msgGitImported：含插值或特殊占位，翻译时需保留花括号内容
    msgGitImported: 'Git 仓库已导入 {count} 篇 Markdown 文档',
    errFailed: '导入失败',
  },
  // inbox 分组文案
  inbox: {
    ariaLabel: '闪念收集箱',
    title: '闪念收集箱（Quick Inbox）',
    defaultSyncTitle: '闪念同步',
    // defaultBatchSyncTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultBatchSyncTitle: '闪念汇总 {date}',
    msgSynced: '已同步到团队空间（原闪念仍保留在收集箱）',
    msgOcrDone: '截图 OCR 提取完成，确认后点击「记录」保存',
    errOcrFailed: '截图 OCR 识别失败（请确认已配置 VLM 视觉模型）',
    errLoadFailed: '加载闪念失败',
    errSaveFailed: '保存闪念失败',
    errDeleteFailed: '删除失败',
    msgArchived: '已归档为正式文档草稿',
    errArchiveFailed: '聚类归档失败',
    contentPlaceholder: '极速记录报错碎片、灵感或命令… (Ctrl+Enter 保存)',
    tagsPlaceholder: '标签（空格或逗号分隔，如 redis oom）',
    ocrTitle: '上传报错截图并 OCR 提取文字',
    ocrBusy: '识别中…',
    ocrButton: '传图 OCR',
    record: '记录',
    filterPlaceholder: '按标签筛选…',
    clusterTitlePlaceholder: '归档/同步文档标题（可选）',
    useAI: 'AI 整理',
    // syncSelected：含插值或特殊占位，翻译时需保留花括号内容
    syncSelected: '同步 {count} 条到团队',
    // archiveSelected：含插值或特殊占位，翻译时需保留花括号内容
    archiveSelected: '归档 {count} 条',
    empty: '暂无未归档闪念。',
    syncItemTitle: '同步到团队空间（保留原闪念）',
    syncItemAria: '同步闪念到团队',
    deleteItemAria: '删除闪念',
  },
  // revisions 分组文案
  revisions: {
    title: '版本历史与逐行差异对比',
    notePlaceholder: '快照说明（可选）',
    saveSnapshot: '存快照',
    empty: '暂无快照。',
    diff: '差异对比',
    rollback: '回滚',
    diffEmptyHint: '点击左侧任意版本查看与当前正文的逐行差异。',
    errLoadFailed: '加载版本历史失败',
    errSaveFailed: '保存快照失败',
    errDiffFailed: '读取差异对比失败',
    errRollbackFailed: '回滚失败',
    rollbackTitle: '回滚历史版本',
    // rollbackMessageTarget：含插值或特殊占位，翻译时需保留花括号内容
    rollbackMessageTarget: '确认将当前文档回滚至 v{version}（{title}）？',
    rollbackMessageGeneric: '确认回滚当前文档至该历史版本？',
    rollbackDetail: '当前正文内容将被替换为该历史版本内容。',
    rollbackConfirm: '确认回滚',
  },
  // secretScan 分组文案
  secretScan: {
    defaultTitle: '敏感凭证扫描告警',
    // summary：含插值或特殊占位，翻译时需保留花括号内容
    summary: '本地 Secret Scanning 在 {ms} 内检测到 {count} 处疑似敏感信息（仅展示脱敏预览）。',
    // location：含插值或特殊占位，翻译时需保留花括号内容
    location: '第 {line} 行，第 {column} 列',
    backToEdit: '返回脱敏修改',
    bypass: '确认风险，审计放行',
    // severity 分组文案
    severity: {
      high: '高危',
      medium: '中危',
      low: '提示',
    },
  },
  // share 分组文案
  share: {
    // title：含插值或特殊占位，翻译时需保留花括号内容
    title: '可见性与分享（{target}）',
    targetSpace: '空间',
    targetDocument: '文档',
    // vis 分组文案
    vis: {
      // private 分组文案
      private: {
        title: '仅自己可见',
        desc: '仅创建者可读写与 AI 检索。',
      },
      // internal 分组文案
      internal: {
        title: '团队内可见',
        desc: '空间成员可见并进入权限隔离检索。',
      },
      // link 分组文案
      link: {
        title: '凭链接访问',
        // desc：含插值或特殊占位，翻译时需保留花括号内容
        desc: "持有 /s/{'{'}token{'}'} 链接及密码可访问。",
      },
      // public 分组文案
      public: {
        title: '公开访问',
        desc: '免登录 SSR 展示并输出 /llms.txt 与 RSS。',
      },
    },
    personalIsoTitle: '个人私有空间严格隔离',
    personalIsoDesc: '个人空间内的内容仅本人可见（管理员亦不可越权读取），直接调整为「团队内可见」或「公开访问」不会对他人开放。',
    syncDocToTeam: '同步此文档到团队空间可见',
    noWritableTeamHint: '当前暂无可写入的团队空间，创建或加入团队空间后可同步到团队可见。',
    currentBadge: '当前',
    saveVisibility: '保存可见性',
    publicUrlsTitle: '公开站与 AI 索引地址：',
    openInNewTab: '新标签打开',
    createSectionTitle: '生成临时/加密分享链接：',
    allowAiQa: '允许访客使用匿名 AI 问答（默认关闭；启用后自动应用 IP 限流 10 次/分 与每日 Token 熔断）',
    passwordPlaceholder: '可选访问密码',
    expiryAria: '分享有效期',
    // expiry 分组文案
    expiry: {
      never: '永久有效',
      h24: '24 小时',
      d7: '7 天',
      d30: '30 天',
      custom: '自定义时间',
    },
    createButton: '生成链接',
    customExpiryAria: '自定义过期时间',
    encryptedBadge: '加密',
    expiredBadge: '已过期',
    // expiresUntil：含插值或特殊占位，翻译时需保留花括号内容
    expiresUntil: '{date} 止',
    revokedBadge: '已撤销',
    secretScanTitle: '公开/分享前检测到敏感凭证',
    errLoadLinksFailed: '加载分享链接失败',
    msgVisibilityUpdated: '可见性已更新',
    errUpdateVisibilityFailed: '更新可见性失败',
    errInvalidExpiry: '请选择有效的自定义过期时间',
    errCreateFailed: '生成分享链接失败',
    errRevokeFailed: '撤销失败',
    errCopyFailed: '复制失败，请手动复制链接',
    msgCopied: '已复制到剪贴板',
  },
  // teamSync 分组文案
  teamSync: {
    title: '同步到团队空间',
    description: '个人空间仍保持绝对隔离；同步会在选定团队空间创建或更新可追踪副本，正文中引用的个人图片将自动复制到团队空间。',
    noWritableTeams: '当前没有可写入的团队空间，暂无法同步。请先在「团队与空间管理」创建或加入团队空间。',
    targetSpaceLabel: '目标团队空间',
    // spaceOption：含插值或特殊占位，翻译时需保留花括号内容
    spaceOption: '{name}（{visibility}）',
    visPublic: '公开',
    visInternal: '团队内',
    visRestricted: '受限',
    docTypeLabel: '文档类型',
    // 文档类型名称
    docTypes: {
      tech_doc: '工程手册 Tech Docs',
      faq: '排障 FAQ',
      rfc: '技术方案 RFC / ADR',
      blog: '技术博客 Blog',
    },
    targetTitleLabel: '团队侧标题（留空沿用原标题）',
    targetTitlePlaceholder: '留空沿用原标题',
    publishLabel: '同步后直接发布（公开空间自动触发密钥扫描）',
    useAiLabel: '使用 AI 整理汇总（保留原闪念不归档）',
    autoSyncLabel: '源内容更新时自动同步到此团队目标',
    syncing: '同步中…',
    submit: '新建并同步到团队',
    // linkedTitle：含插值或特殊占位，翻译时需保留花括号内容
    linkedTitle: '已同步的团队目标（{count}）',
    refreshing: '刷新中…',
    noLinks: '暂无已建立的团队同步记录。',
    fallbackSpaceName: '团队空间',
    fallbackTeamName: '团队',
    // lastSynced：含插值或特殊占位，翻译时需保留花括号内容
    lastSynced: '上次同步：{time}',
    autoSyncShort: '自动同步',
    pushUpdate: '推送更新',
    openDoc: '打开',
    unlinkButtonTitle: '解除关联（保留团队副本）',
    unlinkButtonAria: '解除关联',
    secretScanTitle: '同步到团队前检测到敏感凭证',
    // sourceKind 分组文案
    sourceKind: {
      document: '个人文档',
      roadmap: '学习路线图',
      checkin: '学习打卡',
      quiz: '节点自测题',
      inbox: '闪念记录',
      inbox_batch: '批量闪念',
      snippet: '代码片段',
      template: '文档模板',
      qa_conversation: 'AI 问答会话',
      qa_message: 'AI 问答回答',
    },
    // syncState 分组文案
    syncState: {
      synced: '已同步',
      out_of_date: '待更新',
      conflict: '目标有冲突',
      target_deleted: '目标已删除',
    },
    // msgSynced：含插值或特殊占位，翻译时需保留花括号内容
    msgSynced: '已同步至团队空间「{space}」',
    // msgSyncedWithAssets：含插值或特殊占位，翻译时需保留花括号内容
    msgSyncedWithAssets: '已同步至团队空间「{space}」，并复制 {count} 个附件',
    conflictTitle: '检测到团队目标冲突',
    conflictMessage: '团队空间中的目标内容自上次同步后已被独立修改。',
    conflictDetail: '继续覆盖将用当前个人内容替换团队副本，确定覆盖吗？',
    conflictConfirm: '确认覆盖同步',
    errSyncFailed: '同步到团队空间失败',
    errSelectTeamSpace: '请选择可写入的团队空间',
    errToggleAutoSyncFailed: '更新自动同步设置失败',
    unlinkTitle: '解除团队同步关联',
    // unlinkMessage：含插值或特殊占位，翻译时需保留花括号内容
    unlinkMessage: '确认解除与「{space} · {title}」的同步关系？',
    unlinkDetail: '团队空间中已同步的副本与附件将被保留，仅取消后续关联更新。',
    unlinkConfirm: '解除关联',
    msgUnlinked: '已解除同步关联',
    errUnlinkFailed: '解除关联失败',
  },
  // templates 分组文案
  templates: {
    title: '从模板新建文档',
    docTitlePlaceholder: '新文档标题（留空则使用模板名）',
    branchPlaceholder: '分支变量（默认 main）',
    newTemplate: '新建模板',
    newNamePlaceholder: '自定义模板名',
    // 文档类型名称
    docTypes: {
      tech_doc: '技术文档',
      rfc: 'RFC / ADR',
      faq: '排障 FAQ',
      blog: '技术博客',
    },
    // contentPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
    contentPlaceholder: "支持 {'{'}{'{'}date{'}'}{'}'} / {'{'}{'{'}author{'}'}{'}'} / {'{'}{'{'}space{'}'}{'}'} / {'{'}{'{'}branch{'}'}{'}'}",
    saveTemplate: '保存模板',
    deleteAria: '删除模板',
    scopeBuiltIn: '内置',
    scopePersonal: '仅自己',
    scopeCustom: '自定义',
    apply: '套用',
    syncTitle: '同步此模板到团队空间',
    sync: '同步',
    deleteTitle: '删除模板',
    // deleteMessage：含插值或特殊占位，翻译时需保留花括号内容
    deleteMessage: '确认删除模板「{name}」？',
    errLoadFailed: '加载模板失败',
    errApplyFailed: '套用模板失败',
    errCreateFailed: '创建模板失败',
    errDeleteFailed: '删除模板失败（仅创建者可删）',
  },
  // trash 分组文案
  trash: {
    ariaLabel: '文档回收站',
    title: '回收站',
    empty: '回收站为空。',
    // deletedAt：含插值或特殊占位，翻译时需保留花括号内容
    deletedAt: '删除于 {time}',
    purge: '彻底删除',
    purgeTitle: '彻底删除',
    // purgeMessage：含插值或特殊占位，翻译时需保留花括号内容
    purgeMessage: '确认彻底删除「{title}」？',
    purgeDetail: '该操作不可逆，文件夹将连同其回收站子树一并永久删除。',
    purgeConfirm: '彻底删除',
    errLoadFailed: '加载回收站失败',
    errRestoreFailed: '恢复失败',
    errPurgeFailed: '彻底删除失败（需空间管理权限）',
  },
}
