/**
 * 英文路线图文案：难度、进度、热力图、打卡、笔记、自测与复习。
 */
import type roadmapZh from '../zh-CN/roadmap'

const roadmap: typeof roadmapZh = {
  // 路线图难度文案
  difficulty: {
    required: 'Required',
    advanced: 'Advanced',
    project: 'Project',
    source_code: 'Source Dive',
  },
  // 路线图进度状态文案
  status: {
    todo: 'To Do',
    learning: 'Learning',
    mastered: 'Mastered',
    review: 'Review',
  },
  // 路线图卡片状态文案
  cardStatus: {
    todo: 'Not Started',
    learning: 'In Progress',
    done: 'Completed',
  },
  // 文档类型名称
  docTypes: {
    blog: { label: 'Tech Blog', short: 'Blog', option: 'Tech Blog' },
    rfc: { label: 'Design RFC / ADR', short: 'RFC', option: 'Design RFC' },
    tech_doc: { label: 'Tech Docs', short: 'Docs', option: 'Tech Docs' },
    faq: { label: 'Troubleshooting FAQ', short: 'FAQ', option: 'FAQ' },
    inbox: 'Spark',
    doc: 'Doc',
  },
  // scope 分组文案
  scope: {
    team: 'Team',
    personal: 'Personal',
    teamShared: 'Team Shared',
    personalRoute: 'Personal',
    private: 'Private',
    shared: 'Shared',
    mine: 'Mine',
    teamVisible: 'Team Visible',
    onlySelf: 'Only Me',
    setPrivate: 'Make Private',
    syncToTeam: 'Sync to Team',
    switchToPrivateTitle: 'Set visible only to yourself',
    switchToTeamTitle: 'Share with team roadmap members',
  },
  // 相对时间文案
  time: {
    justNow: 'Just now',
    // minutesAgo：含插值或特殊占位，翻译时需保留花括号内容
    minutesAgo: '{count}m ago',
    // hoursAgo：含插值或特殊占位，翻译时需保留花括号内容
    hoursAgo: '{count}h ago',
    // daysAgo：含插值或特殊占位，翻译时需保留花括号内容
    daysAgo: '{count}d ago',
    // minutes：含插值或特殊占位，翻译时需保留花括号内容
    minutes: '{count} min',
  },
  // 导入弹窗文案
  import: {
    dialogAria: 'Import roadmap from Markdown',
    title: 'Import Roadmap from Markdown',
    // 标签页文案
    tabs: {
      paste: 'Paste Markdown',
      file: 'Upload .md File',
    },
    titleOverridePlaceholder: 'Optional: override roadmap title (defaults to # heading or filename)',
    rangeModeAria: 'Estimated hours range strategy',
    // rangeModes 分组文案
    rangeModes: {
      mid: 'Use midpoint of range',
      min: 'Use lower bound of range',
      max: 'Use upper bound of range',
    },
    pastePlaceholder:
      '# Roadmap Title\n> Core principles\n\n## Stage 1: Basics (Est. 10–12 hours)\n- [ ] **Sample Node** · Est. 2–3 hours\n  - Summary: Node description\n  - Repo: [repo](https://github.com/org/repo)',
    dropZonePrompt: 'Drop a .md / .markdown / .txt file here, or click to select',
    dropZoneHint: 'Max 2 MB per file, up to 50 stages / 500 nodes.',
    // 路线图难度文案
    difficulty: {
      required: 'Required',
      advanced: 'Advanced / Optional',
      project: 'Project',
      source_code: 'Source Dive',
    },
    // summaryPill：含插值或特殊占位，翻译时需保留花括号内容
    summaryPill: '{stages} stages · {nodes} nodes',
    extraSectionsTip: 'These sections have no task lists and will be skipped to avoid empty stages: ',
    listSeparator: ', ',
    // nodeCount：含插值或特殊占位，翻译时需保留花括号内容
    nodeCount: '{count} items',
    nodeDone: 'Done',
    // linkCount：含插值或特殊占位，翻译时需保留花括号内容
    linkCount: '{count} links',
    unstagedTitle: 'Unstaged Nodes',
    saveSourceDoc: 'Also save the original Markdown as a tech doc (keeps principles, checklists, etc.)',
    // sourceDocTitle：含插值或特殊占位，翻译时需保留花括号内容
    sourceDocTitle: '{title} (Source Checklist)',
    parseBusy: 'Parsing…',
    parsePreview: 'Parse & Preview',
    importBusy: 'Importing…',
    confirmImport: 'Confirm Import',
    // 通用错误提示
    errors: {
      selectFile: 'Please select a .md / .markdown / .txt file first.',
      pasteContent: 'Please paste Markdown roadmap content.',
      parseFailed: 'Failed to parse Markdown.',
      importFailed: 'Failed to import roadmap.',
      // saveSourceFailedWithDetail：含插值或特殊占位，翻译时需保留花括号内容
      saveSourceFailedWithDetail: 'Roadmap imported, but failed to save source document: {message}',
      saveSourceFailed: 'Roadmap imported, but failed to save source document.',
    },
  },
  // 节点自测文案
  quiz: {
    dialogAria: 'Node quiz details',
    title: 'Node Quiz',
    listTitle: 'Quizzes',
    stopTitle: 'Stop current generation',
    stop: 'Stop',
    regenerateTitle: 'Generate and save a new quiz',
    regenerateShortTitle: 'Generate another quiz',
    generateShortTitle: 'Generate quiz for this node',
    regenerate: 'Regenerate',
    generate: 'Generate Quiz',
    restoreTitle: 'Restore to side panel',
    restore: 'Restore',
    expandTitle: 'Expand to view and manage history',
    expandAria: 'Expand quiz',
    expand: 'Expand',
    closeModalAria: 'Close modal',
    // historyTitle：含插值或特殊占位，翻译时需保留花括号内容
    historyTitle: 'History ({count})',
    generating: 'Generating…',
    generatingShort: 'Generating…',
    generatingPill: 'Live',
    unsavedDraft: 'Unsaved Draft',
    draftLabel: 'Draft',
    draftHint: 'Automatically saved to history when done',
    loadingHistory: 'Loading history…',
    emptyHistory: 'No saved quizzes yet.',
    // versionLatest：含插值或特殊占位，翻译时需保留花括号内容
    versionLatest: 'Attempt #{num} · Latest',
    // version：含插值或特殊占位，翻译时需保留花括号内容
    version: 'Attempt #{num}',
    deleteRecordTitle: 'Delete this record',
    deleteCurrentTitle: 'Delete current record',
    teamSharedSuffix: ' · Team Shared',
    aiGeneratingMeta: 'AI is generating a new quiz…',
    aiGeneratingWait: 'AI is generating quiz questions, please wait…',
    aiGeneratingShort: 'AI is generating quiz…',
    syncToTeamTitle: 'Sync this quiz to a team space document',
    syncToTeamShortTitle: 'Sync this quiz to a team space document',
    // syncDefaultTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncDefaultTitle: '{name} · Quiz',
    copyMarkdown: 'Copy Markdown',
    emptyDetail: 'No saved quizzes for this node yet.',
    emptySide: 'No saved quizzes yet. Click "Generate Quiz" to start.',
    generateNow: 'Generate One Now',
    visibilityChangedTeam: 'Quiz is now visible to team roadmap members.',
    visibilityChangedPrivate: 'Quiz is now visible only to you.',
    visibilityError: 'Failed to update quiz visibility.',
    loadHistoryError: 'Failed to load quiz history.',
    generateError: 'Failed to generate quiz. Please try again later.',
    emptyResponseError: 'Model returned no quiz content. Please check model settings or try again later.',
    requestError: 'Quiz request failed. Please check network connection or backend service.',
    deleteError: 'Failed to delete quiz record.',
    confirmGenerateTitle: 'Generate Node Quiz',
    // confirmGenerateMessage：含插值或特殊占位，翻译时需保留花括号内容
    confirmGenerateMessage: 'Generate a new AI quiz for node "{title}"?',
    // confirmGenerateDetailExisting：含插值或特殊占位，翻译时需保留花括号内容
    confirmGenerateDetailExisting: 'There are currently {count} quiz records. The new one will be appended.',
    confirmGenerateDetailNew: 'This will call the configured AI model and automatically save the result to this node.',
    confirmGenerateBtn: 'Start Generating',
    confirmDeleteTitle: 'Delete Quiz Record',
    confirmDeleteMessage: 'Delete this saved quiz record? This cannot be undone.',
  },
  // 路线图笔记文案
  notes: {
    dialogAria: 'Roadmap notes and sync',
    title: 'Learning Notes & Sync',
    subtitle: 'Write Markdown notes for nodes or the whole roadmap and sync them to Blog, RFC, Docs, FAQ, or Spark Inbox.',
    listTitle: 'Notes',
    newNote: 'New Note',
    newFirstNote: 'Create First Note',
    manage: 'Manage',
    closeModalAria: 'Close notes modal',
    searchPlaceholder: 'Search title or tags…',
    searchAria: 'Search notes',
    // scopeAll：含插值或特殊占位，翻译时需保留花括号内容
    scopeAll: 'All ({count})',
    scopeNode: 'This Node',
    scopeGlobal: 'Global',
    currentNodeFallback: 'Current Node',
    // defaultNoteTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultNoteTitle: '{name} · Notes',
    loadingList: 'Loading notes…',
    loadingNodeList: 'Loading notes…',
    emptyFiltered: 'No matching notes',
    emptyList: 'No notes yet. Click "New Note" above to start writing.',
    emptyNodeList: 'No notes for this node yet. Click "Create" above to start.',
    emptyDetail: 'Select a note on the left to edit, or create a new note for this roadmap.',
    deleteNoteTitle: 'Delete note',
    titlePlaceholder: 'Enter note title…',
    dirtyTitle: 'Unsaved changes',
    unsaved: 'Unsaved',
    nodeField: 'Node',
    globalNodeOption: 'Global note (not attached to a node)',
    visibilityField: 'Visibility',
    visibilityPrivate: 'Only me',
    visibilityRoadmapPersonal: 'Roadmap members (personal space: only you)',
    visibilityRoadmapTeam: 'Shared with team roadmap members',
    tagsField: 'Tags',
    tagsPlaceholder: 'Space or comma separated',
    modeSplit: 'Split',
    aiBarLabel: 'AI Format',
    // aiActions 分组文案
    aiActions: {
      polish: 'Polish',
      to_blog: 'To Blog',
      to_runbook: 'To RFC / Docs',
      to_faq: 'To FAQ',
      summarize: 'Summarize',
    },
    aiStop: 'Stop',
    aiGenerating: 'AI is generating…',
    aiPreviewTitle: 'AI Preview',
    aiApply: 'Apply to Note',
    aiAppliedNotice: 'Applied AI suggestion. Review and click "Save".',
    aiEmptyError: 'Please write note content before using AI formatting.',
    aiFailed: 'AI formatting failed.',
    aiRequestFailed: 'AI formatting request failed.',
    contentPlaceholder: 'Write key takeaways, debugging logs, or source reading notes in Markdown…',
    previewEmpty: 'No content yet',
    // syncPanelTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncPanelTitle: 'Sync Targets ({count})',
    collapseForm: 'Collapse Form',
    addSyncBtn: 'Sync to Blog / RFC / Docs / Spark',
    // syncModes 分组文案
    syncModes: {
      createDoc: 'Create & Sync',
      linkDoc: 'Link Existing Doc',
      inbox: 'Spark Inbox',
    },
    targetSpace: 'Target Space',
    personalSpacesGroup: 'Personal Spaces',
    teamSpacesGroup: 'Team Spaces',
    // personalSpaceSuffix：含插值或特殊占位，翻译时需保留花括号内容
    personalSpaceSuffix: '{name} (Personal)',
    // teamSpaceSuffix：含插值或特殊占位，翻译时需保留花括号内容
    teamSpaceSuffix: '{name} (Team)',
    targetFolder: 'Target Folder (optional)',
    rootFolder: 'Root',
    targetTitle: 'Target Title (defaults to note title)',
    publishAndScan: 'Sync and publish directly (runs secret scan first)',
    autoSyncOnSave: 'Auto-sync updates on save',
    selectExistingDoc: 'Select Existing Document',
    selectDocPlaceholder: 'Select a document…',
    linkOnlyOption: 'Link only (keep target unchanged, push manually later)',
    inboxHint: 'Sync this note as a spark to your personal Spark Inbox for quick search or clustering later.',
    autoSyncInbox: 'Auto-update this spark on save',
    syncing: 'Syncing…',
    confirmSync: 'Confirm Sync',
    // docStatus 分组文案
    docStatus: {
      published: 'Published',
      draft: 'Draft',
    },
    // syncState 分组文案
    syncState: {
      synced: 'Synced',
      out_of_date: 'Out of date',
      conflict: 'Conflict',
      target_deleted: 'Target deleted',
    },
    autoSyncLabel: 'Auto-sync',
    pushUpdate: 'Push Update',
    openDoc: 'Open',
    unlinkTitle: 'Unlink sync (keeps target document)',
    unlinkAria: 'Unlink sync',
    syncEmpty: 'Not synced externally yet. Click above to sync this note to Blog, RFC, Docs, FAQ, or Spark Inbox.',
    errorJoiner: '; ',
    // notices 分组文案
    notices: {
      // savedWithPartialSync：含插值或特殊占位，翻译时需保留花括号内容
      savedWithPartialSync: 'Saved ({ok} auto-synced, {fail} pending: {details})',
      // savedWithSync：含插值或特殊占位，翻译时需保留花括号内容
      savedWithSync: 'Saved and auto-synced {count} targets.',
      saved: 'Note saved.',
      syncedInbox: 'Synced to personal Spark Inbox.',
      // linkedDoc：含插值或特殊占位，翻译时需保留花括号内容
      linkedDoc: 'Linked to document "{title}".',
      // overwrittenDoc：含插值或特殊占位，翻译时需保留花括号内容
      overwrittenDoc: 'Overwrote and synced to "{title}".',
      // syncedTarget：含插值或特殊占位，翻译时需保留花括号内容
      syncedTarget: 'Synced to {kind} "{title}".',
      // pushedUpdate：含插值或特殊占位，翻译时需保留花括号内容
      pushedUpdate: 'Pushed update to "{title}".',
      unlinked: 'Sync link removed.',
    },
    // 通用错误提示
    errors: {
      loadFailed: 'Failed to load roadmap notes.',
      loadNodeFailed: 'Failed to load node notes.',
      createFailed: 'Failed to create note.',
      titleRequired: 'Note title cannot be empty.',
      saveFailed: 'Failed to save note.',
      deleteFailed: 'Failed to delete note.',
      syncFailed: 'Sync failed.',
      selectDocRequired: 'Please select a target document to link.',
      toggleAutoSyncFailed: 'Failed to update auto-sync setting.',
      unlinkFailed: 'Failed to remove sync link.',
    },
    // dialogs 分组文案
    dialogs: {
      switchTitle: 'Switch Note',
      switchMessage: 'You have unsaved changes. Discard them and switch?',
      switchConfirm: 'Discard & Switch',
      deleteTitle: 'Delete Roadmap Note',
      // deleteMessage：含插值或特殊占位，翻译时需保留花括号内容
      deleteMessage: 'Delete note "{title}"?',
      deleteDetail: 'Content already synced to Blog, RFC, Docs, FAQ, or Spark Inbox will be kept; only this note and its sync links are removed.',
      conflictTitle: 'Target Conflict Detected',
      conflictMessage: 'The target document or spark has been modified since the last sync.',
      conflictDetail: 'Continuing will overwrite the target content with this note. Proceed?',
      conflictConfirm: 'Overwrite & Sync',
      secretScanTitle: 'Secrets Detected Before Sync / Publish',
      unlinkTitle: 'Remove Sync Link',
      // unlinkMessage：含插值或特殊占位，翻译时需保留花括号内容
      unlinkMessage: 'Unlink from "{title}"?',
      unlinkDetail: 'The target document or spark itself will not be deleted.',
      unlinkConfirm: 'Unlink',
      closeTitle: 'Close Notes Panel',
      closeMessage: 'You have unsaved changes. Discard them and close?',
      closeConfirm: 'Discard & Close',
    },
  },
  // 学习热力图文案
  heatmap: {
    // 热力图时间范围
    ranges: {
      w12: '12w',
      w26: '26w',
      w52: '52w',
    },
    // 星期短标签
    weekdayShort: {
      mon: 'M',
      wed: 'W',
      fri: 'F',
    },
    // 星期全称
    weekdayFull: {
      mon: 'Mon',
      tue: 'Tue',
      wed: 'Wed',
      thu: 'Thu',
      fri: 'Fri',
      sat: 'Sat',
      sun: 'Sun',
    },
    // 热力图强度等级提示
    levels: {
      l0: '0 min',
      l1: '1–29 min',
      l2: '30–59 min',
      l3: '60–119 min',
      l4: '120+ min',
    },
    streakPrefix: 'Streak',
    streakUnit: 'd',
    totalPrefix: 'Total',
    totalUnit: 'min',
    // weekPrefix：含插值或特殊占位，翻译时需保留花括号内容
    weekPrefix: 'This week {minutes} /',
    goalInputAria: 'Weekly learning goal in minutes',
    // goalProgressTitle：含插值或特殊占位，翻译时需保留花括号内容
    goalProgressTitle: '{pct}% of weekly goal completed',
    collapse: 'Hide Heatmap',
    // expand：含插值或特殊占位，翻译时需保留花括号内容
    expand: '{weeks}w Heatmap',
    // summaryActive：含插值或特殊占位，翻译时需保留花括号内容
    summaryActive: 'Active in last {weeks}w:',
    summaryActiveUnit: 'd',
    summaryTotal: 'Total',
    summaryMax: 'Best day',
    rangeAria: 'Heatmap time range',
    // cellAria：含插值或特殊占位，翻译时需保留花括号内容
    cellAria: '{date} {weekday} {minutes} min',
    // hoverCheckins：含插值或特殊占位，翻译时需保留花括号内容
    hoverCheckins: '{count} check-ins',
    hoverNone: 'No check-ins',
    hoverHint: 'Hover or focus a cell to see details',
    legendLess: 'Less',
    legendMore: 'More',
  },
  // 到期复习文案
  dueReview: {
    // title：含插值或特殊占位，翻译时需保留花括号内容
    title: 'Due Reviews Today ({count})',
    subtitle: 'Scheduled by spaced repetition; rating automatically schedules the next review.',
    // meta：含插值或特殊占位，翻译时需保留花括号内容
    meta: '{roadmap} · Stage {stage}',
    again: 'Again',
    hard: 'Hard',
    good: 'Good',
    easy: 'Easy',
    submitError: 'Failed to submit review rating.',
  },
  // 学习打卡文案
  checkin: {
    formTitle: 'Log Check-in',
    closeAria: 'Close check-in form',
    durationLabel: 'Duration (min)',
    artifactLabel: 'Artifact URL (Commit / PR / Demo)',
    reflectionLabel: 'Reflection (Markdown)',
    reflectionPlaceholder: 'Record key takeaways and pitfalls…',
    saveAsNote: 'Save as roadmap note',
    shareToTeam: 'Also visible to team roadmap members',
    alsoSyncAs: 'Also sync as',
    submit: 'Submit Check-in',
    fallbackTitle: 'Study',
    // syncDefaultTitle：含插值或特殊占位，翻译时需保留花括号内容
    syncDefaultTitle: '{title} · Check-in {date}',
    teamTitle: 'Team Check-ins',
    recentTitle: 'Recent Check-ins',
    scopeAria: 'Check-in scope',
    emptyTeam: 'No shared check-ins yet.',
    emptyMine: 'No check-ins yet. Click "Check In" above to start logging.',
    convertToNote: 'Save as Note',
    syncToTeamTitle: 'Sync to a team space document',
    viewDoc: 'View Doc',
    visibilityChangedTeam: 'Check-in is now visible to team roadmap members.',
    visibilityChangedPrivate: 'Check-in is now visible only to you.',
    visibilityError: 'Failed to update check-in visibility.',
    convertError: 'Failed to convert check-in to note.',
    submitError: 'Check-in failed.',
    // noticeSynced：含插值或特殊占位，翻译时需保留花括号内容
    noticeSynced: 'Check-in saved as a roadmap note and synced to {docType}.',
    // noticeSyncFailed：含插值或特殊占位，翻译时需保留花括号内容
    noticeSyncFailed: 'Check-in converted to a roadmap note, but document sync failed: {message}',
    noticeSyncManual: 'Check-in converted to a roadmap note. Open Notes to sync it manually.',
    noticeSavedNote: 'Check-in reflection saved as a roadmap note.',
  },
  // 路线图节点文案
  node: {
    fallbackName: 'Node',
    refLinkDefault: 'Reference',
    externalLinkFallback: 'External Link',
    linkedNoteFallback: 'Linked Note',
    statusAria: 'Learning status',
    noteBtn: 'Notes',
    noteBtnTitle: 'View or create notes for this node (syncable to Blog/RFC/Docs/FAQ/Spark)',
    quizBtn: 'Quiz',
    quizBtnTitle: 'Confirm to generate a new AI quiz for this node',
    checkinBtn: 'Check In',
    editBtn: 'Edit',
    editAria: 'Edit node',
    deleteAria: 'Delete node',
    addToStageTitle: 'Add node to this stage',
    editStageTitle: 'Edit stage',
    deleteStageTitle: 'Delete stage',
    deleteStageDialogTitle: 'Delete Stage',
    // deleteStageDialogMessage：含插值或特殊占位，翻译时需保留花括号内容
    deleteStageDialogMessage: 'Delete stage "{title}"?',
    deleteStageDialogDetail: 'Nodes in this stage will be kept and moved to "Unstaged Nodes".',
    stageEmpty: 'No nodes in this stage yet. Click "+" above to add one.',
    unstagedTitle: 'Unstaged Nodes',
    // stageProgressTitle：含插值或特殊占位，翻译时需保留花括号内容
    stageProgressTitle: '{pct}% complete',
  },
  // 路线图面板文案
  panel: {
    closeNoticeAria: 'Dismiss notice',
    syncedRoadmapNotice: 'Roadmap synced to team space.',
    syncedNotice: 'Synced to team space.',
    overviewTitle: 'Learning Roadmaps',
    overviewSubtitle: 'Plan staged technical paths, log check-ins, and link knowledge base notes.',
    importMd: 'Import Markdown',
    newRoadmap: 'New Roadmap',
    newRoadmapPlaceholder: 'New roadmap title, e.g. Go + pgvector in 8 Weeks',
    createAndOpen: 'Create & Open',
    searchPlaceholder: 'Search roadmap title or description…',
    searchAria: 'Search roadmaps',
    clearSearchAria: 'Clear search',
    filterAria: 'Filter by progress',
    loadingList: 'Loading roadmaps…',
    loadingDetail: 'Loading roadmap details…',
    emptyTitle: 'No learning roadmaps yet',
    emptyDesc: 'Create your first learning path or import a multi-stage checklist from Markdown.',
    emptyCreateBtn: 'Create First Roadmap',
    filteredEmptyTitle: 'No matching roadmaps',
    filteredEmptyDesc: 'Try a different keyword or status filter.',
    resetFilters: 'Reset Filters',
    syncRoadmapTitle: 'Sync this roadmap to a team space',
    syncRoadmapAria: 'Sync roadmap to team',
    syncRoadmapDetailTitle: 'Share this personal roadmap with a team space',
    forkTitle: 'Fork to current space',
    forkAria: 'Fork roadmap',
    forkLabel: 'Fork',
    deleteRoadmapTitle: 'Delete roadmap',
    cardFallbackDesc: 'Open this roadmap to add learning stages, nodes, and check-ins.',
    // cardProgress：含插值或特殊占位，翻译时需保留花括号内容
    cardProgress: '{mastered} / {total} nodes mastered',
    enterLearning: 'Open',
    newCardTitle: 'New Learning Roadmap',
    newCardHint: 'Or click "Import Markdown" above',
    backToAll: 'All Roadmaps',
    viewModeAria: 'Roadmap view mode',
    // 知识视图名称
    views: {
      list: 'List',
      graph: 'Graph',
      timeline: 'Timeline',
    },
    studyCheckin: 'Check In',
    // heroMastered：含插值或特殊占位，翻译时需保留花括号内容
    heroMastered: '{mastered} / {total} mastered',
    collapseStageForm: 'Hide Stage Form',
    addStage: 'Add Stage',
    collapseNodeForm: 'Hide Node Form',
    addNode: 'Add Node',
    editRoadmapBtn: 'Edit Roadmap',
    collapseEditRoadmapForm: 'Hide Edit Form',
    editRoadmapFormTitle: 'Edit Roadmap Info',
    roadmapTitleLabel: 'Roadmap Title',
    roadmapTitlePlaceholder: 'Enter roadmap title',
    roadmapDescLabel: 'Description (Markdown)',
    roadmapDescPlaceholder: 'Core principles, estimated total hours, or study tips…',
    notesBtn: 'Notes',
    // notesBtnCount：含插值或特殊占位，翻译时需保留花括号内容
    notesBtnCount: 'Notes ({count})',
    stageFormTitle: 'Add Learning Stage',
    editStageFormTitle: 'Edit Learning Stage',
    stageTitleLabel: 'Stage Title',
    stageTitlePlaceholder: 'Stage or week name (e.g. Week 1 Foundations)',
    stageDescLabel: 'Stage Description (Markdown)',
    stageDescPlaceholder: 'e.g. Estimated time: 20–25 hours',
    stageHoursLabel: 'Est. Hours (h)',
    nodeFormTitle: 'Add Learning Node',
    editNodeFormTitle: 'Edit Learning Node',
    nodeTitleLabel: 'Node Title',
    nodeTitlePlaceholder: 'e.g. Implement ReAct Agent loop',
    nodeStageLabel: 'Stage',
    nodeStageUnstaged: 'Unstaged',
    nodeDiffLabel: 'Difficulty',
    nodeHoursLabel: 'Est. Hours (h)',
    nodeUrlLabel: 'Reference URL (optional)',
    nodeGoalLabel: 'Learning Goal / Notes (Markdown)',
    nodeGoalPlaceholder: 'Describe learning goals, key takeaways, or time estimates…',
    nodeResourcesLabel: 'External Resources',
    nodeResourceTitlePlaceholder: 'Link label (optional)',
    nodeResourceUrlPlaceholder: 'https://...',
    addResourceLink: 'Add Link',
    removeResourceLinkAria: 'Remove link',
    timelineEmpty: 'No stages yet. Click "Add Stage" above to build the timeline.',
    splitEmptyTitle: 'No stages or nodes yet',
    splitEmptyDesc: 'Click "Add Stage" or "Add Node" above to start structuring your learning path.',
    closeSideAria: 'Close node details',
    teamBoardTitle: 'Team Progress',
    // teamBoardTooltip：含插值或特殊占位，翻译时需保留花括号内容
    teamBoardTooltip: 'Mastered {mastered}/{total} · Learning {learning}',
    // teamBoardLearning：含插值或特殊占位，翻译时需保留花括号内容
    teamBoardLearning: '{count} learning',
    deleteDialogTitle: 'Delete Roadmap',
    // deleteDialogMessage：含插值或特殊占位，翻译时需保留花括号内容
    deleteDialogMessage: 'Delete roadmap "{title}"?',
    deleteDialogMessageFallback: 'Delete this roadmap?',
    deleteDialogDetail: 'All stages and nodes in this roadmap will be removed.',
    // 通用错误提示
    errors: {
      loadList: 'Failed to load roadmaps.',
      loadDetail: 'Failed to load roadmap details.',
      fork: 'Failed to fork roadmap.',
      create: 'Failed to create roadmap.',
      update: 'Failed to update roadmap.',
      delete: 'Failed to delete roadmap.',
      createStage: 'Failed to add stage.',
      updateStage: 'Failed to update stage.',
      deleteStage: 'Failed to delete stage.',
      createNode: 'Failed to add node.',
      updateNode: 'Failed to update node.',
      updateProgress: 'Failed to update progress.',
      deleteNode: 'Failed to delete node.',
    },
  },
}

export default roadmap
