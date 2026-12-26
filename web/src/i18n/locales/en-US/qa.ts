/**
 * 英文 AI 问答文案：会话、深度综合、模型状态、检索检查器与反馈。
 */
import type qaZh from '../zh-CN/qa'

const qa: typeof qaZh = {
  title: 'AI Knowledge Q&A',
  allSpaceFallback: 'All Knowledge Bases',
  newConversationTitle: 'New Chat',
  switchSpaceAria: 'Switch knowledge space',
  personalGroup: 'Personal Spaces',
  teamGroup: 'Team Spaces',
  navAria: 'AI configuration & access',
  // 导航文案
  nav: {
    synthesis: 'Synthesis',
    synthesisTitle: 'Agentic RAG multi-step decomposition & cross-doc synthesis',
    models: 'Models',
    // modelsTitle：含插值或特殊占位，翻译时需保留花括号内容
    modelsTitle: 'Models · {status}',
    usage: 'Usage',
    usageTitle: 'AI metrics & usage',
    mcp: 'MCP',
    mcpTitle: 'PAT & MCP access',
  },
  // 模型配置状态文案
  modelStatus: {
    both: 'Chat + Embedding ready',
    needEmbed: 'Embedding not configured',
    needChat: 'Chat not configured',
    unconfigured: 'Models not configured',
  },
  // 深度综合文案
  synthesis: {
    title: 'Agentic RAG Deep Synthesis (Cross-Doc Review)',
    subtitle: 'Auto-decompose sub-queries → permission-isolated retrieval → deep read → comparison table & citations',
    placeholder: 'e.g. Compare recent cache and message queue ADRs in this space, highlighting risks and gaps',
    stop: 'Stop',
    start: 'Synthesize',
    starting: 'Starting deep synthesis…',
    // done：含插值或特殊占位，翻译时需保留花括号内容
    done: 'Synthesis complete ({count} docs referenced)',
    failed: 'Deep synthesis failed',
    subQueriesLabel: 'Sub-queries:',
    citationsLabel: 'Sources:',
    staleTag: ' (stale)',
  },
  // 侧栏文案
  sidebar: {
    history: 'History',
    collapse: 'Hide history',
    expand: 'Show history',
    newConv: 'New Chat',
    empty: 'No conversations yet',
    emptyHint: 'Conversations save automatically after you ask',
    deleteConv: 'Delete conversation',
  },
  // 标签页文案
  tabs: {
    aria: 'Q&A panel views',
    chat: 'AI Q&A',
    inspector: 'RAG Inspector',
    inspectorCompact: 'Inspector',
    syncConv: 'Sync to Team',
    syncConvTitle: 'Sync this entire conversation to a team space',
    newChat: 'New Chat',
    syncConvShortTitle: 'Sync conversation to a team space',
    fullscreenTitle: 'Open fullscreen Q&A',
    collapsePanelTitle: 'Collapse sidebar',
  },
  // inspector 分组文案
  inspector: {
    title: 'RAG Inspector',
    subtitle: 'Inspect hybrid recall, threshold cutoffs, and candidate chunk scoring breakdown',
    collapseWide: 'Exit full width',
    expandWide: 'Expand width',
    emptyTitle: 'Waiting for retrieval trace',
    emptyDesc: 'After you ask a question, this panel shows the query mode, cutoff counts, and vector / lexical / RRF / rerank score bars for each chunk.',
    backToChat: 'Back to chat',
    queryLabel: 'Query',
    degraded: 'Degraded',
    retrievedCount: 'Retrieved',
    filteredCount: 'Filtered',
    minConfidence: 'Min Confidence',
    noCandidates: 'No candidate chunks matched.',
  },
  // scope 分组文案
  scope: {
    doc: 'This Doc',
    space: 'Space',
    personal: 'Personal',
    all: 'All',
    // currentSpaceTitle：含插值或特殊占位，翻译时需保留花括号内容
    currentSpaceTitle: 'Current space: {name}',
    newConvTitle: 'New chat',
  },
  // empty 分组文案
  empty: {
    title: 'Grounded Knowledge Base Q&A',
    desc: 'Answers strictly from documents you can access, with one-click source citations and honest refusals when ungrounded.',
  },
  // starters 分组文案
  starters: {
    // faq 分组文案
    faq: {
      p1: 'Summarize troubleshooting steps for common error codes',
      p2: 'Draft a standard troubleshooting FAQ template',
      p3: 'List potential issues from recent changes',
    },
    // rfc 分组文案
    rfc: {
      p1: 'Extract key architecture choices and trade-offs',
      p2: 'Summarize major risks in existing RFCs',
      p3: 'Generate a technical design review checklist',
    },
    // tech_doc 分组文案
    tech_doc: {
      p1: 'Summarize core deployment steps for this space',
      p2: 'Compile environment variables and dependencies',
      p3: 'Find API authentication guidelines',
    },
    // blog 分组文案
    blog: {
      p1: 'List technical topics worth sharing',
      p2: 'Outline a practical engineering postmortem',
      p3: 'Check for sensitive details to sanitize',
    },
    // roadmap 分组文案
    roadmap: {
      p1: 'Outline key stages in the current roadmap',
      p2: 'Recommend prerequisite concepts to learn first',
      p3: 'Generate a study checklist for this week',
    },
    // default 分组文案
    default: {
      p1: 'Summarize core topics in this knowledge base',
      p2: 'Help me look up an error code or config issue',
      p3: 'List high-frequency documentation gaps',
      p4: 'Identify configs or dependencies that may be stale',
    },
  },
  // flags 分组文案
  flags: {
    noAnswer: 'No reliable source found',
    generalFallback: 'General knowledge supplement',
    kbGrounded: 'Grounded in KB',
    hasStale: 'Contains stale docs',
    // redacted：含插值或特殊占位，翻译时需保留花括号内容
    redacted: '{count} redacted for cloud',
  },
  // messages 分组文案
  messages: {
    thinking: 'Thinking…',
    retryWithFallback: 'Allow general knowledge & retry',
    requestMissingDoc: 'Request Missing Doc',
    staleShort: 'Stale',
    helpful: 'Helpful',
    unhelpful: 'Not helpful',
    saveAsFaq: 'Save as FAQ',
    saveAsFaqShort: 'Save FAQ',
    saveAsFaqTitle: 'Save as FAQ draft',
    syncToTeam: 'Sync to Team',
    syncToTeamTitle: 'Sync this answer to a team space',
    requestDoc: 'Request Doc',
    requestDocShort: 'Request',
    requestDocTitle: 'Create a doc request from this answer',
  },
  // composer 分组文案
  composer: {
    allowFallback: 'Allow general knowledge when ungrounded',
    allowFallbackCompact: 'Allow general fallback',
    hintCompact: 'Enter to send',
    hintFull: 'Enter to send · Shift+Enter for newline',
    placeholderCompact: 'Ask about error codes, APIs, or architecture…',
    placeholderFull: 'Ask about error codes, API specs, configs, or architecture. Follow-ups supported…',
    stopTitle: 'Stop generating',
    sendTitle: 'Send',
    footnote: 'Answers are grounded strictly in authorized docs. Click any citation card to jump to the source.',
  },
  // sync 分组文案
  sync: {
    defaultConvTitle: 'AI Q&A Conversation Note',
    // defaultMsgTitle：含插值或特殊占位，翻译时需保留花括号内容
    defaultMsgTitle: 'AI Q&A Note {date}',
    requestFallbackTitle: 'Missing Doc from AI Q&A',
    // requestDesc：含插值或特殊占位，翻译时需保留花括号内容
    requestDesc: 'Triggered by an ungrounded AI Q&A refusal: {query}',
  },
  // notice 分组文案
  notice: {
    savedFaq: 'Saved as a new FAQ draft',
    requestCreated: 'Doc request submitted',
    syncedToTeam: 'Synced to team space',
  },
  // 通用错误提示
  errors: {
    loadConvsFailed: 'Failed to load conversations',
    loadMsgsFailed: 'Failed to load messages',
    createConvFailed: 'Failed to create conversation',
    deleteConvFailed: 'Failed to delete conversation',
    generateFailed: 'Generation failed',
    requestFailed: 'Q&A request failed',
    feedbackFailed: 'Failed to submit feedback',
    selectSpaceForNote: 'Enter a space before saving as a note',
    saveNoteFailed: 'Failed to save as note',
    selectSpaceForRequest: 'Enter a space before requesting a doc',
    createRequestFailed: 'Failed to create doc request',
  },
}

export default qa
