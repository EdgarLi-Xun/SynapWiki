// Package roadmap 的本文件负责路线图节点自测题的提示词组装、记录持久化、可见性管理与 SSE 流式生成接口。
package roadmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// NodeQuizView 表示单条已保存的节点自测题记录。
type NodeQuizView struct {
	// ID 自测题记录主键标识。
	ID uuid.UUID `json:"id"`
	// RoadmapID 所属路线图标识。
	RoadmapID uuid.UUID `json:"roadmap_id"`
	// NodeID 所属学习节点标识。
	NodeID uuid.UUID `json:"node_id"`
	// UserID 创建该自测题记录的用户标识。
	UserID uuid.UUID `json:"user_id"`
	// AuthorName 作者展示名称或用户名，为空时省略序列化。
	AuthorName string `json:"author_name,omitempty"`
	// CanEdit 当前请求用户是否拥有该记录的编辑与删除权限（仅作者本人为 true）。
	CanEdit bool `json:"can_edit"`
	// Visibility 记录可见性（private：仅作者可见；roadmap：所属路线图成员可见）。
	Visibility string `json:"visibility"`
	// ContentMd 自测题正文 Markdown 内容。
	ContentMd string `json:"content_md"`
	// ModelName 生成该自测题所使用的模型标识。
	ModelName string `json:"model_name"`
	// PromptTokens 本次生成的提示词 Token 消耗量。
	PromptTokens int `json:"prompt_tokens"`
	// CompletionTokens 本次生成的补全内容 Token 消耗量。
	CompletionTokens int `json:"completion_tokens"`
	// CreatedAt 记录创建时间。
	CreatedAt time.Time `json:"created_at"`
}

// quizTarget 保存用于构造自测题提示词的节点核心元信息。
type quizTarget struct {
	// ID 节点主键标识。
	ID uuid.UUID
	// RoadmapID 所属路线图标识。
	RoadmapID uuid.UUID
	// Title 节点标题。
	Title string
	// Difficulty 节点难度枚举值（required/advanced/project/source_code）。
	Difficulty string
	// EstimatedHours 节点预计学时（单位：小时），未设置时为 nil。
	EstimatedHours *float64
	// GoalMd 节点学习目标 Markdown 文本，未设置时为 nil。
	GoalMd *string
}

// difficultyLabels 将节点难度枚举值映射为提示词使用的中文标签。
var difficultyLabels = map[string]string{
	// required 必学节点。
	"required": "必学",
	// advanced 进阶节点。
	"advanced": "进阶",
	// project 实战项目节点。
	"project": "实战",
	// source_code 源码精读节点。
	"source_code": "源码精读",
}

// BuildNodeQuizPrompt 组装路线图节点的自测题生成提示词。
func BuildNodeQuizPrompt(title, difficulty string, estimatedHours *float64, goalMd *string) ([]llm.Message, error) {
	return BuildNodeQuizPromptForLocale(title, difficulty, estimatedHours, goalMd, httpx.LocaleZH)
}

// BuildNodeQuizPromptForLocale 按请求语言组装路线图节点的自测题生成提示词。
func BuildNodeQuizPromptForLocale(title, difficulty string, estimatedHours *float64, goalMd *string, locale string) ([]llm.Message, error) {
	isEN := httpx.NormalizeLocale(locale) == httpx.LocaleEN
	// 去除节点标题首尾空白，空标题直接拒绝。
	t := strings.TrimSpace(title)
	if t == "" {
		return nil, ErrInvalid
	}
	if isEN {
		diffLabelsEN := map[string]string{
			"required":    "Required",
			"advanced":    "Advanced",
			"project":     "Project",
			"source_code": "Source Reading",
		}
		diffLabel := diffLabelsEN[difficulty]
		if diffLabel == "" {
			diffLabel = difficulty
		}
		hoursText := "Unspecified"
		if estimatedHours != nil && *estimatedHours > 0 {
			hoursText = fmt.Sprintf("%.1f h", *estimatedHours)
		}
		lines := []string{
			"Learning node: " + t,
			"Difficulty: " + diffLabel,
			"Estimated hours: " + hoursText,
		}
		if goalMd != nil {
			if goal := strings.TrimSpace(*goalMd); goal != "" {
				lines = append(lines, "Learning goal:\n"+goal)
			}
		}
		return qa.BuildAssistPromptsForLocale("quiz", strings.Join(lines, "\n"), "", locale)
	}
	// 将难度代码转换为中文标签；未匹配时回退使用原值。
	diffLabel := difficultyLabels[difficulty]
	if diffLabel == "" {
		diffLabel = difficulty
	}
	// 格式化预计学时，未提供或非正数时标记为「未指定」。
	hoursText := "未指定"
	if estimatedHours != nil && *estimatedHours > 0 {
		hoursText = fmt.Sprintf("%.1f", *estimatedHours)
	}
	// 组装节点基础属性提示行。
	lines := []string{
		"学习节点：" + t,
		"难度：" + diffLabel,
		"预计学时：" + hoursText + " 小时",
	}
	// 若存在非空学习目标，则追加到提示词上下文末尾。
	if goalMd != nil {
		if goal := strings.TrimSpace(*goalMd); goal != "" {
			lines = append(lines, "学习目标：\n"+goal)
		}
	}
	// 复用问答辅助模块的 quiz 模板生成最终对话消息列表。
	return qa.BuildAssistPrompts("quiz", strings.Join(lines, "\n"), "")
}

// requireReadableRoadmap 校验路线图存在且当前操作人对所属空间具备读权限，并返回其 spaceID。
func (s *Service) requireReadableRoadmap(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (uuid.UUID, error) {
	// 查询路线图所属空间标识。
	var spaceID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID)
	// 记录不存在时统一返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	// 其他数据库错误原样上抛。
	if err != nil {
		return uuid.Nil, err
	}
	// 校验操作人对该空间的访问权限；无权访问时同样返回 ErrNotFound 避免信息探测。
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	// 返回校验通过的所属空间标识。
	return spaceID, nil
}

// getQuizTarget 校验路线图可读性并查询指定节点的自测题生成目标信息。
func (s *Service) getQuizTarget(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) (quizTarget, error) {
	// 先确认当前操作人有权读取所属路线图。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return quizTarget{}, err
	}
	// 查询节点元数据，将 numeric 学时显式转为 float8 以便直接扫描。
	var qt quizTarget
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, roadmap_id, title, difficulty, estimated_hours::float8, goal_md
		FROM roadmap_nodes
		WHERE id = $1 AND roadmap_id = $2
	`, nodeID, roadmapID).Scan(&qt.ID, &qt.RoadmapID, &qt.Title, &qt.Difficulty, &qt.EstimatedHours, &qt.GoalMd)
	// 节点不存在或不属于该路线图时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return quizTarget{}, ErrNotFound
	}
	// 其他数据库错误原样返回。
	if err != nil {
		return quizTarget{}, err
	}
	// 返回目标节点元信息。
	return qt, nil
}

// ListNodeQuizzes 按时间倒序返回某节点下当前用户可见的自测题历史记录（本人记录 + 路线图共享记录）。
func (s *Service) ListNodeQuizzes(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) ([]NodeQuizView, error) {
	// 校验路线图可读且目标节点存在。
	if _, err := s.getQuizTarget(ctx, actor, roadmapID, nodeID); err != nil {
		return nil, err
	}
	// 查询当前用户本人或设为 roadmap 共享的自测题记录，按创建时间倒序最多取 100 条。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT q.id, q.roadmap_id, q.node_id, q.user_id, COALESCE(u.display_name, u.username, ''),
		       q.visibility, q.content_md, q.model_name, q.prompt_tokens, q.completion_tokens, q.created_at
		FROM roadmap_node_quizzes q
		LEFT JOIN users u ON u.id = q.user_id
		WHERE q.roadmap_id = $1 AND q.node_id = $2 AND (q.user_id = $3 OR q.visibility = 'roadmap')
		ORDER BY q.created_at DESC
		LIMIT 100
	`, roadmapID, nodeID, actor.ID)
	// 查询失败时直接返回错误。
	if err != nil {
		return nil, err
	}
	// 确保函数退出时释放游标资源。
	defer rows.Close()

	// 初始化非 nil 切片，保证无记录时 JSON 序列化为空数组 []。
	out := []NodeQuizView{}
	// 逐行扫描结果集并构造视图对象。
	for rows.Next() {
		var q NodeQuizView
		if err := rows.Scan(
			&q.ID, &q.RoadmapID, &q.NodeID, &q.UserID, &q.AuthorName,
			&q.Visibility, &q.ContentMd, &q.ModelName,
			&q.PromptTokens, &q.CompletionTokens, &q.CreatedAt,
		); err != nil {
			return nil, err
		}
		// 仅记录作者本人拥有编辑与删除权限。
		q.CanEdit = q.UserID == actor.ID
		out = append(out, q)
	}
	// 返回结果列表与游标迭代期间可能发生的错误。
	return out, rows.Err()
}

// CreateNodeQuiz 持久化一条节点自测题记录（默认仅作者可见）。
func (s *Service) CreateNodeQuiz(ctx context.Context, userID, roadmapID, nodeID uuid.UUID, contentMd, modelName string, promptTokens, completionTokens int) (NodeQuizView, error) {
	// 去除正文首尾空白并禁止写入空自测题。
	content := strings.TrimSpace(contentMd)
	if content == "" {
		return NodeQuizView{}, ErrInvalid
	}
	// 插入新记录（初始可见性固定为 private）并直接回读入库后的完整字段。
	var q NodeQuizView
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO roadmap_node_quizzes (
			roadmap_id, node_id, user_id, visibility, content_md, model_name, prompt_tokens, completion_tokens
		)
		VALUES ($1, $2, $3, 'private', $4, $5, $6, $7)
		RETURNING id, roadmap_id, node_id, user_id, visibility, content_md, model_name,
		          prompt_tokens, completion_tokens, created_at
	`, roadmapID, nodeID, userID, content, strings.TrimSpace(modelName), promptTokens, completionTokens).Scan(
		&q.ID, &q.RoadmapID, &q.NodeID, &q.UserID, &q.Visibility, &q.ContentMd, &q.ModelName,
		&q.PromptTokens, &q.CompletionTokens, &q.CreatedAt,
	)
	// 新建记录归当前作者所有，标记为可编辑。
	q.CanEdit = true
	return q, err
}

// UpdateNodeQuizVisibility 切换本人自测题记录在所属路线图内的可见性（private / roadmap）。
func (s *Service) UpdateNodeQuizVisibility(ctx context.Context, actor space.Actor, roadmapID, nodeID, quizID uuid.UUID, visibility string) (NodeQuizView, error) {
	// 规范化并校验可见性枚举取值。
	vis := strings.TrimSpace(visibility)
	if !isValidNoteVisibility(vis) {
		return NodeQuizView{}, ErrInvalid
	}
	// 共享到路线图要求具备写权限；收回为私有仅要求具备读权限。
	if vis == "roadmap" {
		if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
			return NodeQuizView{}, err
		}
	} else {
		if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
			return NodeQuizView{}, err
		}
	}
	// 查询记录所有者以核对归属权限。
	var ownerID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT user_id FROM roadmap_node_quizzes WHERE id = $1 AND roadmap_id = $2 AND node_id = $3
	`, quizID, roadmapID, nodeID).Scan(&ownerID)
	// 记录不存在时返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return NodeQuizView{}, ErrNotFound
	}
	// 其他查询错误原样返回。
	if err != nil {
		return NodeQuizView{}, err
	}
	// 仅允许记录作者本人修改可见性。
	if ownerID != actor.ID {
		return NodeQuizView{}, ErrForbidden
	}
	// 按主键与作者双重条件更新可见性并返回更新后的记录视图。
	var q NodeQuizView
	err = s.rt.Pool().QueryRow(ctx, `
		UPDATE roadmap_node_quizzes SET visibility = $4
		WHERE id = $1 AND roadmap_id = $2 AND node_id = $3 AND user_id = $5
		RETURNING id, roadmap_id, node_id, user_id, visibility, content_md, model_name,
		          prompt_tokens, completion_tokens, created_at
	`, quizID, roadmapID, nodeID, vis, actor.ID).Scan(
		&q.ID, &q.RoadmapID, &q.NodeID, &q.UserID, &q.Visibility, &q.ContentMd, &q.ModelName,
		&q.PromptTokens, &q.CompletionTokens, &q.CreatedAt,
	)
	// 当前操作人即记录作者，标记为可编辑。
	q.CanEdit = true
	return q, err
}

// DeleteNodeQuiz 删除当前用户的单条节点自测题记录。
func (s *Service) DeleteNodeQuiz(ctx context.Context, actor space.Actor, roadmapID, nodeID, quizID uuid.UUID) error {
	// 校验当前操作人对所属路线图具备读权限。
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	// 仅删除属于当前路线图、节点且作者为当前操作人的记录。
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM roadmap_node_quizzes
		WHERE id = $1 AND roadmap_id = $2 AND node_id = $3 AND user_id = $4
	`, quizID, roadmapID, nodeID, actor.ID)
	// 数据库执行错误直接返回。
	if err != nil {
		return err
	}
	// 未命中任何行时视为记录不存在或非本人所有。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功。
	return nil
}

// SetQuizDeps 注入模型服务，启用节点自测题流式生成并自动持久化。
func (h *Handler) SetQuizDeps(models *modelcfg.Service) {
	// 保存模型配置服务依赖。
	h.models = models
	// 初始化 60 秒超时的流式 LLM 客户端。
	h.llmCli = llm.NewClient(60 * time.Second)
}

// ListNodeQuizzes 返回当前用户在某节点下已保存的自测题列表。
func (h *Handler) ListNodeQuizzes(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图与节点 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任意参数非法则返回 400。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层读取可见的自测题历史记录。
	items, err := h.svc.ListNodeQuizzes(r.Context(), actorFrom(r), id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以统一数据封装返回 200 响应。
	httpx.Data(w, http.StatusOK, items)
}

// GenerateNodeQuiz 流式生成节点自测题并在成功完成后自动落库。
func (h *Handler) GenerateNodeQuiz(w http.ResponseWriter, r *http.Request) {
	// 校验自测题模型依赖已装配，未装配则返回 503。
	if h.models == nil || h.llmCli == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "未启用节点自测模型服务")
		return
	}
	// 解析路径参数中的路线图与节点 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任意参数格式非法则返回 400。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 提取当前请求操作人并校验目标节点存在且可读。
	actor := actorFrom(r)
	target, err := h.svc.getQuizTarget(r.Context(), actor, id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 基于节点元数据组装自测题生成提示词。
	messages, err := BuildNodeQuizPromptForLocale(target.Title, target.Difficulty, target.EstimatedHours, target.GoalMd, httpx.ResolveLocale(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 读取系统配置的默认对话模型。
	chatModel, hasChat, err := h.models.DefaultChat(r.Context())
	// 读取配置异常时记录错误日志并返回 500。
	if err != nil {
		slog.Error("load default chat model for node quiz", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取默认 Chat 模型失败")
		return
	}
	// 未配置默认对话模型时返回 503 提示用户设置。
	if !hasChat {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "请先在系统设置中配置默认 Chat 对话模型")
		return
	}
	// 确认响应写入器支持 Flush，以便推送 SSE 数据帧。
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}

	// 设置 SSE 标准响应头并禁用反向代理缓冲。
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// 调用非本地模型前对消息做敏感信息脱敏并统计脱敏条数。
	redactedCount := 0
	if !chatModel.Endpoint.IsLocal {
		messages, redactedCount = security.RedactMessages(messages)
	}
	// 先发送 meta 事件通告节点、模型与脱敏统计信息。
	writeQuizSSE(w, flusher, "meta", map[string]any{
		"node_id":        target.ID,
		"node_title":     target.Title,
		"model":          chatModel.Endpoint.ModelIdentifier,
		"redacted_count": redactedCount,
	})

	// 记录请求起始时间，初始化首字延迟（-1 表示尚未收到首帧）与正文缓冲区。
	start := time.Now()
	ttftMs := int64(-1)
	var contentBuf strings.Builder
	// 发起上限 4096 Token 的流式对话，并将增量内容逐段转发给客户端。
	usage, streamErr := h.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		// 首次收到增量文本时记录首字延迟（毫秒）。
		if ttftMs < 0 {
			ttftMs = time.Since(start).Milliseconds()
		}
		// 累计正文用于结束后持久化。
		contentBuf.WriteString(delta)
		// 通过 SSE delta 事件即时推送当前增量文本。
		writeQuizSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	// 若全程未触发增量回调，则以流结束总耗时兜底首字延迟。
	if ttftMs < 0 {
		ttftMs = time.Since(start).Milliseconds()
	}

	// 流式调用失败且非客户端主动取消时，记录日志并向客户端发送 error 与 done 事件。
	if streamErr != nil && r.Context().Err() == nil {
		slog.Error("roadmap node quiz error",
			"request_id", httpx.RequestIDFrom(r),
			"roadmap_id", id,
			"node_id", nodeID,
			"model", chatModel.Endpoint.ModelIdentifier,
			"prompt_tokens", usage.PromptTokens,
			"completion_tokens", usage.CompletionTokens,
			"content_bytes", contentBuf.Len(),
			"err", streamErr,
		)
		// 将底层流错误转换为面向用户的错误码与提示文案。
		code, msg := quizStreamErrorPayloadForLocale(streamErr, httpx.ResolveLocale(r))
		writeQuizSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
		writeQuizSSE(w, flusher, "done", map[string]any{
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"ttft_ms":           ttftMs,
		})
		return
	}

	// 客户端已断开或请求上下文取消时直接结束，不再落库或写响应。
	if r.Context().Err() != nil {
		return
	}

	// 生成出非空正文时自动持久化到自测题历史表。
	var saved *NodeQuizView
	if strings.TrimSpace(contentBuf.String()) != "" {
		item, saveErr := h.svc.CreateNodeQuiz(
			r.Context(),
			actor.ID,
			id,
			nodeID,
			contentBuf.String(),
			chatModel.Endpoint.ModelIdentifier,
			usage.PromptTokens,
			usage.CompletionTokens,
		)
		// 落库失败仅记录日志并推送非致命 error 事件，保留已流式输出的文本。
		if saveErr != nil {
			slog.Error("save roadmap node quiz error",
				"request_id", httpx.RequestIDFrom(r),
				"roadmap_id", id,
				"node_id", nodeID,
				"err", saveErr,
			)
			writeQuizSSE(w, flusher, "error", map[string]any{
				"code":    "QUIZ_SAVE_FAILED",
				"message": httpx.TranslateUserMessage(r, "自测题已生成，但保存到历史记录失败"),
			})
		} else {
			// 保存成功时持有新记录指针，随 done 事件一并回传给前端。
			saved = &item
		}
	}

	// 记录本次生成完成的结构化审计日志。
	slog.Info("roadmap node quiz completed",
		"request_id", httpx.RequestIDFrom(r),
		"roadmap_id", id,
		"node_id", nodeID,
		"model", chatModel.Endpoint.ModelIdentifier,
		"prompt_tokens", usage.PromptTokens,
		"completion_tokens", usage.CompletionTokens,
		"content_bytes", contentBuf.Len(),
		"saved", saved != nil,
		"duration_ms", time.Since(start).Milliseconds(),
	)

	// 组装 done 事件载荷并附带 Token 用量、首字延迟及可选的已保存记录。
	donePayload := map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	}
	if saved != nil {
		donePayload["quiz"] = saved
	}
	// 推送结束事件通知前端流已完成。
	writeQuizSSE(w, flusher, "done", donePayload)
}

// DeleteNodeQuiz 删除当前用户的单条节点自测题记录。
func (h *Handler) DeleteNodeQuiz(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图、节点与自测题记录 UUID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	quizID, err3 := uuid.Parse(chi.URLParam(r, "quizId"))
	// 任意参数非法则返回 400。
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 调用服务层执行删除操作，异常交给统一错误映射处理。
	if err := h.svc.DeleteNodeQuiz(r.Context(), actorFrom(r), id, nodeID, quizID); err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回删除成功确认。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// quizStreamErrorPayload 将模型流式调用错误映射为 SSE error 事件的错误码与中文提示。
func quizStreamErrorPayload(err error) (string, string) {
	return quizStreamErrorPayloadForLocale(err, httpx.LocaleZH)
}

// quizStreamErrorPayloadForLocale 按请求语言将模型流式调用错误映射为错误码与提示。
func quizStreamErrorPayloadForLocale(err error, locale string) (string, string) {
	// 根据哨兵错误类型区分推理截断、空内容与其他流失败场景。
	switch {
	case errors.Is(err, llm.ErrReasoningCutoff):
		return "LLM_REASONING_EXHAUSTED", httpx.TranslateUserMessageForLocale(locale, "模型思考内容耗尽输出上限，未生成正文；请重试或调整模型的 reasoning_effort / max_tokens")
	case errors.Is(err, llm.ErrEmptyContent):
		return "LLM_EMPTY_CONTENT", httpx.TranslateUserMessageForLocale(locale, "模型未返回正文内容，请稍后重试或检查模型配置")
	default:
		return "LLM_STREAM_FAILED", httpx.TranslateUserMessageForLocale(locale, "生成自测题失败，请稍后重试")
	}
}

// writeQuizSSE 将事件载荷序列化为 JSON 并按 SSE 协议格式写入响应流后立即刷新。
func writeQuizSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	// 序列化事件载荷；序列化失败时静默放弃发送以免写出残缺帧。
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// 按 SSE 协议写入 event/data 行及空行分隔符。
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
	// 立即刷新响应缓冲确保客户端实时收到帧数据。
	flusher.Flush()
}
