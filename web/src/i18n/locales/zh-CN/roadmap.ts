/**
 * 简体中文路线图文案：难度、进度、热力图、打卡、笔记、自测与复习。
 */
export default {
  // 路线图难度文案
  difficulty: {
    required: '必学',
    advanced: '进阶',
    project: '实战',
    source_code: '源码精读',
  },
  // 路线图进度状态文案
  status: {
    todo: '未开始',
    learning: '学习中',
    mastered: '已掌握',
    review: '需复习',
  },
  // 路线图卡片状态文案
  cardStatus: {
    todo: '未开始',
    learning: '学习中',
    done: '已完成',
  },
  // 文档类型名称
  docTypes: {
    blog: { label: '技术博客 Blog', short: '博客', option: '技术博客' },
    rfc: { label: '技术方案 RFC / ADR', short: '方案', option: '技术方案' },
    tech_doc: { label: '工程手册 Tech Docs', short: '手册', option: '工程手册' },
    faq: { label: '排障 FAQ', short: 'FAQ', option: '排障 FAQ' },
    inbox: '闪念',
    doc: '文档',
  },
  // scope 分组文案
  scope: {
    team: '团队',
    personal: '个人',
    teamShared: '团队共享',
    personalRoute: '个人路线',
    private: '私密',
    shared: '共享',
    mine: '我的',
    teamVisible: '团队可见',
    onlySelf: '仅自己',
    setPrivate: '设为私密',
    syncToTeam: '同步到团队',
    switchToPrivateTitle: '改为仅自己可见',
    switchToTeamTitle: '设为团队路线图成员可见',
  },
  // 相对时间文案
  time: {
    justNow: '刚刚更新',
    // minutesAgo：含插值或特殊占位，翻译时需保留花括号内容
    minutesAgo: '{count} 分钟前',
    // hoursAgo：含插值或特殊占位，翻译时需保留花括号内容
    hoursAgo: '{count} 小时前',
    // daysAgo：含插值或特殊占位，翻译时需保留花括号内容
    daysAgo: '{count} 天前',
    // minutes：含插值或特殊占位，翻译时需保留花括号内容
    minutes: '{count} 分钟',
  },
  // 导入弹窗文案
  import: {
    dialogAria: '从 Markdown 导入路线图',
    title: '从 Markdown 导入路线图',
    // 标签页文案
    tabs: {
      paste: '粘贴 Markdown',
      file: '上传 .md 文件',
    },
    titleOverridePlaceholder: '可选：覆盖路线图标题（留空取 # 标题或文件名）',
    rangeModeAria: '预计学时区间策略',
    // rangeModes 分组文案
    rangeModes: {
      mid: '区间学时取中值',
      min: '区间学时取下限',
      max: '区间学时取上限',
    },
    pastePlaceholder:
      '# 路线图标题\n> 核心原则说明\n\n## 阶段一：入门（预计 10–12 小时）\n- [ ] **示例节点** · 预计耗时：2–3 小时\n  - 简介：节点说明\n  - 仓库：[repo](https://github.com/org/repo)',
    dropZonePrompt: '拖拽 .md / .markdown / .txt 到此处，或点击选择',
    dropZoneHint: '单次上限 2 MB，最多 50 个阶段 / 500 个节点。',
    // 路线图难度文案
    difficulty: {
      required: '必学',
      advanced: '进阶/选修',
      project: '实战',
      source_code: '源码精读',
    },
    // summaryPill：含插值或特殊占位，翻译时需保留花括号内容
    summaryPill: '{stages} 阶段 · {nodes} 节点',
    extraSectionsTip: '以下章节不含任务列表，将跳过以免生成空阶段：',
    listSeparator: '、',
    // nodeCount：含插值或特殊占位，翻译时需保留花括号内容
    nodeCount: '{count} 项',
    nodeDone: '已完成',
    // linkCount：含插值或特殊占位，翻译时需保留花括号内容
    linkCount: '{count} 链接',
    unstagedTitle: '未分阶段节点',
    saveSourceDoc: '同时保存原文为技术文档（保留核心原则、打卡表等完整内容）',
    // sourceDocTitle：含插值或特殊占位，翻译时需保留花括号内容
    sourceDocTitle: '{title}（原文清单）',
    parseBusy: '解析中…',
    parsePreview: '解析预览',
    importBusy: '导入中…',
    confirmImport: '确认导入',
    // 通用错误提示
    errors: {
      selectFile: '请先选择一个 .md / .markdown / .txt 文件',
      pasteContent: '请粘贴 Markdown 学习路线内容',
      parseFailed: '解析失败',
      importFailed: '导入失败',
      // saveSourceFailedWithDetail：含插值或特殊占位，翻译时需保留花括号内容
      saveSourceFailedWithDetail: '路线图已导入，但保存原文文档失败：{message}',
      saveSourceFailed: '路线图已导入，但保存原文文档失败',
    },
  },
  // 节点自测文案
  quiz: {
    dialogAria: '节点自测详情',
    title: '节点自测',
    listTitle: '自测列表',
    stopTitle: '停止当前生成',
    stop: '停止',
    regenerateTitle: '再生成一份新的自测题并保存',
    regenerateShortTitle: '再生成一份新自测题',
    generateShortTitle: '生成本节点自测题',
    regenerate: '再次生成',
    generate: '生成自测',
    restoreTitle: '还原到右侧栏',
    restore: '还原',
    expandTitle: '放大查看与管理历史记录',
    expandAria: '放大自测',
    expand: '放大',
    closeModalAria: '关闭弹窗',
    // historyTitle：含插值或特殊占位，翻译时需保留花括号内容
    historyTitle: '历史记录（{count}）',
    generating: '正在生成…',
    generatingShort: '生成中…',
    generatingPill: '生成中',
    unsavedDraft: '未保存草稿',
    draftLabel: '草稿',
    draftHint: '完成后自动保存到记录列表',
    loadingHistory: '正在加载历史记录…',
    emptyHistory: '暂无历史自测题记录',
    // versionLatest：含插值或特殊占位，翻译时需保留花括号内容
    versionLatest: '第 {num} 次 · 最新',
    // version：含插值或特殊占位，翻译时需保留花括号内容
    version: '第 {num} 次',
    deleteRecordTitle: '删除此条记录',
    deleteCurrentTitle: '删除当前记录',
    teamSharedSuffix: ' · 团队共享',
    aiGeneratingMeta: 'AI 正在生成新的自测题…',
    aiGeneratingWait: 'AI 正在生成自测题，请稍候…',
    aiGeneratingShort: 'AI 正在生成自测题…',
    syncToTeamTitle: '将此自测题同步为团队空间文档',
    syncToTeamShortTitle: '将此自测题同步到团队空间文档',
    // syncDefaultTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncDefaultTitle: '{name} · 自测题',
    copyMarkdown: '复制 Markdown',
    emptyDetail: '当前节点还没有已保存的自测题记录。',
    emptySide: '暂无已保存的自测题记录，点击「生成自测」开始。',
    generateNow: '立即生成一份',
    visibilityChangedTeam: '该自测题已设为团队路线图成员可见',
    visibilityChangedPrivate: '该自测题已改为仅自己可见',
    visibilityError: '更新自测题可见性失败',
    loadHistoryError: '加载自测历史记录失败',
    generateError: '生成自测题失败，请稍后重试',
    emptyResponseError: '模型未返回自测题内容，请检查模型配置或稍后重试',
    requestError: '生成自测题请求失败（请检查网络连接或后端服务）',
    deleteError: '删除自测记录失败',
    confirmGenerateTitle: '生成节点自测题',
    // confirmGenerateMessage：含插值或特殊占位，翻译时需保留花括号内容
    confirmGenerateMessage: '是否为节点「{title}」生成一份新的 AI 自测题？',
    // confirmGenerateDetailExisting：含插值或特殊占位，翻译时需保留花括号内容
    confirmGenerateDetailExisting: '当前已有 {count} 条自测记录，新生成的内容将追加保存。',
    confirmGenerateDetailNew: '生成过程将调用当前配置的 AI 模型，并自动保存到该节点的自测记录中。',
    confirmGenerateBtn: '开始生成',
    confirmDeleteTitle: '删除自测记录',
    confirmDeleteMessage: '确定删除这条已保存的自测题记录吗？删除后无法恢复。',
  },
  // 路线图笔记文案
  notes: {
    dialogAria: '路线图学习笔记与同步',
    title: '学习笔记与同步分发',
    subtitle: '支持为节点或整条路线图沉淀 Markdown 笔记，并同步至博客、方案、手册、FAQ 或闪念收集箱',
    listTitle: '笔记列表',
    newNote: '新建笔记',
    newFirstNote: '新建第一条笔记',
    manage: '管理',
    closeModalAria: '关闭笔记弹窗',
    searchPlaceholder: '搜索笔记标题/标签…',
    searchAria: '搜索笔记',
    // scopeAll：含插值或特殊占位，翻译时需保留花括号内容
    scopeAll: '全部 ({count})',
    scopeNode: '此节点',
    scopeGlobal: '全局',
    currentNodeFallback: '当前节点',
    // defaultNoteTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultNoteTitle: '{name} · 学习笔记',
    loadingList: '正在加载笔记…',
    loadingNodeList: '正在加载笔记列表…',
    emptyFiltered: '无匹配笔记',
    emptyList: '暂无笔记，点击右上角「新建笔记」开始记录。',
    emptyNodeList: '暂无本节点笔记，点击右上角「新建」开始记录。',
    emptyDetail: '选择左侧笔记查看编辑，或为当前路线图新建一条笔记。',
    deleteNoteTitle: '删除笔记',
    titlePlaceholder: '输入笔记标题…',
    dirtyTitle: '有未保存修改',
    unsaved: '未保存',
    nodeField: '挂载节点',
    globalNodeOption: '全局笔记（不绑定节点）',
    visibilityField: '可见性',
    visibilityPrivate: '仅自己可见',
    visibilityRoadmapPersonal: '路线图内可见（当前为个人空间，仅自己）',
    visibilityRoadmapTeam: '团队路线图成员共享',
    tagsField: '标签',
    tagsPlaceholder: '空格或逗号分隔',
    modeSplit: '分屏',
    aiBarLabel: 'AI 整理',
    // aiActions 分组文案
    aiActions: {
      polish: '润色笔记',
      to_blog: '转博客稿',
      to_runbook: '转方案/手册',
      to_faq: '转排障 FAQ',
      summarize: '提炼摘要',
    },
    aiStop: '停止',
    aiGenerating: 'AI 正在生成…',
    aiPreviewTitle: 'AI 整理预览',
    aiApply: '应用到正文',
    aiAppliedNotice: '已应用 AI 整理内容，请检查后点击「保存」',
    aiEmptyError: '请先输入笔记正文后再使用 AI 整理',
    aiFailed: 'AI 整理失败',
    aiRequestFailed: 'AI 整理请求失败',
    contentPlaceholder: '在这里用 Markdown 记录核心知识点、踩坑日志、源码阅读笔记…',
    previewEmpty: '暂无正文内容',
    // syncPanelTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncPanelTitle: '同步分发目标（{count}）',
    collapseForm: '收起表单',
    addSyncBtn: '同步到博客 / 方案 / 手册 / 闪念',
    // syncModes 分组文案
    syncModes: {
      createDoc: '新建并同步',
      linkDoc: '关联已有文档',
      inbox: '闪念收集箱',
    },
    targetSpace: '目标空间',
    personalSpacesGroup: '个人私有空间',
    teamSpacesGroup: '团队共享空间',
    // personalSpaceSuffix：含插值或特殊占位，翻译时需保留花括号内容
    personalSpaceSuffix: '{name}（个人）',
    // teamSpaceSuffix：含插值或特殊占位，翻译时需保留花括号内容
    teamSpaceSuffix: '{name}（团队）',
    targetFolder: '目标文件夹（可选）',
    rootFolder: '根目录',
    targetTitle: '目标文档标题（留空沿用笔记标题）',
    publishAndScan: '同步并直接发布（公开前自动密钥扫描）',
    autoSyncOnSave: '保存笔记时自动同步更新',
    selectExistingDoc: '选择已有文档',
    selectDocPlaceholder: '请选择文档…',
    linkOnlyOption: '仅建立关联（不覆盖原文档，稍后手动推送）',
    inboxHint: '将当前笔记作为一条闪念同步到你的个人闪念收集箱，方便随手检索或后续聚类归档。',
    autoSyncInbox: '保存笔记时自动更新该闪念',
    syncing: '同步中…',
    confirmSync: '确认同步',
    // docStatus 分组文案
    docStatus: {
      published: '已发布',
      draft: '草稿',
    },
    // syncState 分组文案
    syncState: {
      synced: '已同步',
      out_of_date: '待同步',
      conflict: '目标有冲突',
      target_deleted: '目标已删除',
    },
    autoSyncLabel: '自动同步',
    pushUpdate: '推送更新',
    openDoc: '打开',
    unlinkTitle: '解除同步关联（保留目标文档）',
    unlinkAria: '解除同步关联',
    syncEmpty: '暂未同步到外部视图。点击右上角可将此笔记同步到博客、技术方案、工程手册、排障 FAQ 或闪念收集箱。',
    errorJoiner: '；',
    // notices 分组文案
    notices: {
      // savedWithPartialSync：含插值或特殊占位，翻译时需保留花括号内容
      savedWithPartialSync: '已保存（自动同步成功 {ok} 项，{fail} 项待处理：{details}）',
      // savedWithSync：含插值或特殊占位，翻译时需保留花括号内容
      savedWithSync: '已保存，并自动同步 {count} 个目标',
      saved: '笔记已保存',
      syncedInbox: '已同步到个人闪念收集箱',
      // linkedDoc：含插值或特殊占位，翻译时需保留花括号内容
      linkedDoc: '已关联文档「{title}」',
      // overwrittenDoc：含插值或特殊占位，翻译时需保留花括号内容
      overwrittenDoc: '已覆盖同步至「{title}」',
      // syncedTarget：含插值或特殊占位，翻译时需保留花括号内容
      syncedTarget: '已同步至{kind}「{title}」',
      // pushedUpdate：含插值或特殊占位，翻译时需保留花括号内容
      pushedUpdate: '已推送更新至「{title}」',
      unlinked: '已解除同步关联',
    },
    // 通用错误提示
    errors: {
      loadFailed: '加载路线图笔记失败',
      loadNodeFailed: '加载节点笔记失败',
      createFailed: '创建笔记失败',
      titleRequired: '笔记标题不能为空',
      saveFailed: '保存笔记失败',
      deleteFailed: '删除笔记失败',
      syncFailed: '同步失败',
      selectDocRequired: '请先选择要关联的目标文档',
      toggleAutoSyncFailed: '更新自动同步开关失败',
      unlinkFailed: '解除关联失败',
    },
    // dialogs 分组文案
    dialogs: {
      switchTitle: '切换笔记',
      switchMessage: '当前笔记有未保存的修改，是否放弃并切换？',
      switchConfirm: '放弃并切换',
      deleteTitle: '删除路线图笔记',
      // deleteMessage：含插值或特殊占位，翻译时需保留花括号内容
      deleteMessage: '确认删除笔记「{title}」？',
      deleteDetail: '已同步到博客、技术方案、工程手册、FAQ 或闪念的内容将被保留，仅移除本路线图笔记与同步关系。',
      conflictTitle: '检测到目标内容冲突',
      conflictMessage: '目标文档或闪念自上次同步后已被独立修改。',
      conflictDetail: '继续覆盖推送将用当前笔记替换目标正文，确认覆盖吗？',
      conflictConfirm: '确认覆盖同步',
      secretScanTitle: '同步 / 发布前检测到敏感凭证',
      unlinkTitle: '解除同步关联',
      // unlinkMessage：含插值或特殊占位，翻译时需保留花括号内容
      unlinkMessage: '确认解除与「{title}」的同步关系？',
      unlinkDetail: '目标文档或闪念本身将被保留，不会被删除。',
      unlinkConfirm: '解除关联',
      closeTitle: '关闭笔记面板',
      closeMessage: '当前笔记尚有未保存的修改，确定放弃并关闭吗？',
      closeConfirm: '放弃并关闭',
    },
  },
  // 学习热力图文案
  heatmap: {
    // 热力图时间范围
    ranges: {
      w12: '12周',
      w26: '26周',
      w52: '52周',
    },
    // 星期短标签
    weekdayShort: {
      mon: '一',
      wed: '三',
      fri: '五',
    },
    // 星期全称
    weekdayFull: {
      mon: '周一',
      tue: '周二',
      wed: '周三',
      thu: '周四',
      fri: '周五',
      sat: '周六',
      sun: '周日',
    },
    // 热力图强度等级提示
    levels: {
      l0: '0 分钟',
      l1: '1–29 分钟',
      l2: '30–59 分钟',
      l3: '60–119 分钟',
      l4: '120+ 分钟',
    },
    streakPrefix: '连续打卡',
    streakUnit: '天',
    totalPrefix: '累计',
    totalUnit: '分钟',
    // weekPrefix：含插值或特殊占位，翻译时需保留花括号内容
    weekPrefix: '本周 {minutes} /',
    goalInputAria: '周学习目标分钟数',
    // goalProgressTitle：含插值或特殊占位，翻译时需保留花括号内容
    goalProgressTitle: '已完成本周目标的 {pct}%',
    collapse: '收起热力图',
    // expand：含插值或特殊占位，翻译时需保留花括号内容
    expand: '{weeks} 周热力图',
    // summaryActive：含插值或特殊占位，翻译时需保留花括号内容
    summaryActive: '近 {weeks} 周活跃',
    summaryActiveUnit: '天',
    summaryTotal: '累计',
    summaryMax: '单日最高',
    rangeAria: '热力图时间范围',
    // cellAria：含插值或特殊占位，翻译时需保留花括号内容
    cellAria: '{date} {weekday} {minutes} 分钟',
    // hoverCheckins：含插值或特殊占位，翻译时需保留花括号内容
    hoverCheckins: '{count} 次打卡',
    hoverNone: '无打卡记录',
    hoverHint: '悬停或聚焦格子查看当日详情',
    legendLess: '少',
    legendMore: '多',
  },
  // 到期复习文案
  dueReview: {
    // title：含插值或特殊占位，翻译时需保留花括号内容
    title: '今日待复习节点（{count}）',
    subtitle: '基于间隔重复排期，评分后自动安排下次复习时间',
    // meta：含插值或特殊占位，翻译时需保留花括号内容
    meta: '{roadmap} · 阶段 {stage}',
    again: '重来',
    hard: '困难',
    good: '良好',
    easy: '简单',
    submitError: '提交复习评分失败',
  },
  // 学习打卡文案
  checkin: {
    formTitle: '提交学习打卡',
    closeAria: '关闭打卡表单',
    durationLabel: '时长（分钟）',
    artifactLabel: '实战产出链接（Commit / PR / Demo URL）',
    reflectionLabel: '学习心得（Markdown）',
    reflectionPlaceholder: '记录关键收获与踩坑…',
    saveAsNote: '沉淀为路线图笔记',
    shareToTeam: '同时对本团队路线图成员可见',
    alsoSyncAs: '同时同步为',
    submit: '提交打卡',
    fallbackTitle: '学习',
    // syncDefaultTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncDefaultTitle: '{title} · 打卡 {date}',
    teamTitle: '团队打卡动态',
    recentTitle: '近期打卡记录',
    scopeAria: '打卡范围',
    emptyTeam: '暂无成员共享的打卡动态。',
    emptyMine: '暂无打卡记录，点击右上角「学习打卡」开始记录。',
    convertToNote: '转为笔记',
    syncToTeamTitle: '同步到团队空间文档',
    viewDoc: '查看文档',
    visibilityChangedTeam: '该条打卡已设为团队路线图成员可见',
    visibilityChangedPrivate: '该条打卡已改为仅自己可见',
    visibilityError: '更新打卡可见性失败',
    convertError: '转换打卡为笔记失败',
    submitError: '打卡失败',
    // noticeSynced：含插值或特殊占位，翻译时需保留花括号内容
    noticeSynced: '打卡已沉淀为路线图笔记，并同步至{docType}',
    // noticeSyncFailed：含插值或特殊占位，翻译时需保留花括号内容
    noticeSyncFailed: '打卡已转为路线图笔记，但同步文档未完成：{message}',
    noticeSyncManual: '打卡已转为路线图笔记，请进入笔记窗口手动同步文档',
    noticeSavedNote: '打卡心得已沉淀为路线图笔记',
  },
  // 路线图节点文案
  node: {
    fallbackName: '节点',
    refLinkDefault: '参考链接',
    externalLinkFallback: '参考外链',
    linkedNoteFallback: '关联笔记',
    statusAria: '学习状态',
    noteBtn: '笔记',
    noteBtnTitle: '查看或新建本节点学习笔记，支持同步到博客/方案/手册/FAQ/闪念',
    quizBtn: '自测',
    quizBtnTitle: '弹出确认后 AI 新生成一份本节点自测题',
    checkinBtn: '打卡',
    deleteAria: '删除节点',
    addToStageTitle: '在此阶段添加节点',
    stageEmpty: '当前阶段暂无学习节点，点击右上角「+」添加。',
    unstagedTitle: '未分阶段节点',
    // stageProgressTitle：含插值或特殊占位，翻译时需保留花括号内容
    stageProgressTitle: '完成 {pct}%',
  },
  // 路线图面板文案
  panel: {
    closeNoticeAria: '关闭提示',
    syncedRoadmapNotice: '路线图已同步到团队空间',
    syncedNotice: '已同步到团队空间',
    overviewTitle: '学习路线图',
    overviewSubtitle: '规划阶段性技术栈路径，打卡记录进度并关联知识库笔记',
    importMd: '导入 Markdown',
    newRoadmap: '新建路线图',
    newRoadmapPlaceholder: '新路线图标题，例如：Go + pgvector 8周实战',
    createAndOpen: '创建并进入',
    searchPlaceholder: '搜索路线图标题或简介…',
    searchAria: '搜索路线图',
    clearSearchAria: '清空搜索',
    filterAria: '按进度筛选',
    loadingList: '正在加载学习路线图…',
    loadingDetail: '正在加载路线图详情…',
    emptyTitle: '还没有学习路线图',
    emptyDesc: '创建第一条技术栈学习路线，或从 Markdown 清单一键导入多阶段节点。',
    emptyCreateBtn: '新建第一条路线图',
    filteredEmptyTitle: '未找到匹配的路线图',
    filteredEmptyDesc: '换个关键词或切换进度筛选试试。',
    resetFilters: '重置筛选',
    syncRoadmapTitle: '同步此路线图到团队空间',
    syncRoadmapAria: '同步路线图到团队',
    syncRoadmapDetailTitle: '将此个人路线图同步到团队空间可见',
    forkTitle: '复刻到当前空间',
    forkAria: '复刻路线图',
    forkLabel: '复刻',
    deleteRoadmapTitle: '删除路线图',
    cardFallbackDesc: '点击进入路线图，添加学习阶段、节点与打卡记录。',
    // cardProgress：含插值或特殊占位，翻译时需保留花括号内容
    cardProgress: '已掌握 {mastered} / {total} 节点',
    enterLearning: '进入学习',
    newCardTitle: '新建学习路线图',
    newCardHint: '或点击右上角「导入 Markdown」',
    backToAll: '返回全部路线图',
    viewModeAria: '路线图视图模式',
    // 知识视图名称
    views: {
      list: '清单',
      graph: '流程图',
      timeline: '时间轴',
    },
    studyCheckin: '学习打卡',
    // heroMastered：含插值或特殊占位，翻译时需保留花括号内容
    heroMastered: '{mastered} / {total} 已掌握',
    collapseStageForm: '收起阶段表单',
    addStage: '添加阶段',
    collapseNodeForm: '收起节点表单',
    addNode: '添加节点',
    notesBtn: '笔记',
    // notesBtnCount：含插值或特殊占位，翻译时需保留花括号内容
    notesBtnCount: '笔记 ({count})',
    stageFormTitle: '添加学习阶段',
    stageTitlePlaceholder: '阶段或周次名称（如：Week 1 基础底座）',
    nodeFormTitle: '添加学习节点',
    nodeTitleLabel: '学习节点标题',
    nodeTitlePlaceholder: '例如：实现 ReAct Agent 循环',
    nodeStageLabel: '所属阶段',
    nodeStageUnstaged: '未分阶段',
    nodeDiffLabel: '难度分级',
    nodeHoursLabel: '预计学时（h）',
    nodeUrlLabel: '参考链接（可选）',
    timelineEmpty: '暂无阶段，先点击上方「添加阶段」以生成时间轴。',
    splitEmptyTitle: '还没有学习阶段与节点',
    splitEmptyDesc: '点击上方「添加阶段」或「添加节点」，开始拆解学习路径。',
    closeSideAria: '收起节点详情',
    teamBoardTitle: '团队共学进度看板',
    // teamBoardTooltip：含插值或特殊占位，翻译时需保留花括号内容
    teamBoardTooltip: '已掌握 {mastered}/{total} · 学习中 {learning}',
    // teamBoardLearning：含插值或特殊占位，翻译时需保留花括号内容
    teamBoardLearning: '学习中 {count} 个节点',
    deleteDialogTitle: '删除路线图',
    // deleteDialogMessage：含插值或特殊占位，翻译时需保留花括号内容
    deleteDialogMessage: '确认删除路线图「{title}」？',
    deleteDialogMessageFallback: '确认删除此路线图？',
    deleteDialogDetail: '路线图下的阶段与节点记录将一并移除。',
    // 通用错误提示
    errors: {
      loadList: '加载路线图失败',
      loadDetail: '加载路线图详情失败',
      fork: '复刻路线图失败',
      create: '创建路线图失败',
      delete: '删除路线图失败',
      createStage: '添加阶段失败',
      createNode: '添加节点失败',
      updateProgress: '更新进度失败',
      deleteNode: '删除节点失败',
    },
  },
}
