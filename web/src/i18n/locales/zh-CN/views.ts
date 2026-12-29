/**
 * 简体中文独立视图文案：数据库视图、文档需求、命令片段与问答页。
 */
export default {
  // 数据库视图文案
  database: {
    title: 'Frontmatter 结构化视图（Database View）',
    // 视图模式名称
    modes: {
      table: '表格',
      kanban: '看板',
      templates: '模板库',
    },
    // 文档类型名称
    docTypes: {
      rfc: 'RFC / ADR',
      tech_doc: '技术文档',
      faq: '排障 FAQ',
      blog: '技术博客',
      mindmap: '思维导图',
      flowchart: '流程图',
    },
    // 状态名称
    statuses: {
      draft: '草稿',
      in_review: '评审中',
      approved: '已批准',
      published: '已发布',
      deprecated: '已废弃',
    },
    // filters 分组文案
    filters: {
      allTypes: '全部类型',
      allStatuses: '全部状态',
      tagPlaceholder: '标签筛选（回车）',
    },
    // batch 分组文案
    batch: {
      // selected：含插值或特殊占位，翻译时需保留花括号内容
      selected: '已选 {count} 篇文档',
      exportMd: 'MD+附件 ZIP',
      exportDocx: 'Word ZIP',
      exportHtml: 'HTML ZIP',
      secretScanTitle: '批量导出检测到敏感凭证',
    },
    // table 分组文案
    table: {
      selectAll: '全选',
      // selectRow：含插值或特殊占位，翻译时需保留花括号内容
      selectRow: '选择 {title}',
      colTitle: '标题',
      colType: '类型',
      colStatus: '状态',
      colTags: '标签',
      colUpdatedAt: '更新时间',
      empty: '暂无匹配文档',
    },
    // templates 分组文案
    templates: {
      // varsHint：含插值或特殊占位，翻译时需保留花括号内容
      varsHint: '支持 {date}、{author}、{space}、{branch} 动态变量。',
      newBtn: '新建模板',
      namePlaceholder: '模板名称，例如：压测报告模板',
      scopeSpace: '仅当前空间',
      scopeGlobal: '仅自己可见',
      // contentPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
      contentPlaceholder: '# 标题（{date}）\n\n- 作者：{author}\n- 空间：{space}\n- 分支：{branch}',
      saveBtn: '保存模板',
      badgeBuiltIn: '内置',
      badgePrivate: '仅自己',
      applyBtn: '套用新建文档 →',
      syncBtn: '同步到团队',
      syncTitle: '同步此模板到团队空间',
      editTitle: '编辑自定义模板',
      deleteTitle: '删除自定义模板',
      empty: '暂无可用模板。',
      deleteConfirmTitle: '删除模板',
      // deleteConfirmMessage：含插值或特殊占位，翻译时需保留花括号内容
      deleteConfirmMessage: '确认删除模板「{name}」？',
    },
    // 通用错误提示
    errors: {
      // batchExportFailedStatus：含插值或特殊占位，翻译时需保留花括号内容
      batchExportFailedStatus: '批量导出失败 ({status})',
      batchExportFailed: '批量导出失败',
      statusUpdateFailed: '状态写回失败',
      loadFailed: '加载数据库视图失败',
      applyTemplateFailed: '套用模板失败',
      updateTemplateFailed: '更新模板失败',
      createTemplateFailed: '创建模板失败',
      deleteTemplateFailed: '删除模板失败（仅创建者可删）',
    },
  },
  // docRequests 分组文案
  docRequests: {
    title: '求补档与知识洞察',
    // kpi 分组文案
    kpi: {
      totalDocs: '文档总数',
      staleDocs: '待复核过期',
      openRequests: '待补档需求',
      noAnswer: '本人无答案',
      downvotes: '本人点踩',
    },
    // digest 分组文案
    digest: {
      // title：含插值或特殊占位，翻译时需保留花括号内容
      title: '每周知识速递（{start} ~ {end}）',
      pushBtn: '推送到 IM',
      pushing: '推送中…',
      // summary：含插值或特殊占位，翻译时需保留花括号内容
      summary: '新增 {newDocs} 篇 · 更新 {updated} 篇 · 待复核 {stale} 篇 · 本周打卡 {minutes} 分钟（{learners} 人活跃）',
      pushSuccess: '已将本周知识速递推送至配置的 IM Webhook',
      // learnerMinutes：含插值或特殊占位，翻译时需保留花括号内容
      learnerMinutes: '{name} · {minutes}m',
    },
    // tags 分组文案
    tags: {
      topTags: '热门标签',
      topTerms: '高频未命中 / 点踩热词（点击一键沉淀 FAQ）',
    },
    // form 分组文案
    form: {
      title: '发起求补档（Doc Request）',
      titlePlaceholder: '想补什么文档？例如：k8s OOMKilled 排查手册',
      descPlaceholder: '可选补充背景、报错关键词或关联工单',
      submit: '发起',
    },
    empty: '当前空间暂无求补档条目。',
    // 状态名称
    statuses: {
      open: '待认领',
      claimed: '已认领',
      resolved: '已解决',
      closed: '已关闭',
    },
    // 通用操作按钮文案
    actions: {
      // upvote：含插值或特殊占位，翻译时需保留花括号内容
      upvote: '催更 {count}',
      claim: '认领',
      resolve: '标记已补齐',
      createFaq: '沉淀为 FAQ',
    },
    // edit 分组文案
    edit: {
      titlePlaceholder: '求补档标题',
      descPlaceholder: '补充说明',
    },
    // deleteConfirm 分组文案
    deleteConfirm: {
      title: '删除求补档',
      // message：含插值或特殊占位，翻译时需保留花括号内容
      message: '确认删除求补档「{title}」？',
    },
    // faqTemplate：含插值或特殊占位，翻译时需保留花括号内容
    faqTemplate: '# {title}\n\n## 现象与报错关键词\n\n{symptom}\n\n## 根因分析\n\n待补充\n\n## 解决方案\n\n待补充\n',
    // 通用错误提示
    errors: {
      loadFailed: '加载求补档与洞察失败',
      createFailed: '提交求补档失败',
      actionFailed: '操作失败',
      editFailed: '编辑失败（需发起人或空间管理权限）',
      deleteFailed: '删除失败（需发起人或空间管理权限）',
      pushDigestFailed: '推送失败（需空间管理权限且配置 BOT_NOTIFY_WEBHOOK_URL）',
      createFaqFailed: '创建 FAQ 失败',
    },
  },
  // snippets 分组文案
  snippets: {
    title: '命令与代码片段库',
    newBtn: '新建片段',
    // filters 分组文案
    filters: {
      searchPlaceholder: '搜索标题或命令…',
      categoryPlaceholder: '分类（docker/k8s/git/sql）',
      languagePlaceholder: '语言（bash/sql/go）',
      searchBtn: '检索',
    },
    // form 分组文案
    form: {
      spaceLabel: '所属空间',
      titleLabel: '标题',
      titlePlaceholder: '例如：查看 Pod 日志',
      languageLabel: '语言',
      categoryLabel: '分类',
      descLabel: '说明',
      descPlaceholder: '可选备注',
      // cmdTemplateLabel：含插值或特殊占位，翻译时需保留花括号内容
      cmdTemplateLabel: '命令模板（支持 {token} 变量占位）',
      saveBtn: '保存片段',
    },
    empty: '暂无匹配的命令或代码片段。',
    // card 分组文案
    card: {
      // useCount：含插值或特殊占位，翻译时需保留花括号内容
      useCount: ' · 复制 {count} 次',
      syncBtn: '同步到团队',
      syncTitle: '将个人片段同步到团队空间',
      editTitle: '编辑片段',
      previewTitle: '实时拼装命令预览',
      copyAllBtn: '一键复制',
    },
    // notice 分组文案
    notice: {
      synced: '已同步片段到团队空间',
      updated: '已更新代码片段',
      // copied：含插值或特殊占位，翻译时需保留花括号内容
      copied: '已复制「{title}」',
    },
    // deleteConfirm 分组文案
    deleteConfirm: {
      title: '删除代码片段',
      // messageNamed：含插值或特殊占位，翻译时需保留花括号内容
      messageNamed: '确认删除代码片段「{title}」？',
      message: '确认删除该代码片段？',
    },
    // 通用错误提示
    errors: {
      loadFailed: '加载代码片段失败',
      updateFailed: '更新片段失败',
      createFailed: '创建片段失败',
      deleteFailed: '删除失败',
    },
  },
}
