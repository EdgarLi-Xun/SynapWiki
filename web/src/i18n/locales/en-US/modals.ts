/**
 * 英文弹窗文案：导入、分享、同步、扫描、修订、回收站、收集箱与模板。
 */
import type modalsZh from '../zh-CN/modals'

const modals: typeof modalsZh = {
  // 导入弹窗文案
  import: {
    title: 'Multi-Source Import',
    // 标签页文案
    tabs: {
      file: 'Local Files',
      obsidian: 'Obsidian Vault',
      confluence: 'Confluence',
      url: 'Web URL',
      git: 'Git Repository',
    },
    fileDropTitle: 'Drag files here, or click to select',
    fileDropHint: 'Supports .md / .txt / .html / .docx / text .pdf / .xlsx / .pptx / .srt / .vtt / .zip',
    keepOriginal: 'Keep original PDF / Word / Excel files for online preview',
    confluenceDropTitle: 'Drag a Confluence export package here, or click to select',
    confluenceDropHint: 'Supports Space export .zip (entities.xml / HTML) and single-page .html / .xml.',
    obsidianDropTitle: 'Drag an Obsidian Vault .zip here, or click to select',
    obsidianDropHint: 'Preserves folder hierarchy, frontmatter, relative images, and [[WikiLink]] mappings.',
    urlHint: 'Only public http/https pages are allowed. Code block languages are preserved automatically.',
    branchPlaceholder: 'Branch (default main)',
    subpathPlaceholder: 'Subdirectory (optional, e.g. docs/)',
    tokenPlaceholder: 'Optional private repo Access Token (never logged)',
    importing: 'Importing…',
    submit: 'Start Import',
    errSelectFile: 'Please select at least one file',
    // msgFileImported：含插值或特殊占位，翻译时需保留花括号内容
    msgFileImported: 'Imported {count} document(s) and queued for indexing',
    errSelectObsidian: 'Please select an Obsidian Vault .zip file',
    // msgObsidianImported：含插值或特殊占位，翻译时需保留花括号内容
    msgObsidianImported: 'Imported {count} document(s) from Obsidian Vault with image rewriting and wikilink sync',
    errSelectConfluence: 'Please select a Confluence export package (.zip / .html / .xml)',
    // msgConfluenceImported：含插值或特殊占位，翻译时需保留花括号内容
    msgConfluenceImported: 'Imported {count} document(s) from Confluence and converted code macros',
    msgUrlImported: 'Web page content imported successfully',
    // msgGitImported：含插值或特殊占位，翻译时需保留花括号内容
    msgGitImported: 'Imported {count} Markdown document(s) from the Git repository',
    errFailed: 'Import failed',
  },
  // inbox 分组文案
  inbox: {
    ariaLabel: 'Quick Inbox',
    title: 'Quick Inbox',
    defaultSyncTitle: 'Inbox Sync',
    // defaultBatchSyncTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultBatchSyncTitle: 'Inbox Summary {date}',
    msgSynced: 'Synced to team space (original note kept in Inbox)',
    msgOcrDone: 'Screenshot OCR complete. Review and click "Capture" to save.',
    errOcrFailed: 'Screenshot OCR failed (verify a VLM vision model is configured)',
    errLoadFailed: 'Failed to load inbox items',
    errSaveFailed: 'Failed to save inbox item',
    errDeleteFailed: 'Failed to delete item',
    msgArchived: 'Archived as a document draft',
    errArchiveFailed: 'Failed to cluster and archive',
    contentPlaceholder: 'Quickly capture error snippets, ideas, or commands… (Ctrl+Enter to save)',
    tagsPlaceholder: 'Tags (separated by spaces or commas, e.g. redis oom)',
    ocrTitle: 'Upload an error screenshot to extract text with OCR',
    ocrBusy: 'Scanning…',
    ocrButton: 'OCR Image',
    record: 'Capture',
    filterPlaceholder: 'Filter by tag…',
    clusterTitlePlaceholder: 'Archived/synced document title (optional)',
    useAI: 'AI Organize',
    // syncSelected：含插值或特殊占位，翻译时需保留花括号内容
    syncSelected: 'Sync {count} to Team',
    // archiveSelected：含插值或特殊占位，翻译时需保留花括号内容
    archiveSelected: 'Archive {count}',
    empty: 'No unarchived inbox items.',
    syncItemTitle: 'Sync to team space (keeps original note)',
    syncItemAria: 'Sync note to team',
    deleteItemAria: 'Delete note',
  },
  // revisions 分组文案
  revisions: {
    title: 'Revision History & Line Diff',
    notePlaceholder: 'Snapshot note (optional)',
    saveSnapshot: 'Save Snapshot',
    empty: 'No snapshots yet.',
    diff: 'Diff',
    rollback: 'Rollback',
    diffEmptyHint: 'Select any version on the left to inspect its line-by-line diff against the current content.',
    errLoadFailed: 'Failed to load revision history',
    errSaveFailed: 'Failed to save snapshot',
    errDiffFailed: 'Failed to load diff',
    errRollbackFailed: 'Rollback failed',
    rollbackTitle: 'Rollback Revision',
    // rollbackMessageTarget：含插值或特殊占位，翻译时需保留花括号内容
    rollbackMessageTarget: 'Roll back the current document to v{version} ({title})?',
    rollbackMessageGeneric: 'Roll back the current document to this historical revision?',
    rollbackDetail: 'The current content will be replaced with the content of this revision.',
    rollbackConfirm: 'Confirm Rollback',
  },
  // secretScan 分组文案
  secretScan: {
    defaultTitle: 'Secret Scanning Alert',
    // summary：含插值或特殊占位，翻译时需保留花括号内容
    summary: 'Local Secret Scanning detected {count} suspected secret(s) in {ms} (masked previews only).',
    // location：含插值或特殊占位，翻译时需保留花括号内容
    location: 'Line {line}, Column {column}',
    backToEdit: 'Back to Redact',
    bypass: 'Acknowledge Risk & Audit Bypass',
    // severity 分组文案
    severity: {
      high: 'High',
      medium: 'Medium',
      low: 'Low',
    },
  },
  // share 分组文案
  share: {
    // title：含插值或特殊占位，翻译时需保留花括号内容
    title: 'Visibility & Sharing ({target})',
    targetSpace: 'Space',
    targetDocument: 'Document',
    // vis 分组文案
    vis: {
      // private 分组文案
      private: {
        title: 'Private',
        desc: 'Only the creator can read, edit, and run AI search.',
      },
      // internal 分组文案
      internal: {
        title: 'Internal',
        desc: 'Visible to space members with permission-isolated search.',
      },
      // link 分组文案
      link: {
        title: 'Link Only',
        // desc：含插值或特殊占位，翻译时需保留花括号内容
        desc: "Accessible via /s/{'{'}token{'}'} with an optional password.",
      },
      // public 分组文案
      public: {
        title: 'Public',
        desc: 'Public SSR site with /llms.txt and RSS feeds.',
      },
    },
    personalIsoTitle: 'Strict Personal Space Isolation',
    personalIsoDesc: 'Content in personal spaces is strictly visible only to you (not even admins can read it). Switching to "Internal" or "Public" will not expose it to others.',
    syncDocToTeam: 'Sync this document to a team space',
    noWritableTeamHint: 'No writable team space is available yet. Create or join a team space to share with your team.',
    currentBadge: 'Current',
    saveVisibility: 'Save Visibility',
    publicUrlsTitle: 'Public site & AI index URLs:',
    openInNewTab: 'Open in new tab',
    createSectionTitle: 'Create temporary or password-protected share link:',
    allowAiQa: 'Allow anonymous AI Q&A for visitors (off by default; enforces 10 req/min IP limit and daily token circuit breaker)',
    passwordPlaceholder: 'Optional access password',
    expiryAria: 'Share link expiration',
    // expiry 分组文案
    expiry: {
      never: 'Never expires',
      h24: '24 hours',
      d7: '7 days',
      d30: '30 days',
      custom: 'Custom time',
    },
    createButton: 'Create Link',
    customExpiryAria: 'Custom expiration time',
    encryptedBadge: 'Password',
    expiredBadge: 'Expired',
    // expiresUntil：含插值或特殊占位，翻译时需保留花括号内容
    expiresUntil: 'Until {date}',
    revokedBadge: 'Revoked',
    secretScanTitle: 'Secrets Detected Before Publishing/Sharing',
    errLoadLinksFailed: 'Failed to load share links',
    msgVisibilityUpdated: 'Visibility updated',
    errUpdateVisibilityFailed: 'Failed to update visibility',
    errInvalidExpiry: 'Please select a valid custom expiration time',
    errCreateFailed: 'Failed to create share link',
    errRevokeFailed: 'Failed to revoke link',
    errCopyFailed: 'Copy failed; please copy the link manually',
    msgCopied: 'Copied to clipboard',
  },
  // teamSync 分组文案
  teamSync: {
    title: 'Sync to Team Space',
    description: 'Your personal space stays strictly isolated. Syncing creates or updates a tracked copy in the selected team space and automatically copies referenced personal images.',
    noWritableTeams: 'No writable team space is available. Create or join one under Team & Space Management first.',
    targetSpaceLabel: 'Target Team Space',
    // spaceOption：含插值或特殊占位，翻译时需保留花括号内容
    spaceOption: '{name} ({visibility})',
    visPublic: 'Public',
    visInternal: 'Internal',
    visRestricted: 'Restricted',
    docTypeLabel: 'Document Type',
    // 文档类型名称
    docTypes: {
      tech_doc: 'Tech Docs',
      faq: 'Troubleshooting FAQ',
      rfc: 'RFC / ADR',
      blog: 'Tech Blog',
    },
    targetTitleLabel: 'Team Title (leave blank to reuse original)',
    targetTitlePlaceholder: 'Leave blank to reuse original title',
    publishLabel: 'Publish immediately after sync (runs secret scan for public spaces)',
    useAiLabel: 'Organize with AI (keeps original inbox notes unarchived)',
    autoSyncLabel: 'Auto-sync to this team target when the source changes',
    syncing: 'Syncing…',
    submit: 'Create & Sync to Team',
    // linkedTitle：含插值或特殊占位，翻译时需保留花括号内容
    linkedTitle: 'Synced Team Targets ({count})',
    refreshing: 'Refreshing…',
    noLinks: 'No team sync records yet.',
    fallbackSpaceName: 'Team Space',
    fallbackTeamName: 'Team',
    // lastSynced：含插值或特殊占位，翻译时需保留花括号内容
    lastSynced: 'Last synced: {time}',
    autoSyncShort: 'Auto-sync',
    pushUpdate: 'Push Update',
    openDoc: 'Open',
    unlinkButtonTitle: 'Unlink (keeps team copy)',
    unlinkButtonAria: 'Unlink',
    secretScanTitle: 'Secrets Detected Before Team Sync',
    // sourceKind 分组文案
    sourceKind: {
      document: 'Personal Doc',
      roadmap: 'Roadmap',
      checkin: 'Check-in',
      quiz: 'Node Quiz',
      inbox: 'Inbox Note',
      inbox_batch: 'Inbox Batch',
      snippet: 'Code Snippet',
      template: 'Doc Template',
      qa_conversation: 'AI Q&A Thread',
      qa_message: 'AI Q&A Answer',
    },
    // syncState 分组文案
    syncState: {
      synced: 'Synced',
      out_of_date: 'Out of date',
      conflict: 'Conflict',
      target_deleted: 'Target deleted',
    },
    // msgSynced：含插值或特殊占位，翻译时需保留花括号内容
    msgSynced: 'Synced to team space "{space}"',
    // msgSyncedWithAssets：含插值或特殊占位，翻译时需保留花括号内容
    msgSyncedWithAssets: 'Synced to team space "{space}" and copied {count} attachment(s)',
    conflictTitle: 'Team Target Conflict Detected',
    conflictMessage: 'The team copy has been modified independently since the last sync.',
    conflictDetail: 'Overwriting will replace the team copy with your current personal content. Continue?',
    conflictConfirm: 'Overwrite & Sync',
    errSyncFailed: 'Failed to sync to team space',
    errSelectTeamSpace: 'Please select a writable team space',
    errToggleAutoSyncFailed: 'Failed to update auto-sync setting',
    unlinkTitle: 'Unlink Team Sync',
    // unlinkMessage：含插值或特殊占位，翻译时需保留花括号内容
    unlinkMessage: 'Unlink from "{space} · {title}"?',
    unlinkDetail: 'The synced copy and attachments in the team space will be kept; only future linked updates will stop.',
    unlinkConfirm: 'Unlink',
    msgUnlinked: 'Sync link removed',
    errUnlinkFailed: 'Failed to unlink',
  },
  // templates 分组文案
  templates: {
    title: 'New Document from Template',
    docTitlePlaceholder: 'Document title (defaults to template name)',
    branchPlaceholder: 'Branch variable (default main)',
    newTemplate: 'New Template',
    newNamePlaceholder: 'Custom template name',
    // 文档类型名称
    docTypes: {
      tech_doc: 'Tech Doc',
      rfc: 'RFC / ADR',
      faq: 'Troubleshooting FAQ',
      blog: 'Tech Blog',
    },
    // contentPlaceholder：含插值或特殊占位，翻译时需保留花括号内容
    contentPlaceholder: "Supports {'{'}{'{'}date{'}'}{'}'} / {'{'}{'{'}author{'}'}{'}'} / {'{'}{'{'}space{'}'}{'}'} / {'{'}{'{'}branch{'}'}{'}'}",
    saveTemplate: 'Save Template',
    deleteAria: 'Delete template',
    scopeBuiltIn: 'Built-in',
    scopePersonal: 'Personal',
    scopeCustom: 'Custom',
    apply: 'Apply',
    syncTitle: 'Sync this template to a team space',
    sync: 'Sync',
    deleteTitle: 'Delete Template',
    // deleteMessage：含插值或特殊占位，翻译时需保留花括号内容
    deleteMessage: 'Delete template "{name}"?',
    errLoadFailed: 'Failed to load templates',
    errApplyFailed: 'Failed to apply template',
    errCreateFailed: 'Failed to create template',
    errDeleteFailed: 'Failed to delete template (creator only)',
  },
  // trash 分组文案
  trash: {
    ariaLabel: 'Document Trash',
    title: 'Trash',
    empty: 'Trash is empty.',
    // deletedAt：含插值或特殊占位，翻译时需保留花括号内容
    deletedAt: 'Deleted {time}',
    purge: 'Delete Permanently',
    purgeTitle: 'Delete Permanently',
    // purgeMessage：含插值或特殊占位，翻译时需保留花括号内容
    purgeMessage: 'Permanently delete "{title}"?',
    purgeDetail: 'This cannot be undone. Folders and their trashed subtrees will be deleted permanently.',
    purgeConfirm: 'Delete Permanently',
    errLoadFailed: 'Failed to load trash',
    errRestoreFailed: 'Failed to restore item',
    errPurgeFailed: 'Failed to delete permanently (space admin permission required)',
  },
}

export default modals
