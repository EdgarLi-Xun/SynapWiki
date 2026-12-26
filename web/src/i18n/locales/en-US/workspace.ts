/**
 * 英文工作台文案：保存状态、知识视图、空间、目录树、编辑器与顶部操作。
 */
import type workspaceZh from '../zh-CN/workspace'

const workspace: typeof workspaceZh = {
  // 文档保存状态文案
  saveState: {
    saved: 'Saved',
    saving: 'Saving',
    unsaved: 'Unsaved',
  },
  // 知识视图名称
  views: {
    rfc: 'RFC / ADR',
    rfcShort: 'RFC / ADR',
    tech_doc: 'Tech Docs',
    tech_docShort: 'Tech Docs',
    faq: 'FAQ / Troubleshooting',
    faqShort: 'FAQ',
    blog: 'Tech Blog',
    blogShort: 'Blog',
    roadmap: 'Learning Roadmap',
    roadmapShort: 'Roadmap',
  },
  // 空间相关文案
  space: {
    noneSelected: 'No space selected',
    switchAria: 'Switch knowledge space',
    personalGroup: 'Personal Spaces',
    teamGroup: 'Team Spaces',
    // personalSuffix：含插值或特殊占位，翻译时需保留花括号内容
    personalSuffix: '{name} (Personal)',
    // teamSuffix：含插值或特殊占位，翻译时需保留花括号内容
    teamSuffix: '{name} (Team)',
    manageTitle: 'Manage team spaces & members',
  },
  // modelBadge 分组文案
  modelBadge: {
    both: 'Chat + Embedding ready',
    needEmbed: 'Embedding not configured',
    needChat: 'Chat not configured',
    unconfigured: 'Models not configured',
  },
  // indexStatus 分组文案
  indexStatus: {
    ready: 'Indexed',
    indexing: 'Indexing',
    pending: 'Pending',
    failed: 'Index Failed',
    excluded: 'AI Excluded',
  },
  // topbar 分组文案
  topbar: {
    toggleSidebar: 'Toggle sidebar',
    searchPlaceholder: 'Global & hybrid search',
    quickToolsAria: 'Quick tools',
    inboxTitle: 'Quick Inbox',
    snippetsTitle: 'Snippets & Commands',
    databaseTitle: 'Frontmatter Database & Board',
    requestsTitle: 'Doc Requests & Insights',
    aiCenter: 'AI Hub',
    // aiMenuTitle：含插值或特殊占位，翻译时需保留花括号内容
    aiMenuTitle: 'AI Hub · {status}',
    mobileQa: 'AI Q&A',
    settingsTitle: 'Settings',
    accountAndTheme: 'Account & Theme',
    avatarAlt: 'Avatar',
    moreMenu: 'More',
  },
  // crumb 分组文案
  crumb: {
    workbench: 'Workspace',
    templates: 'Templates',
    revisions: 'History',
    syncToTeam: 'Sync to Team',
    syncToTeamTitle: 'Sync this personal document to a team space',
    share: 'Share',
    publicOrShare: 'Publish / Share',
    outline: 'Outline',
    usersAndInvites: 'Users & Invites',
    publish: 'Publish',
  },
  // 侧栏文案
  sidebar: {
    knowledgeDir: 'Documents',
    closeDir: 'Close sidebar',
    knowledgeViews: 'Views',
    docTree: 'Tree',
    trash: 'Trash',
    newFolder: 'New folder',
    newDoc: 'New document',
    currentViewDocs: 'Docs in view',
    storageUsage: 'Storage usage',
    latestBackup: 'Latest backup',
    backupReady: 'Ready',
    version: 'Version',
  },
  // doc 分组文案
  doc: {
    titlePlaceholder: 'Untitled document',
    inheritSpace: 'Inherit space',
    listSep: ', ',
    // onlineEditing：含插值或特殊占位，翻译时需保留花括号内容
    onlineEditing: 'Editing: {names}',
    retryIndex: 'Retry Index',
    restoreAi: 'Include in AI',
    excludeAi: 'Exclude AI',
    secretScan: 'Secret Scan',
    // reviewCycleDays：含插值或特殊占位，翻译时需保留花括号内容
    reviewCycleDays: 'Review {days}d',
    setReviewCycle: 'Review Cycle',
    createTranslation: 'Translate',
    switchLocaleAria: 'Switch translation locale',
    deprecate: 'Deprecate',
    deprecatedBanner: 'This document is marked as Deprecated. AI citations will show a warning.',
    // staleBanner：含插值或特殊占位，翻译时需保留花括号内容
    staleBanner: 'This document is overdue for review (due {date}). Please verify it.',
    verifyFreshness: 'Mark Verified',
    // frontmatterSummary：含插值或特殊占位，翻译时需保留花括号内容
    frontmatterSummary: 'YAML Frontmatter ({count} fields)',
    // indexHint：含插值或特殊占位，翻译时需保留花括号内容
    indexHint: 'Index notice: {error}',
    tocTitle: 'On this page',
    expandQaTitle: 'Expand AI Q&A',
  },
  // welcome 分组文案
  welcome: {
    title: 'Select or create a document',
    desc: 'Supports block-level Tiptap, split Markdown source, Shiki highlighting & diffs, Mermaid diagrams, and LaTeX math.',
    newDoc: 'New Document',
    // newDocDesc：含插值或特殊占位，翻译时需保留花括号内容
    newDocDesc: 'Start writing in {view}',
    fromTemplate: 'From Template',
    fromTemplateDesc: 'RFC, FAQ, and Runbook templates',
    importMd: 'Import Markdown',
    importMdDesc: 'Migrate local docs & assets',
    hybridSearch: 'Hybrid Search',
    hybridSearchDesc: 'Semantic & lexical lookup',
    hintSearch: 'Search',
    hintSave: 'Save',
    hintSplit: 'Split mode',
    hintWikilink: 'Wiki links',
  },
  // exportMenu 分组文案
  exportMenu: {
    md: 'Markdown (.md)',
    mdBundle: 'Markdown + Assets (.zip)',
    docx: 'Word Document (.docx)',
    html: 'HTML Page (.html)',
    pdf: 'PDF (.pdf / Typst)',
    print: 'Browser Print / Save PDF',
    spaceZip: 'Export Space (.zip)',
  },
  // aiMenu 分组文案
  aiMenu: {
    sectionChat: 'Chat & Retrieval',
    qaTitle: 'AI Knowledge Q&A',
    qaFullscreen: 'AI Knowledge Q&A (Fullscreen)',
    qaDesc: 'Fullscreen chat with source citations',
    inspectorTitle: 'RAG Inspector',
    inspectorDesc: 'Recall, RRF, and rerank scores',
    collapseRightQa: 'Hide AI sidebar',
    expandRightQa: 'Show AI sidebar',
    rightQaDesc: 'Ask alongside the current doc',
    sectionConfig: 'Config & Access',
    modelsTitle: 'Models',
    modelsDesc: 'Chat / Embedding / Rerank / VLM',
    usageTitle: 'AI Usage Metrics',
    usageDesc: 'Tokens, latency & no-answer stats',
    mcpTitle: 'PAT & MCP',
    mcpDesc: 'Access tokens & external AI clients',
  },
  // userMenu 分组文案
  userMenu: {
    themePresets: 'Color Presets',
    themeColor: 'Theme',
    profile: 'Profile & Password',
    teams: 'Teams & Spaces',
    users: 'Users & Invites',
    appearanceSettings: 'Appearance & Settings',
    settings: 'Settings',
    logout: 'Sign Out',
    inbox: 'Quick Inbox',
    snippets: 'Snippets & Commands',
    database: 'Database & Board View',
    requests: 'Doc Requests & Insights',
  },
  // defaults 分组文案
  defaults: {
    newFolder: 'New Folder',
    untitledDoc: 'Untitled Document',
    publishSnapshotNote: 'Publish snapshot',
  },
  // dialogs 分组文案
  dialogs: {
    createTranslationTitle: 'Create Translation Copy',
    createTranslationLabel: 'Target locale code',
    createTranslationPlaceholder: 'e.g. en-US, ja-JP, zh-CN',
    createTranslationConfirm: 'Create Copy',
    createTranslationRequired: 'Please enter a locale code',
    renameFolderTitle: 'Rename Folder',
    renameDocTitle: 'Rename Document',
    renameLabel: 'New name',
    renamePlaceholder: 'Enter a name',
    renameRequired: 'Name is required',
    deleteFolderTitle: 'Delete Folder',
    deleteDocTitle: 'Delete Document',
    // deleteFolderMsg：含插值或特殊占位，翻译时需保留花括号内容
    deleteFolderMsg: 'Delete folder "{title}" and all its children?',
    // deleteDocMsg：含插值或特殊占位，翻译时需保留花括号内容
    deleteDocMsg: 'Delete document "{title}" and all its children?',
    deleteNodeFallbackMsg: 'Delete this item and all its children?',
    deleteFolderDetail: 'All child documents and folders inside will be removed.',
    deleteDocDetail: 'This item will be removed from the document tree.',
    reviewCycleTitle: 'Set Review Cycle',
    // reviewCycleMsg：含插值或特殊占位，翻译时需保留花括号内容
    reviewCycleMsg: 'Configure a periodic review reminder for "{title}".',
    reviewCycleLabel: 'Review cycle (days)',
    reviewCycleHint: 'Enter 0 to disable review reminders.',
    reviewCycleRequired: 'Please enter the number of days',
    reviewCycleInvalid: 'Please enter an integer greater than or equal to 0',
    deprecateTitle: 'Mark as Deprecated',
    // deprecateMsg：含插值或特殊占位，翻译时需保留花括号内容
    deprecateMsg: 'Mark "{title}" as Deprecated?',
    deprecateDetail: 'A deprecation warning will appear when reading or citing this doc.',
    deprecateConfirm: 'Mark Deprecated',
  },
  // scan 分组文案
  scan: {
    exportTitle: 'Secrets Detected Before Export',
    publishTitle: 'Secrets Detected Before Publish',
    resultFoundTitle: 'Secret Scan Results',
    resultCleanTitle: 'Scan Passed (No Secrets Found)',
  },
  // 通用错误提示
  errors: {
    // exportStatus：含插值或特殊占位，翻译时需保留花括号内容
    exportStatus: 'Export failed ({status})',
    exportFailed: 'Export failed',
    loadTreeFailed: 'Failed to load document tree',
    // wikilinkNotFound：含插值或特殊占位，翻译时需保留花括号内容
    wikilinkNotFound: 'Wiki link target "{target}" not found',
    loadDocFailed: 'Failed to load document',
    createTranslationFailed: 'Failed to create translation copy',
    createFailed: 'Failed to create item',
    renameFailed: 'Failed to rename item',
    deleteFailed: 'Failed to delete item',
    moveFailed: 'Failed to move item',
    saveConflict: 'Save conflict: this document was updated by someone else. Refresh and merge your changes.',
    saveDraftFailed: 'Failed to save draft',
    publishFailed: 'Failed to publish document',
    secretScanFailed: 'Secret scan failed',
    verifyFailed: 'Failed to verify document',
    updateReviewCycleFailed: 'Failed to update review cycle',
    deprecateFailed: 'Failed to mark document as deprecated',
    reindexFailed: 'Failed to retry indexing',
    updateAiPolicyFailed: 'Failed to update AI indexing policy',
    uploadImageFailed: 'Failed to upload image',
    syncThemeFailed: 'Failed to sync theme preference',
    logoutFailed: 'Failed to sign out',
    syncPresetFailed: 'Failed to sync preset theme',
  },
  // tree 分组文案
  tree: {
    empty: 'No documents in this view',
    newDoc: 'New Doc',
    folder: 'Folder',
    newChildDoc: 'New child doc',
    newChildFolder: 'New child folder',
    rename: 'Rename',
    moreActions: 'More actions',
  },
  // palette 分组文案
  palette: {
    ariaLabel: 'Global hybrid search',
    placeholder: 'Search docs, error codes (e.g. ERR_CONN_RESET), functions, or questions…',
    closeTitle: 'Close (Esc)',
    modeHybrid: 'Hybrid',
    modeLexical: 'Exact',
    onlyCurrentSpace: 'Current space',
    allTypes: 'All types',
    typeRfc: 'RFC / ADR',
    typeTechDoc: 'Tech Doc',
    typeFaq: 'FAQ',
    typeBlog: 'Tech Blog',
    aiOverview: 'AI Overview',
    aiOverviewBusy: 'Generating…',
    aiOverviewTitle: 'AI Search Overview',
    aiOverviewLoading: 'Summarizing matching snippets…',
    // aiOverviewPrompt：含插值或特殊占位，翻译时需保留花括号内容
    aiOverviewPrompt: 'User query: {query}\n\nMatched snippets:\n{context}',
    aiOverviewFailed: 'Failed to generate AI overview',
    searchFailed: 'Search failed',
    emptyHint: 'Type keywords, error codes, or a question. Use arrow keys to navigate and Enter to open.',
    noResults: 'No matching results found.',
    // askAi：含插值或特殊占位，翻译时需保留花括号内容
    askAi: 'Ask AI: "{query}"',
    // requestDoc：含插值或特殊占位，翻译时需保留花括号内容
    requestDoc: 'Request doc: "{query}"',
    // requestDesc：含插值或特殊占位，翻译时需保留花括号内容
    requestDesc: 'Requested from Cmd+K with no search results: {query}',
    // requestCreated：含插值或特殊占位，翻译时需保留花括号内容
    requestCreated: 'Doc request "{query}" created. Track or bump it on the Doc Requests page.',
    requestFailed: 'Failed to create doc request',
    staleBadge: 'May be stale',
    snippetsHeading: 'Commands / Snippets (click to copy)',
    footerHint: '↑↓ Navigate · Enter Open · Esc Close',
    askSummarize: 'Summarize with AI',
  },
  // editor 分组文案
  editor: {
    modeVisual: 'Tiptap Blocks',
    modeSplit: 'Split View',
    modeSource: 'Markdown Source',
    vimTitle: 'Toggle lightweight Vim keymap (hjkl / i / a / o / dd / gg / G / u / :w)',
    vimToggle: 'Vim Mode',
    collapseProps: 'Hide Props',
    yamlProps: 'YAML Props',
    polish: 'AI Polish',
    polishTitle: 'Select text to polish',
    explainCode: 'Explain Code',
    explainCodeTitle: 'Select code or error log to explain',
    summarize: 'Summarize',
    summarizeTitle: 'Select text to summarize',
    moreAi: 'More AI ▾',
    moreAiTitle: 'More AI writing & learning actions',
    ocrBtn: 'Image OCR',
    ocrBusy: 'OCR…',
    ocrTitle: 'Upload a screenshot and extract text via VLM',
    shortcutHint: 'Ctrl/Cmd+S Save · Ctrl/Cmd+Shift+M Mode',
    aiResultTitle: 'AI Assistant Output',
    aiStreamingSuffix: ' (generating…)',
    replaceSelection: 'Replace',
    insertBelow: 'Insert Below',
    fmTitle: 'Title',
    fmStatus: 'Status',
    fmOwner: 'Owner',
    fmTags: 'Tags',
    fmTechStack: 'Tech Stack',
    selectFirstError: 'Select text or code in the editor first.',
    aiFailed: 'AI assist failed',
    aiRequestFailed: 'AI assist request failed',
    ocrIndexedNote: ' (indexed for semantic search)',
    ocrDoneNote: ' (completed)',
    ocrBlockTitle: 'Screenshot OCR Extract',
    ocrFailed: 'Image upload or VLM OCR failed',
    detailsSummary: 'Details',
    // extraActions 分组文案
    extraActions: {
      to_faq: 'Convert to FAQ',
      to_runbook: 'Convert to Runbook',
      translate_en: 'Translate to English',
      translate_zh: 'Translate to Chinese',
      gen_code: 'Generate Sample Code',
      to_blog: 'Sanitize to Blog Post',
      gen_roadmap: 'Generate Roadmap',
      quiz: 'Create Tech Quiz',
      review_report: 'Generate Postmortem',
    },
    // slash 分组文案
    slash: {
      h1: 'Heading 1',
      bullet: 'Bullet list',
      task: 'Task list',
      table: 'Table',
      note: 'Callout Note',
      tip: 'Callout Tip',
      warning: 'Callout Warning',
      danger: 'Callout Danger',
      details: 'Collapsible details',
      code: 'Code block',
    },
  },
  // preview 分组文案
  preview: {
    openapiOverview: 'API Endpoints',
    whiteboardAria: 'Embedded whiteboard sketch',
    // wikilinkTitle：含插值或特殊占位，翻译时需保留花括号内容
    wikilinkTitle: 'Jump to: {target}',
  },
  // collab 分组文案
  collab: {
    backlinksTitle: 'Backlinks ([[WikiLink]])',
    refreshLinks: 'Refresh Links',
    // noBacklinks：含插值或特殊占位，翻译时需保留花括号内容
    noBacklinks: 'No other documents link here via {syntax} yet.',
    // commentsTitle：含插值或特殊占位，翻译时需保留花括号内容
    commentsTitle: "Review Comments (supports {'@'}username)",
    resolved: 'Resolved',
    reopen: 'Reopen',
    resolve: 'Resolve',
    quotePlaceholder: 'Optional: quoted snippet',
    // bodyPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
    bodyPlaceholder: "Add a review comment, use {'@'}username to mention…",
    send: 'Send',
    deleteConfirmTitle: 'Delete Comment',
    deleteConfirmMessage: 'Delete this review comment?',
    loadFailed: 'Failed to load backlinks and comments',
    syncLinksFailed: 'Failed to sync wiki links',
    postCommentFailed: 'Failed to post comment',
    resolveFailed: 'Failed to resolve comment',
    reopenFailed: 'Failed to reopen comment',
    editCommentFailed: 'Failed to edit comment (author only)',
    deleteCommentFailed: 'Failed to delete comment (author or space admin only)',
  },
}

export default workspace
