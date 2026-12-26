// Package mcp 实现基于 Streamable HTTP 与 JSON-RPC 2.0 的 SynapWiki MCP 服务端。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// MCP 协议版本与请求体大小限制常量组。
const (
	// protocolVersion 服务端默认返回的 MCP 协议版本号。
	protocolVersion = "2025-03-26"
	// maxRPCBodyBytes 单个 JSON-RPC 请求体允许的最大字节数（1 MiB）。
	maxRPCBodyBytes = 1 << 20
)

// Handler 提供 Streamable HTTP / JSON-RPC 2.0 MCP Server（读+受 scope 控制的写模式）。
type Handler struct {
	// pats 个人访问令牌（PAT）服务，用于鉴权及 scope/空间交集校验。
	pats *pat.Service
	// docs 文档服务，用于读取单篇文档或创建草稿。
	docs *doc.Service
	// retriever 混合/词法检索服务，供搜索与问答工具调用。
	retriever *retriever.Service
	// models 模型配置服务，用于获取服务端默认对话模型。
	models *modelcfg.Service
	// inbox 速记收件箱服务，需通过 SetWriteServices 注入（可为空）。
	inbox *inbox.Service
	// roadmap 学习路线图与打卡服务，需通过 SetWriteServices 注入（可为空）。
	roadmap *roadmap.Service
	// llmCli 大语言模型流式调用客户端。
	llmCli *llm.Client
}

// SetWriteServices 注入受 PAT write/inbox/checkin scope 管控的写工具服务。
func (h *Handler) SetWriteServices(in *inbox.Service, rm *roadmap.Service) {
	// 注入收件箱服务引用。
	h.inbox = in
	// 注入学习路线图与打卡服务引用。
	h.roadmap = rm
}

// NewHandler 创建 MCP 处理器。
func NewHandler(pats *pat.Service, docs *doc.Service, ret *retriever.Service, models *modelcfg.Service) *Handler {
	// 初始化核心依赖并构造带 45 秒超时的 LLM 客户端。
	return &Handler{
		pats:      pats,
		docs:      docs,
		retriever: ret,
		models:    models,
		llmCli:    llm.NewClient(45 * time.Second),
	}
}

// rpcRequest 表示 JSON-RPC 2.0 请求载荷。
type rpcRequest struct {
	// JSONRPC 协议版本字段，固定应为 "2.0"。
	JSONRPC string `json:"jsonrpc"`
	// ID 请求标识，缺失或为 null 时表示通知请求。
	ID json.RawMessage `json:"id,omitempty"`
	// Method 待调用的 MCP 方法名称。
	Method string `json:"method"`
	// Params 方法对应的原始 JSON 参数。
	Params json.RawMessage `json:"params,omitempty"`
}

// rpcResponse 表示 JSON-RPC 2.0 响应载荷。
type rpcResponse struct {
	// JSONRPC 协议版本字段，固定为 "2.0"。
	JSONRPC string `json:"jsonrpc"`
	// ID 与请求对应的标识。
	ID json.RawMessage `json:"id"`
	// Result 成功时的业务返回值（错误时省略）。
	Result any `json:"result,omitempty"`
	// Error 失败时的标准错误对象（成功时省略）。
	Error *rpcError `json:"error,omitempty"`
}

// rpcError 表示 JSON-RPC 2.0 错误对象。
type rpcError struct {
	// Code 错误码（遵循 JSON-RPC 保留码或 -32000 区间自定义码）。
	Code int `json:"code"`
	// Message 可读错误描述信息。
	Message string `json:"message"`
}

// toolDefinition 描述单个对外暴露的 MCP 工具元数据。
type toolDefinition struct {
	// Name 工具唯一名称。
	Name string `json:"name"`
	// Description 工具用途说明。
	Description string `json:"description"`
	// InputSchema 工具入参的 JSON Schema 定义。
	InputSchema map[string]any `json:"inputSchema"`
}

// toolCallParams 表示 tools/call 方法的请求参数。
type toolCallParams struct {
	// Name 目标工具名称。
	Name string `json:"name"`
	// Arguments 传递给目标工具的原始 JSON 参数。
	Arguments json.RawMessage `json:"arguments"`
}

// toolResult 表示 MCP 工具执行的统一返回结构。
type toolResult struct {
	// Content 返回给调用方的内容块列表。
	Content []toolContent `json:"content"`
	// IsError 是否为工具级业务错误（true 时仅代表工具报错，而非 RPC 协议层错误）。
	IsError bool `json:"isError,omitempty"`
}

// toolContent 表示工具返回内容中的单个文本块。
type toolContent struct {
	// Type 内容类型，当前固定使用 "text"。
	Type string `json:"type"`
	// Text 文本正文或序列化后的 JSON 字符串。
	Text string `json:"text"`
}

// ServeHTTP 实现 Streamable HTTP MCP 入口。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 拒绝 GET 请求并提示客户端改用 POST 提交 JSON-RPC。
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST, DELETE")
		writeJSONRPCError(w, http.StatusMethodNotAllowed, nil, -32000, "Use POST for MCP JSON-RPC requests")
		return
	}
	// DELETE 用于无状态会话终止，直接返回 204 No Content。
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// 拦截除 POST/DELETE 外的其他 HTTP 方法。
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, DELETE")
		writeJSONRPCError(w, http.StatusMethodNotAllowed, nil, -32000, "Method not allowed")
		return
	}

	// 从 Authorization 头提取 Bearer PAT 令牌。
	rawToken := bearerToken(r)
	if rawToken == "" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="synapwiki-mcp"`)
		writeJSONRPCError(w, http.StatusUnauthorized, nil, -32001, "Missing PAT bearer token")
		return
	}
	// 校验 PAT 有效性并解析操作主体及授权范围。
	principal, err := h.pats.Resolve(r.Context(), rawToken)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="synapwiki-mcp"`)
		writeJSONRPCError(w, http.StatusUnauthorized, nil, -32001, "Invalid or expired PAT token")
		return
	}
	// 要求令牌至少具备 read 或 mcp 权限范围。
	if !principal.HasScope("read") && !principal.HasScope("mcp") {
		writeJSONRPCError(w, http.StatusForbidden, nil, -32003, "PAT token lacks read or mcp scope")
		return
	}

	// 限制读取字节数至 maxRPCBodyBytes+1，以便检测请求体是否超限。
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBodyBytes+1))
	if err != nil || len(body) > maxRPCBodyBytes {
		writeJSONRPCError(w, http.StatusBadRequest, nil, -32700, "Request body invalid or too large")
		return
	}
	// 反序列化 JSON-RPC 请求体。
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONRPCError(w, http.StatusBadRequest, nil, -32700, "Invalid JSON-RPC payload")
		return
	}
	// 校验 JSON-RPC 版本号为 2.0 且方法名非空。
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeJSONRPCError(w, http.StatusBadRequest, req.ID, -32600, "Invalid JSON-RPC 2.0 request")
		return
	}

	// Notification (no id)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// 通知类消息无需响应体，返回 202 Accepted。
		w.WriteHeader(http.StatusAccepted)
		return
	}

	// 分发请求并回写 UTF-8 JSON-RPC 响应。
	resp := h.dispatch(r.Context(), principal, req)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// dispatch 按 JSON-RPC 方法名路由 MCP 生命周期与工具调用请求。
func (h *Handler) dispatch(ctx context.Context, principal pat.Principal, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		// 解析客户端请求的协议版本。
		var p struct {
			// ProtocolVersion 客户端期望协商的 MCP 协议版本。
			ProtocolVersion string `json:"protocolVersion"`
		}
		// 忽略可选参数解码错误，解析失败时回退到服务端默认版本。
		_ = json.Unmarshal(req.Params, &p)
		ver := protocolVersion
		// 若客户端请求受支持的协议版本则按客户端版本协商。
		if p.ProtocolVersion == "2024-11-05" || p.ProtocolVersion == "2025-03-26" {
			ver = p.ProtocolVersion
		}
		// 返回协商后的协议版本、tools 能力声明及服务端信息。
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ver,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "synapwiki-mcp", "version": version.Current},
			},
		}
	case "ping":
		// 心跳探活请求直接返回空结果对象。
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		// 返回服务端支持的所有 MCP 工具定义。
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolDefinitions()}}
	case "tools/call":
		// 解析工具名称及调用参数。
		var p toolCallParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "Invalid tool call params"}}
		}
		// 分发执行具体工具并封装结果返回。
		res := h.callTool(ctx, principal, p)
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	default:
		// 未识别的方法返回标准 -32601 Method not found 错误。
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "Method not found"}}
	}
}

// toolDefinitions 返回全部对外暴露的 MCP 工具及其入参 Schema 定义。
func toolDefinitions() []toolDefinition {
	// 依次列出检索、读文档、问答、创建文档、速记收件箱与学习打卡工具。
	return []toolDefinition{
		{
			Name:        "kb_search",
			Description: "Permission-aware hybrid/lexical search across accessible SynapWiki spaces.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":     map[string]any{"type": "string", "description": "Search query or error code"},
					"space_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional space UUID filter"},
					"doc_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional rfc|tech_doc|faq|blog"},
					"tags":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"mode":      map[string]any{"type": "string", "enum": []string{"hybrid", "lexical"}},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "kb_read_document",
			Description: "Read a single SynapWiki document in Markdown if permitted by user and PAT allowed_spaces.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"doc_id": map[string]any{"type": "string", "description": "Document UUID"},
				},
				"required": []string{"doc_id"},
			},
		},
		{
			Name:        "kb_ask",
			Description: "Grounded RAG question answering with citations and stale-doc warnings.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question":               map[string]any{"type": "string"},
					"space_ids":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"allow_general_fallback": map[string]any{"type": "boolean"},
				},
				"required": []string{"question"},
			},
		},
		{
			Name:        "kb_create_doc",
			Description: "Create a Markdown document draft (requires PAT write scope and space permission).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"space_id":   map[string]any{"type": "string"},
					"title":      map[string]any{"type": "string"},
					"doc_type":   map[string]any{"type": "string"},
					"content_md": map[string]any{"type": "string"},
				},
				"required": []string{"space_id", "title", "content_md"},
			},
		},
		{
			Name:        "kb_inbox_add",
			Description: "Capture a quick note into the user's Quick Inbox (requires PAT inbox scope).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content_md": map[string]any{"type": "string"},
					"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"content_md"},
			},
		},
		{
			Name:        "kb_checkin",
			Description: "Submit a learning check-in entry (requires PAT checkin scope).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"duration_minutes": map[string]any{"type": "integer"},
					"reflection_md":    map[string]any{"type": "string"},
				},
				"required": []string{"duration_minutes"},
			},
		},
	}
}

// callTool 根据工具名称分发到对应的处理函数。
func (h *Handler) callTool(ctx context.Context, principal pat.Principal, p toolCallParams) toolResult {
	switch p.Name {
	case "kb_search":
		// 调用知识库检索工具。
		return h.toolSearch(ctx, principal, p.Arguments)
	case "kb_read_document":
		// 调用单篇文档读取工具。
		return h.toolReadDocument(ctx, principal, p.Arguments)
	case "kb_ask":
		// 调用基于引用约束的 RAG 问答工具。
		return h.toolAsk(ctx, principal, p.Arguments)
	case "kb_create_doc":
		// 调用创建文档草稿工具。
		return h.toolCreateDoc(ctx, principal, p.Arguments)
	case "kb_inbox_add":
		// 调用速记收件箱新增工具。
		return h.toolInboxAdd(ctx, principal, p.Arguments)
	case "kb_checkin":
		// 调用学习打卡提交工具。
		return h.toolCheckin(ctx, principal, p.Arguments)
	default:
		// 未知工具名返回工具级错误结果。
		return errorResult("Unknown tool: " + p.Name)
	}
}

// toolCreateDoc 处理 kb_create_doc 工具调用，在授权空间下创建 Markdown 文档草稿。
func (h *Handler) toolCreateDoc(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 校验 PAT 是否具备 write scope。
	if !principal.HasScope("write") {
		return errorResult("PAT token lacks write scope")
	}
	// 定义并反序列化工具入参结构。
	var in struct {
		// SpaceID 目标空间 UUID 字符串。
		SpaceID string `json:"space_id"`
		// Title 文档标题。
		Title string `json:"title"`
		// DocType 文档类型标识（可选）。
		DocType string `json:"doc_type"`
		// ContentMd 文档 Markdown 正文。
		ContentMd string `json:"content_md"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	// 解析并校验目标空间 UUID 格式。
	sid, err := uuid.Parse(strings.TrimSpace(in.SpaceID))
	if err != nil {
		return errorResult("Invalid space_id")
	}
	// 校验该空间是否在 PAT 的 allowed_spaces 白名单内。
	if !principal.SpaceAllowed(sid) {
		return errorResult("PAT allowed_spaces forbids writing to this space")
	}
	// 确认文档服务依赖已就绪。
	if h.docs == nil {
		return errorResult("Document service unavailable")
	}
	// 以 PAT 绑定用户的身份和角色创建文档草稿。
	d, err := h.docs.Create(ctx, space.Actor{ID: principal.UserID, GlobalRole: principal.Role}, sid, doc.CreateInput{
		Title: in.Title, DocType: in.DocType, ContentMd: in.ContentMd,
	})
	if err != nil {
		return errorResult("Failed to create document")
	}
	// 返回新创建文档的关键标识信息。
	return jsonResult(map[string]any{"doc_id": d.ID, "title": d.Title, "slug": d.Slug})
}

// toolInboxAdd 处理 kb_inbox_add 工具调用，向当前用户速记收件箱追加一条笔记。
func (h *Handler) toolInboxAdd(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 校验 PAT 是否具备 inbox scope。
	if !principal.HasScope("inbox") {
		return errorResult("PAT token lacks inbox scope")
	}
	// 定义并反序列化收件箱新增参数。
	var in struct {
		// ContentMd 速记 Markdown 正文。
		ContentMd string `json:"content_md"`
		// Tags 关联标签列表（可选）。
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	// 确认收件箱服务已通过 SetWriteServices 注入。
	if h.inbox == nil {
		return errorResult("Inbox service unavailable")
	}
	// 为令牌所属用户创建收件箱条目（来源为空字符串）。
	it, err := h.inbox.Create(ctx, principal.UserID, in.ContentMd, in.Tags, "")
	if err != nil {
		return errorResult("Failed to create inbox item")
	}
	// 返回新建条目 ID 与最终标签列表。
	return jsonResult(map[string]any{"id": it.ID, "tags": it.Tags})
}

// toolCheckin 处理 kb_checkin 工具调用，记录一次来源为 mcp 的学习打卡。
func (h *Handler) toolCheckin(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 校验 PAT 是否具备 checkin scope。
	if !principal.HasScope("checkin") {
		return errorResult("PAT token lacks checkin scope")
	}
	// 定义并反序列化打卡入参。
	var in struct {
		// DurationMinutes 学习时长（单位：分钟）。
		DurationMinutes int `json:"duration_minutes"`
		// ReflectionMd 学习反思或总结 Markdown（可选）。
		ReflectionMd string `json:"reflection_md"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	// 确认路线图打卡服务已注入。
	if h.roadmap == nil {
		return errorResult("Check-in service unavailable")
	}
	// 提交学习打卡记录并标记来源渠道为 "mcp"。
	c, err := h.roadmap.CreateCheckin(ctx, principal.UserID, roadmap.CheckinInput{
		DurationMinutes: in.DurationMinutes, ReflectionMd: in.ReflectionMd, SourceChannel: "mcp",
	})
	if err != nil {
		return errorResult("Failed to submit check-in")
	}
	// 返回打卡记录 ID 与所属日期。
	return jsonResult(map[string]any{"id": c.ID, "checkin_date": c.CheckinDate})
}

// toolSearch 处理 kb_search 工具调用，在用户权限与 PAT 空间交集内执行知识库检索。
func (h *Handler) toolSearch(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 定义并反序列化检索入参。
	var in struct {
		// Query 搜索关键词或错误码。
		Query string `json:"query"`
		// SpaceIDs 可选空间 UUID 字符串过滤列表。
		SpaceIDs []string `json:"space_ids"`
		// DocTypes 可选文档类型过滤列表。
		DocTypes []string `json:"doc_types"`
		// Tags 可选标签过滤列表。
		Tags []string `json:"tags"`
		// Mode 检索模式（hybrid 或 lexical）。
		Mode string `json:"mode"`
		// Limit 返回结果条数上限。
		Limit int `json:"limit"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_search")
	}
	// 拒绝空白查询串。
	if strings.TrimSpace(in.Query) == "" {
		return errorResult("query is required")
	}
	// 将请求的空间字符串切片解析为 UUID 列表。
	reqSpaces, err := parseUUIDs(in.SpaceIDs)
	if err != nil {
		return errorResult("Invalid space_ids UUID")
	}
	// 计算请求空间与 PAT allowed_spaces 的交集。
	allowedSpaces, ok := principal.IntersectSpaces(reqSpaces)
	// 交集为空时直接返回空结果及说明，不触发后端检索。
	if !ok {
		return jsonResult(map[string]any{"items": []any{}, "mode": "lexical", "degraded": false, "note": "No accessible spaces match PAT allowed_spaces"})
	}
	// 调用权限感知检索服务执行查询。
	res, err := h.retriever.Search(ctx, principal.UserID, retriever.SearchInput{
		Query:    in.Query,
		SpaceIDs: allowedSpaces,
		DocTypes: in.DocTypes,
		Tags:     in.Tags,
		Mode:     in.Mode,
		Limit:    in.Limit,
	})
	if err != nil {
		// 记录服务端检索异常日志并返回通用错误提示。
		slog.Error("mcp kb_search error", "err", err)
		return errorResult("Search failed")
	}
	// 将检索结果序列化为 JSON 文本块返回。
	return jsonResult(res)
}

// toolReadDocument 处理 kb_read_document 工具调用，读取单篇文档完整 Markdown 内容。
func (h *Handler) toolReadDocument(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 定义并反序列化文档读取参数。
	var in struct {
		// DocID 目标文档 UUID 字符串。
		DocID string `json:"doc_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_read_document")
	}
	// 解析文档 UUID 格式。
	docID, err := uuid.Parse(strings.TrimSpace(in.DocID))
	if err != nil {
		return errorResult("Invalid doc_id UUID")
	}
	// 构造操作主体并读取文档详情。
	actor := space.Actor{ID: principal.UserID, GlobalRole: principal.Role}
	d, err := h.docs.Get(ctx, actor, docID)
	if err != nil {
		// 未找到或无权限时返回统一错误文案，避免探测文档存在性。
		if errors.Is(err, doc.ErrNotFound) || errors.Is(err, doc.ErrForbidden) {
			return errorResult("Document not found or access denied")
		}
		// 其余异常记录日志并返回读取失败。
		slog.Error("mcp kb_read_document error", "err", err)
		return errorResult("Failed to read document")
	}
	// 二次校验文档所属空间是否在 PAT allowed_spaces 允许范围内。
	if !principal.SpaceAllowed(d.SpaceID) {
		return errorResult("Document not found or access denied")
	}
	// 组装文档元信息与正文 Markdown 返回。
	return jsonResult(map[string]any{
		"doc_id":     d.ID,
		"space_id":   d.SpaceID,
		"title":      d.Title,
		"doc_type":   d.DocType,
		"status":     d.Status,
		"tags":       d.Tags,
		"content_md": d.ContentMd,
	})
}

// toolAsk 处理 kb_ask 工具调用，基于检索引用生成带出处与过期提示的 RAG 回答。
func (h *Handler) toolAsk(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	// 定义并反序列化问答入参。
	var in struct {
		// Question 用户提出的问题文本。
		Question string `json:"question"`
		// SpaceIDs 可选空间 UUID 字符串过滤列表。
		SpaceIDs []string `json:"space_ids"`
		// AllowGeneralFallback 无命中时是否允许回退到模型通用知识作答。
		AllowGeneralFallback bool `json:"allow_general_fallback"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_ask")
	}
	// 去除问题首尾空白并校验非空。
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return errorResult("question is required")
	}
	// 解析请求空间 UUID 列表。
	reqSpaces, err := parseUUIDs(in.SpaceIDs)
	if err != nil {
		return errorResult("Invalid space_ids UUID")
	}
	// 计算请求空间与 PAT allowed_spaces 的交集。
	allowedSpaces, ok := principal.IntersectSpaces(reqSpaces)
	if !ok {
		// 无可访问空间时直接返回拒答结果。
		return jsonResult(map[string]any{
			"answer":       "当前 PAT 令牌无权访问请求的空间，无法作答。",
			"is_no_answer": true,
			"citations":    []any{},
		})
	}
	// 默认以 hybrid 模式召回前 5 条相关片段作为引用依据。
	res, err := h.retriever.Search(ctx, principal.UserID, retriever.SearchInput{
		Query:    q,
		SpaceIDs: allowedSpaces,
		Mode:     "hybrid",
		Limit:    5,
	})
	if err != nil {
		slog.Error("mcp kb_ask retrieve error", "err", err)
		return errorResult("Retrieval failed")
	}
	// 将检索命中项转换为从 1 开始编号的引用列表。
	citations := make([]qa.Citation, 0, len(res.Items))
	for i, item := range res.Items {
		citations = append(citations, qa.Citation{
			Index:        i + 1,
			DocID:        item.DocumentID.String(),
			SpaceSlug:    item.SpaceSlug,
			Title:        item.Title,
			HeadingPath:  item.HeadingPath,
			Snippet:      item.Snippet,
			Score:        item.FinalScore,
			StaleWarning: item.StaleWarning,
		})
	}
	// 未检索到依据且不允许通用知识兜底时直接拒答，避免模型幻觉。
	if len(citations) == 0 && !in.AllowGeneralFallback {
		return jsonResult(map[string]any{
			"answer":       "当前知识库未检索到相关记录，为避免编造接口参数或步骤，我暂不作答。",
			"is_no_answer": true,
			"citations":    citations,
			"has_stale":    false,
		})
	}
	// 读取服务端默认对话模型配置。
	chatModel, hasChat, err := h.models.DefaultChat(ctx)
	if err != nil || !hasChat {
		return errorResult("No default chat model configured on server")
	}
	// 基于问题与引用片段构造 RAG 提示词消息序列。
	msgs := qa.BuildRAGPrompts(q, citations, in.AllowGeneralFallback)
	// 使用缓冲器聚合并收集流式生成的回答文本。
	var buf strings.Builder
	_, err = h.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 4096, func(delta string) error {
		// 逐片追加模型输出增量。
		buf.WriteString(delta)
		return nil
	})
	if err != nil {
		slog.Error("mcp kb_ask llm error", "err", err)
		return errorResult("LLM generation failed")
	}
	// 返回最终答案、引用列表、过期标记与降级标记。
	return jsonResult(map[string]any{
		"answer":       buf.String(),
		"is_no_answer": false,
		"citations":    citations,
		"has_stale":    res.HasStale,
		"degraded":     res.Degraded,
	})
}

// parseUUIDs 将字符串切片逐个解析为 UUID 切片，空输入返回 nil。
func parseUUIDs(raw []string) ([]uuid.UUID, error) {
	// 无待解析元素时直接返回空切片。
	if len(raw) == 0 {
		return nil, nil
	}
	// 预分配目标切片并逐项解析。
	out := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		// 去除空白并解析单个 UUID，任一项失败立即返回错误。
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	// 返回解析后的 UUID 切片。
	return out, nil
}

// jsonResult 将任意对象格式化为带缩进的 JSON 文本工具返回结果。
func jsonResult(v any) toolResult {
	// 以两空格缩进序列化结果（忽略内部可序列化结构的报错）。
	b, _ := json.MarshalIndent(v, "", "  ")
	// 包装为单个 text 内容块返回。
	return toolResult{Content: []toolContent{{Type: "text", Text: string(b)}}}
}

// errorResult 构造标记 IsError 为 true 的纯文本工具错误结果。
func errorResult(msg string) toolResult {
	// 将错误描述放入 text 内容块并置位 IsError。
	return toolResult{IsError: true, Content: []toolContent{{Type: "text", Text: msg}}}
}

// bearerToken 从 HTTP Authorization 请求头提取 Bearer 令牌（缺失或前缀不匹配时返回空字符串）。
func bearerToken(r *http.Request) string {
	// 读取原始 Authorization 请求头。
	auth := r.Header.Get("Authorization")
	// 校验是否以 "Bearer " 开头。
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	// 剥离前缀并去除首尾空白。
	return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
}

// writeJSONRPCError 向 HTTP 响应写入指定状态码和错误对象的 JSON-RPC 2.0 错误响应。
func writeJSONRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	// 请求 ID 为空时按 JSON-RPC 规范回填 null。
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	// 设置响应类型与 HTTP 状态码。
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// 编码并输出标准 JSON-RPC 错误体。
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	})
}

// DispatchForTest 仅用于单元测试直接验证 JSON-RPC 路由逻辑。
func (h *Handler) DispatchForTest(ctx context.Context, principal pat.Principal, rawReq []byte) (rpcResponse, error) {
	// 解码测试传入的原始 JSON-RPC 请求。
	var req rpcRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		return rpcResponse{}, fmt.Errorf("decode: %w", err)
	}
	// 直接调用内部 dispatch 返回路由结果。
	return h.dispatch(ctx, principal, req), nil
}
