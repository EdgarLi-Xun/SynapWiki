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
	ID               uuid.UUID `json:"id"`
	RoadmapID        uuid.UUID `json:"roadmap_id"`
	NodeID           uuid.UUID `json:"node_id"`
	UserID           uuid.UUID `json:"user_id"`
	AuthorName       string    `json:"author_name,omitempty"`
	CanEdit          bool      `json:"can_edit"`
	Visibility       string    `json:"visibility"`
	ContentMd        string    `json:"content_md"`
	ModelName        string    `json:"model_name"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	CreatedAt        time.Time `json:"created_at"`
}

type quizTarget struct {
	ID             uuid.UUID
	RoadmapID      uuid.UUID
	Title          string
	Difficulty     string
	EstimatedHours *float64
	GoalMd         *string
}

var difficultyLabels = map[string]string{
	"required":    "必学",
	"advanced":    "进阶",
	"project":     "实战",
	"source_code": "源码精读",
}

// BuildNodeQuizPrompt 组装路线图节点的自测题生成提示词。
func BuildNodeQuizPrompt(title, difficulty string, estimatedHours *float64, goalMd *string) ([]llm.Message, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		return nil, ErrInvalid
	}
	diffLabel := difficultyLabels[difficulty]
	if diffLabel == "" {
		diffLabel = difficulty
	}
	hoursText := "未指定"
	if estimatedHours != nil && *estimatedHours > 0 {
		hoursText = fmt.Sprintf("%.1f", *estimatedHours)
	}
	lines := []string{
		"学习节点：" + t,
		"难度：" + diffLabel,
		"预计学时：" + hoursText + " 小时",
	}
	if goalMd != nil {
		if goal := strings.TrimSpace(*goalMd); goal != "" {
			lines = append(lines, "学习目标：\n"+goal)
		}
	}
	return qa.BuildAssistPrompts("quiz", strings.Join(lines, "\n"), "")
}

func (s *Service) requireReadableRoadmap(ctx context.Context, actor space.Actor, roadmapID uuid.UUID) (uuid.UUID, error) {
	var spaceID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, roadmapID).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if _, _, err := s.spaces.ResolveAccess(ctx, actor, spaceID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	return spaceID, nil
}

func (s *Service) getQuizTarget(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) (quizTarget, error) {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return quizTarget{}, err
	}
	var qt quizTarget
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, roadmap_id, title, difficulty, estimated_hours::float8, goal_md
		FROM roadmap_nodes
		WHERE id = $1 AND roadmap_id = $2
	`, nodeID, roadmapID).Scan(&qt.ID, &qt.RoadmapID, &qt.Title, &qt.Difficulty, &qt.EstimatedHours, &qt.GoalMd)
	if errors.Is(err, pgx.ErrNoRows) {
		return quizTarget{}, ErrNotFound
	}
	if err != nil {
		return quizTarget{}, err
	}
	return qt, nil
}

// ListNodeQuizzes 按时间倒序返回某节点下当前用户可见的自测题历史记录（本人记录 + 路线图共享记录）。
func (s *Service) ListNodeQuizzes(ctx context.Context, actor space.Actor, roadmapID, nodeID uuid.UUID) ([]NodeQuizView, error) {
	if _, err := s.getQuizTarget(ctx, actor, roadmapID, nodeID); err != nil {
		return nil, err
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT q.id, q.roadmap_id, q.node_id, q.user_id, COALESCE(u.display_name, u.username, ''),
		       q.visibility, q.content_md, q.model_name, q.prompt_tokens, q.completion_tokens, q.created_at
		FROM roadmap_node_quizzes q
		LEFT JOIN users u ON u.id = q.user_id
		WHERE q.roadmap_id = $1 AND q.node_id = $2 AND (q.user_id = $3 OR q.visibility = 'roadmap')
		ORDER BY q.created_at DESC
		LIMIT 100
	`, roadmapID, nodeID, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []NodeQuizView{}
	for rows.Next() {
		var q NodeQuizView
		if err := rows.Scan(
			&q.ID, &q.RoadmapID, &q.NodeID, &q.UserID, &q.AuthorName,
			&q.Visibility, &q.ContentMd, &q.ModelName,
			&q.PromptTokens, &q.CompletionTokens, &q.CreatedAt,
		); err != nil {
			return nil, err
		}
		q.CanEdit = q.UserID == actor.ID
		out = append(out, q)
	}
	return out, rows.Err()
}

// CreateNodeQuiz 持久化一条节点自测题记录（默认仅作者可见）。
func (s *Service) CreateNodeQuiz(ctx context.Context, userID, roadmapID, nodeID uuid.UUID, contentMd, modelName string, promptTokens, completionTokens int) (NodeQuizView, error) {
	content := strings.TrimSpace(contentMd)
	if content == "" {
		return NodeQuizView{}, ErrInvalid
	}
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
	q.CanEdit = true
	return q, err
}

// UpdateNodeQuizVisibility 切换本人自测题记录在所属路线图内的可见性（private / roadmap）。
func (s *Service) UpdateNodeQuizVisibility(ctx context.Context, actor space.Actor, roadmapID, nodeID, quizID uuid.UUID, visibility string) (NodeQuizView, error) {
	vis := strings.TrimSpace(visibility)
	if !isValidNoteVisibility(vis) {
		return NodeQuizView{}, ErrInvalid
	}
	if vis == "roadmap" {
		if _, err := s.requireWritableRoadmap(ctx, actor, roadmapID); err != nil {
			return NodeQuizView{}, err
		}
	} else {
		if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
			return NodeQuizView{}, err
		}
	}
	var ownerID uuid.UUID
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT user_id FROM roadmap_node_quizzes WHERE id = $1 AND roadmap_id = $2 AND node_id = $3
	`, quizID, roadmapID, nodeID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return NodeQuizView{}, ErrNotFound
	}
	if err != nil {
		return NodeQuizView{}, err
	}
	if ownerID != actor.ID {
		return NodeQuizView{}, ErrForbidden
	}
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
	q.CanEdit = true
	return q, err
}

// DeleteNodeQuiz 删除当前用户的单条节点自测题记录。
func (s *Service) DeleteNodeQuiz(ctx context.Context, actor space.Actor, roadmapID, nodeID, quizID uuid.UUID) error {
	if _, err := s.requireReadableRoadmap(ctx, actor, roadmapID); err != nil {
		return err
	}
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM roadmap_node_quizzes
		WHERE id = $1 AND roadmap_id = $2 AND node_id = $3 AND user_id = $4
	`, quizID, roadmapID, nodeID, actor.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetQuizDeps 注入模型服务，启用节点自测题流式生成并自动持久化。
func (h *Handler) SetQuizDeps(models *modelcfg.Service) {
	h.models = models
	h.llmCli = llm.NewClient(60 * time.Second)
}

// ListNodeQuizzes 返回当前用户在某节点下已保存的自测题列表。
func (h *Handler) ListNodeQuizzes(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	items, err := h.svc.ListNodeQuizzes(r.Context(), actorFrom(r), id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// GenerateNodeQuiz 流式生成节点自测题并在成功完成后自动落库。
func (h *Handler) GenerateNodeQuiz(w http.ResponseWriter, r *http.Request) {
	if h.models == nil || h.llmCli == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "未启用节点自测模型服务")
		return
	}
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	actor := actorFrom(r)
	target, err := h.svc.getQuizTarget(r.Context(), actor, id, nodeID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	messages, err := BuildNodeQuizPrompt(target.Title, target.Difficulty, target.EstimatedHours, target.GoalMd)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	chatModel, hasChat, err := h.models.DefaultChat(r.Context())
	if err != nil {
		slog.Error("load default chat model for node quiz", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "读取默认 Chat 模型失败")
		return
	}
	if !hasChat {
		httpx.Error(w, r, http.StatusServiceUnavailable, "NO_CHAT_MODEL", "请先在系统设置中配置默认 Chat 对话模型")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.Error(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "不支持流式输出")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	redactedCount := 0
	if !chatModel.Endpoint.IsLocal {
		messages, redactedCount = security.RedactMessages(messages)
	}
	writeQuizSSE(w, flusher, "meta", map[string]any{
		"node_id":        target.ID,
		"node_title":     target.Title,
		"model":          chatModel.Endpoint.ModelIdentifier,
		"redacted_count": redactedCount,
	})

	start := time.Now()
	ttftMs := int64(-1)
	var contentBuf strings.Builder
	usage, streamErr := h.llmCli.ChatStream(r.Context(), chatModel.Endpoint, messages, 4096, func(delta string) error {
		if ttftMs < 0 {
			ttftMs = time.Since(start).Milliseconds()
		}
		contentBuf.WriteString(delta)
		writeQuizSSE(w, flusher, "delta", map[string]any{"content": delta})
		return nil
	})
	if ttftMs < 0 {
		ttftMs = time.Since(start).Milliseconds()
	}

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
		code, msg := quizStreamErrorPayload(streamErr)
		writeQuizSSE(w, flusher, "error", map[string]any{"code": code, "message": msg})
		writeQuizSSE(w, flusher, "done", map[string]any{
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"ttft_ms":           ttftMs,
		})
		return
	}

	if r.Context().Err() != nil {
		return
	}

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
		if saveErr != nil {
			slog.Error("save roadmap node quiz error",
				"request_id", httpx.RequestIDFrom(r),
				"roadmap_id", id,
				"node_id", nodeID,
				"err", saveErr,
			)
			writeQuizSSE(w, flusher, "error", map[string]any{
				"code":    "QUIZ_SAVE_FAILED",
				"message": "自测题已生成，但保存到历史记录失败",
			})
		} else {
			saved = &item
		}
	}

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

	donePayload := map[string]any{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"ttft_ms":           ttftMs,
	}
	if saved != nil {
		donePayload["quiz"] = saved
	}
	writeQuizSSE(w, flusher, "done", donePayload)
}

// DeleteNodeQuiz 删除当前用户的单条节点自测题记录。
func (h *Handler) DeleteNodeQuiz(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	quizID, err3 := uuid.Parse(chi.URLParam(r, "quizId"))
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	if err := h.svc.DeleteNodeQuiz(r.Context(), actorFrom(r), id, nodeID, quizID); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func quizStreamErrorPayload(err error) (string, string) {
	switch {
	case errors.Is(err, llm.ErrReasoningCutoff):
		return "LLM_REASONING_EXHAUSTED", "模型思考内容耗尽输出上限，未生成正文；请重试或调整模型的 reasoning_effort / max_tokens"
	case errors.Is(err, llm.ErrEmptyContent):
		return "LLM_EMPTY_CONTENT", "模型未返回正文内容，请稍后重试或检查模型配置"
	default:
		return "LLM_STREAM_FAILED", "生成自测题失败，请稍后重试"
	}
}

func writeQuizSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(raw))
	flusher.Flush()
}
