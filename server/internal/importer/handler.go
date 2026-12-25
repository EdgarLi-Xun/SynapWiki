package importer

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露文件、URL 与 Git 手动拉取导入接口。
type Handler struct {
	svc *Service
}

// NewHandler 创建导入处理器。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func actorFrom(r *http.Request) space.Actor {
	user, _ := middleware.UserFrom(r.Context())
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

func (h *Handler) ImportFiles(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "无法解析上传文件")
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		files = r.MultipartForm.File["file"]
	}
	if len(files) == 0 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_UPLOAD", "请至少选择一个文件")
		return
	}
	parsed := []ParsedDoc{}
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, maxSingleBytes+1))
		_ = f.Close()
		if err != nil || len(data) > maxSingleBytes {
			continue
		}
		docs, err := ParseFile(fh.Filename, data)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "PARSE_FAILED", err.Error())
			return
		}
		parsed = append(parsed, docs...)
	}
	created, err := h.svc.ImportParsed(r.Context(), actorFrom(r), spaceID, parsed, "import")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(created), "documents": created})
}

func (h *Handler) ImportURL(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	created, err := h.svc.ImportURL(r.Context(), actorFrom(r), spaceID, in.URL)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, created)
}

func (h *Handler) ImportGit(w http.ResponseWriter, r *http.Request) {
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	var in GitImportInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	created, err := h.svc.ImportGit(r.Context(), actorFrom(r), spaceID, in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{"count": len(created), "documents": created})
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrBlockedURL):
		httpx.Error(w, r, http.StatusBadRequest, "BLOCKED_URL", "出于安全限制，仅允许访问公网 http/https 地址")
	case errors.Is(err, doc.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "SPACE_NOT_FOUND", "空间不存在或无权访问")
	case errors.Is(err, doc.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权向该空间导入")
	default:
		slog.Error("import error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_FAILED", "导入失败，请检查文件或地址")
	}
}
