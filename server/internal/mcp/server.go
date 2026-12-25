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

const (
	protocolVersion = "2025-03-26"
	maxRPCBodyBytes = 1 << 20
)

// Handler 提供 Streamable HTTP / JSON-RPC 2.0 MCP Server（读+受 scope 控制的写模式）。
type Handler struct {
	pats      *pat.Service
	docs      *doc.Service
	retriever *retriever.Service
	models    *modelcfg.Service
	inbox     *inbox.Service
	roadmap   *roadmap.Service
	llmCli    *llm.Client
}

// SetWriteServices 注入受 PAT write/inbox/checkin scope 管控的写工具服务。
func (h *Handler) SetWriteServices(in *inbox.Service, rm *roadmap.Service) {
	h.inbox = in
	h.roadmap = rm
}

// NewHandler 创建 MCP 处理器。
func NewHandler(pats *pat.Service, docs *doc.Service, ret *retriever.Service, models *modelcfg.Service) *Handler {
	return &Handler{
		pats:      pats,
		docs:      docs,
		retriever: ret,
		models:    models,
		llmCli:    llm.NewClient(45 * time.Second),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ServeHTTP 实现 Streamable HTTP MCP 入口。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST, DELETE")
		writeJSONRPCError(w, http.StatusMethodNotAllowed, nil, -32000, "Use POST for MCP JSON-RPC requests")
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, DELETE")
		writeJSONRPCError(w, http.StatusMethodNotAllowed, nil, -32000, "Method not allowed")
		return
	}

	rawToken := bearerToken(r)
	if rawToken == "" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="synapwiki-mcp"`)
		writeJSONRPCError(w, http.StatusUnauthorized, nil, -32001, "Missing PAT bearer token")
		return
	}
	principal, err := h.pats.Resolve(r.Context(), rawToken)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="synapwiki-mcp"`)
		writeJSONRPCError(w, http.StatusUnauthorized, nil, -32001, "Invalid or expired PAT token")
		return
	}
	if !principal.HasScope("read") && !principal.HasScope("mcp") {
		writeJSONRPCError(w, http.StatusForbidden, nil, -32003, "PAT token lacks read or mcp scope")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBodyBytes+1))
	if err != nil || len(body) > maxRPCBodyBytes {
		writeJSONRPCError(w, http.StatusBadRequest, nil, -32700, "Request body invalid or too large")
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONRPCError(w, http.StatusBadRequest, nil, -32700, "Invalid JSON-RPC payload")
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeJSONRPCError(w, http.StatusBadRequest, req.ID, -32600, "Invalid JSON-RPC 2.0 request")
		return
	}

	// Notification (no id)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	resp := h.dispatch(r.Context(), principal, req)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *Handler) dispatch(ctx context.Context, principal pat.Principal, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ver := protocolVersion
		if p.ProtocolVersion == "2024-11-05" || p.ProtocolVersion == "2025-03-26" {
			ver = p.ProtocolVersion
		}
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
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolDefinitions()}}
	case "tools/call":
		var p toolCallParams
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "Invalid tool call params"}}
		}
		res := h.callTool(ctx, principal, p)
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "Method not found"}}
	}
}

func toolDefinitions() []toolDefinition {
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

func (h *Handler) callTool(ctx context.Context, principal pat.Principal, p toolCallParams) toolResult {
	switch p.Name {
	case "kb_search":
		return h.toolSearch(ctx, principal, p.Arguments)
	case "kb_read_document":
		return h.toolReadDocument(ctx, principal, p.Arguments)
	case "kb_ask":
		return h.toolAsk(ctx, principal, p.Arguments)
	case "kb_create_doc":
		return h.toolCreateDoc(ctx, principal, p.Arguments)
	case "kb_inbox_add":
		return h.toolInboxAdd(ctx, principal, p.Arguments)
	case "kb_checkin":
		return h.toolCheckin(ctx, principal, p.Arguments)
	default:
		return errorResult("Unknown tool: " + p.Name)
	}
}

func (h *Handler) toolCreateDoc(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	if !principal.HasScope("write") {
		return errorResult("PAT token lacks write scope")
	}
	var in struct {
		SpaceID   string `json:"space_id"`
		Title     string `json:"title"`
		DocType   string `json:"doc_type"`
		ContentMd string `json:"content_md"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	sid, err := uuid.Parse(strings.TrimSpace(in.SpaceID))
	if err != nil {
		return errorResult("Invalid space_id")
	}
	if !principal.SpaceAllowed(sid) {
		return errorResult("PAT allowed_spaces forbids writing to this space")
	}
	if h.docs == nil {
		return errorResult("Document service unavailable")
	}
	d, err := h.docs.Create(ctx, space.Actor{ID: principal.UserID, GlobalRole: principal.Role}, sid, doc.CreateInput{
		Title: in.Title, DocType: in.DocType, ContentMd: in.ContentMd,
	})
	if err != nil {
		return errorResult("Failed to create document")
	}
	return jsonResult(map[string]any{"doc_id": d.ID, "title": d.Title, "slug": d.Slug})
}

func (h *Handler) toolInboxAdd(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	if !principal.HasScope("inbox") {
		return errorResult("PAT token lacks inbox scope")
	}
	var in struct {
		ContentMd string   `json:"content_md"`
		Tags      []string `json:"tags"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	if h.inbox == nil {
		return errorResult("Inbox service unavailable")
	}
	it, err := h.inbox.Create(ctx, principal.UserID, in.ContentMd, in.Tags, "")
	if err != nil {
		return errorResult("Failed to create inbox item")
	}
	return jsonResult(map[string]any{"id": it.ID, "tags": it.Tags})
}

func (h *Handler) toolCheckin(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	if !principal.HasScope("checkin") {
		return errorResult("PAT token lacks checkin scope")
	}
	var in struct {
		DurationMinutes int    `json:"duration_minutes"`
		ReflectionMd    string `json:"reflection_md"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments")
	}
	if h.roadmap == nil {
		return errorResult("Check-in service unavailable")
	}
	c, err := h.roadmap.CreateCheckin(ctx, principal.UserID, roadmap.CheckinInput{
		DurationMinutes: in.DurationMinutes, ReflectionMd: in.ReflectionMd, SourceChannel: "mcp",
	})
	if err != nil {
		return errorResult("Failed to submit check-in")
	}
	return jsonResult(map[string]any{"id": c.ID, "checkin_date": c.CheckinDate})
}

func (h *Handler) toolSearch(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	var in struct {
		Query    string   `json:"query"`
		SpaceIDs []string `json:"space_ids"`
		DocTypes []string `json:"doc_types"`
		Tags     []string `json:"tags"`
		Mode     string   `json:"mode"`
		Limit    int      `json:"limit"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_search")
	}
	if strings.TrimSpace(in.Query) == "" {
		return errorResult("query is required")
	}
	reqSpaces, err := parseUUIDs(in.SpaceIDs)
	if err != nil {
		return errorResult("Invalid space_ids UUID")
	}
	allowedSpaces, ok := principal.IntersectSpaces(reqSpaces)
	if !ok {
		return jsonResult(map[string]any{"items": []any{}, "mode": "lexical", "degraded": false, "note": "No accessible spaces match PAT allowed_spaces"})
	}
	res, err := h.retriever.Search(ctx, principal.UserID, retriever.SearchInput{
		Query:    in.Query,
		SpaceIDs: allowedSpaces,
		DocTypes: in.DocTypes,
		Tags:     in.Tags,
		Mode:     in.Mode,
		Limit:    in.Limit,
	})
	if err != nil {
		slog.Error("mcp kb_search error", "err", err)
		return errorResult("Search failed")
	}
	return jsonResult(res)
}

func (h *Handler) toolReadDocument(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	var in struct {
		DocID string `json:"doc_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_read_document")
	}
	docID, err := uuid.Parse(strings.TrimSpace(in.DocID))
	if err != nil {
		return errorResult("Invalid doc_id UUID")
	}
	actor := space.Actor{ID: principal.UserID, GlobalRole: principal.Role}
	d, err := h.docs.Get(ctx, actor, docID)
	if err != nil {
		if errors.Is(err, doc.ErrNotFound) || errors.Is(err, doc.ErrForbidden) {
			return errorResult("Document not found or access denied")
		}
		slog.Error("mcp kb_read_document error", "err", err)
		return errorResult("Failed to read document")
	}
	if !principal.SpaceAllowed(d.SpaceID) {
		return errorResult("Document not found or access denied")
	}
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

func (h *Handler) toolAsk(ctx context.Context, principal pat.Principal, raw json.RawMessage) toolResult {
	var in struct {
		Question             string   `json:"question"`
		SpaceIDs             []string `json:"space_ids"`
		AllowGeneralFallback bool     `json:"allow_general_fallback"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorResult("Invalid arguments for kb_ask")
	}
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return errorResult("question is required")
	}
	reqSpaces, err := parseUUIDs(in.SpaceIDs)
	if err != nil {
		return errorResult("Invalid space_ids UUID")
	}
	allowedSpaces, ok := principal.IntersectSpaces(reqSpaces)
	if !ok {
		return jsonResult(map[string]any{
			"answer":       "当前 PAT 令牌无权访问请求的空间，无法作答。",
			"is_no_answer": true,
			"citations":    []any{},
		})
	}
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
	if len(citations) == 0 && !in.AllowGeneralFallback {
		return jsonResult(map[string]any{
			"answer":       "当前知识库未检索到相关记录，为避免编造接口参数或步骤，我暂不作答。",
			"is_no_answer": true,
			"citations":    citations,
			"has_stale":    false,
		})
	}
	chatModel, hasChat, err := h.models.DefaultChat(ctx)
	if err != nil || !hasChat {
		return errorResult("No default chat model configured on server")
	}
	msgs := qa.BuildRAGPrompts(q, citations, in.AllowGeneralFallback)
	var buf strings.Builder
	_, err = h.llmCli.ChatStream(ctx, chatModel.Endpoint, msgs, 1536, func(delta string) error {
		buf.WriteString(delta)
		return nil
	})
	if err != nil {
		slog.Error("mcp kb_ask llm error", "err", err)
		return errorResult("LLM generation failed")
	}
	return jsonResult(map[string]any{
		"answer":       buf.String(),
		"is_no_answer": false,
		"citations":    citations,
		"has_stale":    res.HasStale,
		"degraded":     res.Degraded,
	})
}

func parseUUIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func jsonResult(v any) toolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return toolResult{Content: []toolContent{{Type: "text", Text: string(b)}}}
}

func errorResult(msg string) toolResult {
	return toolResult{IsError: true, Content: []toolContent{{Type: "text", Text: msg}}}
}

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
}

func writeJSONRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	})
}

// DispatchForTest 仅用于单元测试直接验证 JSON-RPC 路由逻辑。
func (h *Handler) DispatchForTest(ctx context.Context, principal pat.Principal, rawReq []byte) (rpcResponse, error) {
	var req rpcRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		return rpcResponse{}, fmt.Errorf("decode: %w", err)
	}
	return h.dispatch(ctx, principal, req), nil
}
