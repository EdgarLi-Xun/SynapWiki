/**
 * 英文独立视图文案：数据库视图、文档需求、命令片段与问答页。
 */
import type viewsZh from '../zh-CN/views'

const views: typeof viewsZh = {
  // 数据库视图文案
  database: {
    title: 'Database View',
    // 视图模式名称
    modes: {
      table: 'Table',
      kanban: 'Kanban',
      templates: 'Templates',
    },
    // 文档类型名称
    docTypes: {
      rfc: 'RFC / ADR',
      tech_doc: 'Tech Doc',
      faq: 'Troubleshooting FAQ',
      blog: 'Tech Blog',
      mindmap: 'Mindmap',
      flowchart: 'Flowchart',
    },
    // 状态名称
    statuses: {
      draft: 'Draft',
      in_review: 'In Review',
      approved: 'Approved',
      published: 'Published',
      deprecated: 'Deprecated',
    },
    // filters 分组文案
    filters: {
      allTypes: 'All types',
      allStatuses: 'All statuses',
      tagPlaceholder: 'Filter by tag (Enter)',
    },
    // batch 分组文案
    batch: {
      // selected：含插值或特殊占位，翻译时需保留花括号内容
      selected: '{count} selected',
      exportMd: 'MD + Assets ZIP',
      exportDocx: 'Word ZIP',
      exportHtml: 'HTML ZIP',
      secretScanTitle: 'Sensitive credentials detected in batch export',
    },
    // table 分组文案
    table: {
      selectAll: 'Select all',
      // selectRow：含插值或特殊占位，翻译时需保留花括号内容
      selectRow: 'Select {title}',
      colTitle: 'Title',
      colType: 'Type',
      colStatus: 'Status',
      colTags: 'Tags',
      colUpdatedAt: 'Updated',
      empty: 'No matching documents',
    },
    // templates 分组文案
    templates: {
      // varsHint：含插值或特殊占位，翻译时需保留花括号内容
      varsHint: 'Supports dynamic variables: {date}, {author}, {space}, {branch}.',
      newBtn: 'New Template',
      namePlaceholder: 'Template name, e.g. Load Test Report',
      scopeSpace: 'Current space only',
      scopeGlobal: 'Only me',
      // contentPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
      contentPlaceholder: '# Title ({date})\n\n- Author: {author}\n- Space: {space}\n- Branch: {branch}',
      saveBtn: 'Save Template',
      badgeBuiltIn: 'Built-in',
      badgePrivate: 'Private',
      applyBtn: 'Use Template →',
      syncBtn: 'Sync to Team',
      syncTitle: 'Sync this template to a team space',
      editTitle: 'Edit custom template',
      deleteTitle: 'Delete custom template',
      empty: 'No templates available.',
      deleteConfirmTitle: 'Delete Template',
      // deleteConfirmMessage：含插值或特殊占位，翻译时需保留花括号内容
      deleteConfirmMessage: 'Delete template "{name}"?',
    },
    // 通用错误提示
    errors: {
      // batchExportFailedStatus：含插值或特殊占位，翻译时需保留花括号内容
      batchExportFailedStatus: 'Batch export failed ({status})',
      batchExportFailed: 'Batch export failed',
      statusUpdateFailed: 'Failed to update status',
      loadFailed: 'Failed to load database view',
      applyTemplateFailed: 'Failed to apply template',
      updateTemplateFailed: 'Failed to update template',
      createTemplateFailed: 'Failed to create template',
      deleteTemplateFailed: 'Failed to delete template (creator only)',
    },
  },
  // docRequests 分组文案
  docRequests: {
    title: 'Doc Requests & Insights',
    // kpi 分组文案
    kpi: {
      totalDocs: 'Total Docs',
      staleDocs: 'Stale / Review Due',
      openRequests: 'Open Requests',
      noAnswer: 'My No-Answer',
      downvotes: 'My Downvotes',
    },
    // digest 分组文案
    digest: {
      // title：含插值或特殊占位，翻译时需保留花括号内容
      title: 'Weekly Digest ({start} ~ {end})',
      pushBtn: 'Push to IM',
      pushing: 'Pushing…',
      // summary：含插值或特殊占位，翻译时需保留花括号内容
      summary: '{newDocs} new · {updated} updated · {stale} stale · {minutes} min logged ({learners} active)',
      pushSuccess: 'Weekly digest pushed to the configured IM webhook.',
      // learnerMinutes：含插值或特殊占位，翻译时需保留花括号内容
      learnerMinutes: '{name} · {minutes}m',
    },
    // tags 分组文案
    tags: {
      topTags: 'Top Tags',
      topTerms: 'Top Missed / Downvoted Terms (click to create FAQ)',
    },
    // form 分组文案
    form: {
      title: 'Submit a Doc Request',
      titlePlaceholder: 'What doc is missing? e.g. k8s OOMKilled runbook',
      descPlaceholder: 'Optional context, error keywords, or related ticket',
      submit: 'Submit',
    },
    empty: 'No doc requests in this space yet.',
    // 状态名称
    statuses: {
      open: 'Open',
      claimed: 'Claimed',
      resolved: 'Resolved',
      closed: 'Closed',
    },
    // 通用操作按钮文案
    actions: {
      // upvote：含插值或特殊占位，翻译时需保留花括号内容
      upvote: 'Upvote {count}',
      claim: 'Claim',
      resolve: 'Mark Resolved',
      createFaq: 'Turn into FAQ',
    },
    // edit 分组文案
    edit: {
      titlePlaceholder: 'Doc request title',
      descPlaceholder: 'Description',
    },
    // deleteConfirm 分组文案
    deleteConfirm: {
      title: 'Delete Doc Request',
      // message：含插值或特殊占位，翻译时需保留花括号内容
      message: 'Delete doc request "{title}"?',
    },
    // faqTemplate：含插值或特殊占位，翻译时需保留花括号内容
    faqTemplate: '# {title}\n\n## Symptoms & Error Keywords\n\n{symptom}\n\n## Root Cause\n\nTBD\n\n## Resolution\n\nTBD\n',
    // 通用错误提示
    errors: {
      loadFailed: 'Failed to load doc requests and insights',
      createFailed: 'Failed to submit doc request',
      actionFailed: 'Action failed',
      editFailed: 'Failed to edit (requester or space admin required)',
      deleteFailed: 'Failed to delete (requester or space admin required)',
      pushDigestFailed: 'Push failed (space admin and BOT_NOTIFY_WEBHOOK_URL required)',
      createFaqFailed: 'Failed to create FAQ',
    },
  },
  // snippets 分组文案
  snippets: {
    title: 'Commands & Snippets',
    newBtn: 'New Snippet',
    // filters 分组文案
    filters: {
      searchPlaceholder: 'Search title or command…',
      categoryPlaceholder: 'Category (docker/k8s/git/sql)',
      languagePlaceholder: 'Language (bash/sql/go)',
      searchBtn: 'Search',
    },
    // form 分组文案
    form: {
      spaceLabel: 'Space',
      titleLabel: 'Title',
      titlePlaceholder: 'e.g. Tail Pod Logs',
      languageLabel: 'Language',
      categoryLabel: 'Category',
      descLabel: 'Description',
      descPlaceholder: 'Optional notes',
      // cmdTemplateLabel：含插值或特殊占位，翻译时需保留花括号内容
      cmdTemplateLabel: 'Command template (supports {token} placeholders)',
      saveBtn: 'Save Snippet',
    },
    empty: 'No matching commands or snippets.',
    // card 分组文案
    card: {
      // useCount：含插值或特殊占位，翻译时需保留花括号内容
      useCount: ' · {count} copies',
      syncBtn: 'Sync to Team',
      syncTitle: 'Sync personal snippet to a team space',
      editTitle: 'Edit snippet',
      previewTitle: 'Live Command Preview',
      copyAllBtn: 'Copy',
    },
    // notice 分组文案
    notice: {
      synced: 'Snippet synced to team space',
      updated: 'Snippet updated',
      // copied：含插值或特殊占位，翻译时需保留花括号内容
      copied: 'Copied "{title}"',
    },
    // deleteConfirm 分组文案
    deleteConfirm: {
      title: 'Delete Snippet',
      // messageNamed：含插值或特殊占位，翻译时需保留花括号内容
      messageNamed: 'Delete snippet "{title}"?',
      message: 'Delete this snippet?',
    },
    // 通用错误提示
    errors: {
      loadFailed: 'Failed to load snippets',
      updateFailed: 'Failed to update snippet',
      createFailed: 'Failed to create snippet',
      deleteFailed: 'Failed to delete snippet',
    },
  },
}

export default views
