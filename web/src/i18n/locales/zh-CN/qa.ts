/**
 * 简体中文 AI 问答文案：会话、深度综合、模型状态、检索检查器与反馈。
 */
export default {
  title: 'AI 知识库问答',
  allSpaceFallback: '全库问答',
  newConversationTitle: '新对话',
  switchSpaceAria: '切换知识空间',
  personalGroup: '个人私有空间',
  teamGroup: '团队共享空间',
  navAria: 'AI 配置与接入',
  // 导航文案
  nav: {
    synthesis: '深度综合',
    synthesisTitle: 'Agentic RAG 多步拆解与跨文档对比综述',
    models: '模型',
    // modelsTitle：含插值或特殊占位，翻译时需保留花括号内容
    modelsTitle: '模型管理 · {status}',
    usage: '用量',
    usageTitle: 'AI 调用指标与用量',
    mcp: 'MCP',
    mcpTitle: 'PAT 与 MCP 接入',
  },
  // 模型配置状态文案
  modelStatus: {
    both: 'Chat + Embedding 已配置',
    needEmbed: '待配置 Embedding',
    needChat: '待配置 Chat',
    unconfigured: '模型待配置',
  },
  // 深度综合文案
  synthesis: {
    title: 'Agentic RAG 深度综合（跨文档对比综述）',
    subtitle: '自动拆解子查询 → 多路权限隔离检索 → 精读全文 → 输出对比表格与引用',
    placeholder: '例如：对比本空间近期的缓存与消息队列选型 ADR，并指出风险与缺失项',
    stop: '停止',
    start: '开始综合',
    starting: '正在启动深度综合…',
    // done：含插值或特殊占位，翻译时需保留花括号内容
    done: '综合完成（参考 {count} 篇文档）',
    failed: '深度综合失败',
    subQueriesLabel: '子查询：',
    citationsLabel: '参考原文：',
    staleTag: '（过期）',
  },
  // 侧栏文案
  sidebar: {
    history: '历史会话',
    collapse: '收起会话栏',
    expand: '展开会话栏',
    newConv: '新建会话',
    empty: '暂无历史会话',
    emptyHint: '发起提问后将自动保存',
    deleteConv: '删除会话',
  },
  // 标签页文案
  tabs: {
    aria: '问答面板视图',
    chat: 'AI 问答',
    inspector: '检索检查器',
    inspectorCompact: '检索透视',
    syncConv: '同步会话到团队',
    syncConvTitle: '将整段问答会话同步到团队空间',
    newChat: '新对话',
    syncConvShortTitle: '同步整段会话到团队空间',
    fullscreenTitle: '独立全页问答',
    collapsePanelTitle: '收起侧栏',
  },
  // inspector 分组文案
  inspector: {
    title: 'RAG 检索透视',
    subtitle: '查看混合检索召回、阈值截断与各候选分块得分明细',
    collapseWide: '收起全宽',
    expandWide: '展开全宽',
    emptyTitle: '等待检索轨迹',
    emptyDesc: '发起一次提问后，此处将展示查询召回模式、阈值截断统计与各候选分块的向量 / 词法 / RRF / Rerank 分数条。',
    backToChat: '返回问答发起提问',
    queryLabel: '查询',
    degraded: '已降级',
    retrievedCount: '召回候选',
    filteredCount: '过滤截断',
    minConfidence: '置信阈值',
    noCandidates: '未命中任何候选分块。',
  },
  // scope 分组文案
  scope: {
    doc: '本篇文档',
    space: '当前空间',
    personal: '个人库',
    all: '全库',
    // currentSpaceTitle：含插值或特殊占位，翻译时需保留花括号内容
    currentSpaceTitle: '当前空间：{name}',
    newConvTitle: '新建会话',
  },
  // empty 分组文案
  empty: {
    title: '基于知识库的可信问答',
    desc: '严格基于有权限的文档作答，引用片段可一键溯源原文，无依据时诚实拒答。',
  },
  // starters 分组文案
  starters: {
    // faq 分组文案
    faq: {
      p1: '总结常见报错码的排查流程',
      p2: '生成一条标准排障 FAQ 模板',
      p3: '列出最近变更可能引发的故障',
    },
    // rfc 分组文案
    rfc: {
      p1: '提炼关键架构方案与权衡',
      p2: '梳理现有 RFC 中的核心风险',
      p3: '生成一份技术方案评审清单',
    },
    // tech_doc 分组文案
    tech_doc: {
      p1: '总结当前空间的核心部署步骤',
      p2: '汇总环境配置与依赖说明',
      p3: '查找接口鉴权相关规范',
    },
    // blog 分组文案
    blog: {
      p1: '汇总可供分享的技术主题',
      p2: '提炼一篇实践复盘文章提纲',
      p3: '检查内容中需要脱敏的敏感点',
    },
    // roadmap 分组文案
    roadmap: {
      p1: '概括当前路线图的关键阶段',
      p2: '推荐优先掌握的核心前置知识',
      p3: '生成本周学习打卡计划',
    },
    // default 分组文案
    default: {
      p1: '总结当前知识库的核心主题',
      p2: '帮我快速检索报错或配置问题',
      p3: '列出值得补档的高频盲区',
      p4: '梳理文档中可能过期的配置或依赖',
    },
  },
  // flags 分组文案
  flags: {
    noAnswer: '未检索到可靠依据',
    generalFallback: '通用技术知识补充',
    kbGrounded: '库内依据',
    hasStale: '含超期文档',
    // redacted：含插值或特殊占位，翻译时需保留花括号内容
    redacted: '云端脱敏 {count} 处',
  },
  // messages 分组文案
  messages: {
    thinking: '思考中…',
    retryWithFallback: '开启通用知识补充并重试',
    requestMissingDoc: '一键发起求补档',
    staleShort: '过期',
    helpful: '有帮助',
    unhelpful: '无帮助',
    saveAsFaq: '另存为 FAQ',
    saveAsFaqShort: '保存为 FAQ',
    saveAsFaqTitle: '另存为 FAQ 草稿',
    syncToTeam: '同步到团队',
    syncToTeamTitle: '同步此回答到团队空间',
    requestDoc: '求补档',
    requestDocShort: '求补档',
    requestDocTitle: '针对此回答发起求补档',
  },
  // composer 分组文案
  composer: {
    allowFallback: '无依据时允许通用知识补充',
    allowFallbackCompact: '允许通用知识补充',
    hintCompact: 'Enter 发送',
    hintFull: 'Enter 发送 · Shift+Enter 换行',
    placeholderCompact: '提问报错码、接口或架构问题…',
    placeholderFull: '输入报错码、接口规范、配置细节或架构问题，支持多轮追问…',
    stopTitle: '停止生成',
    sendTitle: '发送',
    footnote: '回答严格基于有权限的文档生成，点击引用卡片可返回工作台定位原文。',
  },
  // sync 分组文案
  sync: {
    defaultConvTitle: 'AI 问答会话沉淀',
    // defaultMsgTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultMsgTitle: 'AI 问答沉淀 {date}',
    requestFallbackTitle: 'AI 未命中问题补档',
    // requestDesc：含插值或特殊占位，翻译时需保留花括号内容
    requestDesc: '来自 AI 问答无依据拒答：{query}',
  },
  // notice 分组文案
  notice: {
    savedFaq: '已保存为新 FAQ 草稿',
    requestCreated: '已一键发起求补档需求',
    syncedToTeam: '已同步到团队空间',
  },
  // 通用错误提示
  errors: {
    loadConvsFailed: '加载会话失败',
    loadMsgsFailed: '加载消息失败',
    createConvFailed: '创建会话失败',
    deleteConvFailed: '删除会话失败',
    generateFailed: '生成失败',
    requestFailed: '问答请求失败',
    feedbackFailed: '提交反馈失败',
    selectSpaceForNote: '请先进入某个空间后再另存为笔记',
    saveNoteFailed: '另存为笔记失败',
    selectSpaceForRequest: '请先进入某个空间后再发起求补档',
    createRequestFailed: '发起求补档失败',
  },
}
