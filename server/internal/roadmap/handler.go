package roadmap

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露路线图与学习打卡 HTTP 接口。
type Handler struct {
	svc    *Service
	models *modelcfg.Service
	llmCli *llm.Client
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) ListBySpace(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	items, err := h.svc.ListBySpace(r.Context(), actorFrom(r), spaceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in struct {
		Title        string `json:"title"`
		Description  string `json:"description"`
		Visibility   string `json:"visibility"`
		IsTeamShared bool   `json:"is_team_shared"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	item, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Title, in.Description, in.Visibility, in.IsTeamShared)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	detail, err := h.svc.GetDetail(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, detail)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var in struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Visibility  *string `json:"visibility"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if err := h.svc.Update(r.Context(), actorFrom(r), id, in.Title, in.Description, in.Visibility); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) CreateStage(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var in struct {
		Title          string   `json:"title"`
		Description    string   `json:"description"`
		SortOrder      int      `json:"sort_order"`
		EstimatedHours *float64 `json:"estimated_hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	st, err := h.svc.CreateStage(r.Context(), actorFrom(r), id, in.Title, in.Description, in.SortOrder, in.EstimatedHours)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, st)
}

func (h *Handler) DeleteStage(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	stageID, err2 := uuid.Parse(chi.URLParam(r, "stageId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	if err := h.svc.DeleteStage(r.Context(), actorFrom(r), id, stageID); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) CreateNode(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var in NodeInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	node, err := h.svc.CreateNode(r.Context(), actorFrom(r), id, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, node)
}

func (h *Handler) DeleteNode(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	if err := h.svc.DeleteNode(r.Context(), actorFrom(r), id, nodeID); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) SetProgress(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if err := h.svc.SetProgress(r.Context(), actorFrom(r), id, nodeID, in.Status); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) ListCheckins(w http.ResponseWriter, r *http.Request) {
	var rmID *uuid.UUID
	if raw := r.URL.Query().Get("roadmap_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
			return
		}
		rmID = &id
	}
	user, _ := middleware.UserFrom(r.Context())
	items, err := h.svc.ListCheckins(r.Context(), user.ID, rmID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

func (h *Handler) CreateCheckin(w http.ResponseWriter, r *http.Request) {
	var in CheckinInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	item, err := h.svc.CreateCheckin(r.Context(), user.ID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, item)
}

// TeamProgress 返回路线图团队共学进度看板。
func (h *Handler) TeamProgress(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	items, err := h.svc.TeamProgress(r.Context(), actorFrom(r), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// Fork 克隆路线图至目标空间。
func (h *Handler) Fork(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	var in struct {
		SpaceID uuid.UUID `json:"space_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	newID, err := h.svc.Fork(r.Context(), actorFrom(r), id, in.SpaceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{"id": newID})
}

// Heatmap 返回近 365 天打卡热力图与连续天数。
func (h *Handler) Heatmap(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	summary, err := h.svc.Heatmap(r.Context(), user.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, summary)
}

// SaveNodePos 持久化 Vue Flow 节点位置。
func (h *Handler) SaveNodePos(w http.ResponseWriter, r *http.Request) {
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	var in struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	if err := h.svc.SaveNodePos(r.Context(), actorFrom(r), id, nodeID, in.X, in.Y); err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// PreviewImportMarkdown 解析 Markdown 路线图并返回预览结果，不写库。
func (h *Handler) PreviewImportMarkdown(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	in, err := readImportInput(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	parsed, err := h.svc.PreviewMarkdownImport(r.Context(), actorFrom(r), spaceID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, parsed)
}

// ImportMarkdown 从粘贴文本或上传的 .md 文件导入结构化学习路线图。
func (h *Handler) ImportMarkdown(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	in, err := readImportInput(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	detail, err := h.svc.ImportMarkdown(r.Context(), actorFrom(r), spaceID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, detail)
}

func readImportInput(r *http.Request) (ImportMarkdownInput, error) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(MaxImportMarkdownBytes + (1 << 20)); err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		file, fh, err := r.FormFile("file")
		if err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if ext != ".md" && ext != ".markdown" && ext != ".txt" {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		raw, err := io.ReadAll(io.LimitReader(file, MaxImportMarkdownBytes+1))
		if err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		if len(raw) > MaxImportMarkdownBytes {
			return ImportMarkdownInput{}, ErrImportTooLarge
		}
		fallback := strings.TrimSpace(r.FormValue("title"))
		if fallback == "" {
			fallback = strings.TrimSuffix(filepath.Base(fh.Filename), filepath.Ext(fh.Filename))
		}
		return ImportMarkdownInput{
			ContentMd:     string(raw),
			FallbackTitle: fallback,
			RangeMode:     r.FormValue("range_mode"),
		}, nil
	}

	var in ImportMarkdownInput
	r.Body = http.MaxBytesReader(nil, r.Body, MaxImportMarkdownBytes+(1<<20))
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return ImportMarkdownInput{}, ErrImportTooLarge
		}
		return ImportMarkdownInput{}, ErrInvalidMarkdown
	}
	if len(in.ContentMd) > MaxImportMarkdownBytes {
		return ImportMarkdownInput{}, ErrImportTooLarge
	}
	return in, nil
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "ROADMAP_NOT_FOUND", "路线图或节点不存在")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权操作该路线图")
	case errors.Is(err, ErrImportTooLarge):
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_TOO_LARGE", "导入内容超出限制（单次最多 2 MB、50 个阶段、500 个节点）")
	case errors.Is(err, ErrInvalidMarkdown):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_MARKDOWN", "无法解析路线图（请上传 .md/.markdown/.txt 文件，并包含至少一个列表或任务节点）")
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ROADMAP", "路线图或打卡参数无效")
	default:
		slog.Error("roadmap error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
