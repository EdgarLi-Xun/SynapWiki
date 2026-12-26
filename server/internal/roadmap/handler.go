// 本文件提供路线图、阶段、节点、学习进度、打卡、自测题可见性、团队共学进度、克隆（Fork）、热力图、节点坐标与 Markdown 导入等 HTTP 接口，以及统一错误映射辅助函数。

package roadmap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/rag/llm"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// Handler 暴露路线图与学习打卡 HTTP 接口。
type Handler struct {
	// svc 路线图核心业务服务依赖。
	svc *Service
	// models 模型配置服务依赖（供 AI 生成等扩展能力使用）。
	models *modelcfg.Service
	// llmCli 大语言模型客户端依赖（供 AI 辅助能力使用）。
	llmCli *llm.Client
	// audit 审计日志记录服务（可为空，通过 SetAudit 注入）。
	audit *audit.Service
	// autoSync 个人路线图变更后自动同步到已绑定团队目标的回调（可为空，通过 SetAutoSync 注入）。
	autoSync func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)
}

// NewHandler 创建处理器。
func NewHandler(svc *Service) *Handler {
	// 封装核心路线图服务并返回处理器实例。
	return &Handler{svc: svc}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用供写操作记录审计事件。
	h.audit = svc
}

// SetAutoSync 注入个人路线图更新后自动推送到已绑定团队目标的回调。
func (h *Handler) SetAutoSync(fn func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID)) {
	// 保存自动同步回调函数引用。
	h.autoSync = fn
}

// actorFrom 从 HTTP 请求上下文中提取当前登录用户并构造空间访问操作者对象。
func actorFrom(r *http.Request) space.Actor {
	// 从认证中间件写入的上下文中读取用户信息（忽略未命中布尔值）。
	user, _ := middleware.UserFrom(r.Context())
	// 将用户 ID 与全局角色封装为 space.Actor 返回。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// ListBySpace 查询指定空间下当前用户可见的路线图列表。
func (h *Handler) ListBySpace(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的空间 ID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间 ID 格式无效时返回 400 错误响应。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 调用服务层查询空间内的路线图列表。
	items, err := h.svc.ListBySpace(r.Context(), actorFrom(r), spaceID)
	// 查询出错时交由 writeErr 映射并返回对应 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回路线图列表数据。
	httpx.Data(w, http.StatusOK, items)
}

// Create 在指定空间下创建新的学习路线图。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的空间 ID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 定义创建路线图请求体结构。
	var in struct {
		// Title 路线图标题。
		Title string `json:"title"`
		// Description 路线图简介说明。
		Description string `json:"description"`
		// Visibility 可见性配置字符串。
		Visibility string `json:"visibility"`
		// IsTeamShared 是否作为团队共享路线图发布。
		IsTeamShared bool `json:"is_team_shared"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层创建路线图记录。
	item, err := h.svc.Create(r.Context(), actorFrom(r), spaceID, in.Title, in.Description, in.Visibility, in.IsTeamShared)
	// 创建失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 201 Created 状态码返回新创建的路线图。
	httpx.Data(w, http.StatusCreated, item)
}

// Get 查询单条路线图的完整详情（含阶段、节点、进度等）。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 调用服务层获取路线图详情。
	detail, err := h.svc.GetDetail(r.Context(), actorFrom(r), id)
	// 获取失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回路线图详情。
	httpx.Data(w, http.StatusOK, detail)
}

// Update 局部更新指定路线图的标题、描述或可见性，并按需触发自动同步。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 定义局部更新请求体，指针为 nil 表示保留原值不修改。
	var in struct {
		// Title 可选的新标题。
		Title *string `json:"title"`
		// Description 可选的新描述。
		Description *string `json:"description"`
		// Visibility 可选的新可见性。
		Visibility *string `json:"visibility"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层执行路线图元数据更新。
	if err := h.svc.Update(r.Context(), actor, id, in.Title, in.Description, in.Visibility); err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则通知已绑定的团队目标执行同步。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Delete 删除指定路线图并记录审计日志。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 调用服务层删除指定路线图。
	if err := h.svc.Delete(r.Context(), actorFrom(r), id); err != nil {
		writeErr(w, r, err)
		return
	}
	// 写入删除学习路线图的成功审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "roadmap.delete",
		ResourceType: "roadmap",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "删除学习路线图",
	})
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// CreateStage 在指定路线图下新增学习阶段，并按需触发自动同步。
func (h *Handler) CreateStage(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 定义创建阶段的请求体结构。
	var in struct {
		// Title 阶段标题。
		Title string `json:"title"`
		// Description 阶段说明。
		Description string `json:"description"`
		// SortOrder 阶段排序序号。
		SortOrder int `json:"sort_order"`
		// EstimatedHours 可选的预计学习耗时（单位：小时）。
		EstimatedHours *float64 `json:"estimated_hours"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层创建阶段记录。
	st, err := h.svc.CreateStage(r.Context(), actor, id, in.Title, in.Description, in.SortOrder, in.EstimatedHours)
	// 创建失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则推送路线图变更。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 以 201 Created 状态码返回新阶段信息。
	httpx.Data(w, http.StatusCreated, st)
}

// UpdateStage 局部更新路线图中的指定阶段，并记录审计日志与触发自动同步。
func (h *Handler) UpdateStage(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与阶段 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	stageID, err2 := uuid.Parse(chi.URLParam(r, "stageId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义接收阶段补丁字段的请求体变量。
	var in StagePatchInput
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层执行阶段更新。
	st, err := h.svc.UpdateStage(r.Context(), actor, id, stageID, in)
	// 更新失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则通知同步。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 写入阶段更新审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "roadmap.stage_update",
		ResourceType: "roadmap_stage",
		ResourceID:   st.ID.String(),
		ResourceName: st.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新路线图阶段 " + st.Title,
	})
	// 以 200 状态码返回更新后的阶段信息。
	httpx.Data(w, http.StatusOK, st)
}

// DeleteStage 删除路线图中的指定阶段，并按需触发自动同步。
func (h *Handler) DeleteStage(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与阶段 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	stageID, err2 := uuid.Parse(chi.URLParam(r, "stageId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层删除指定阶段。
	if err := h.svc.DeleteStage(r.Context(), actor, id, stageID); err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则推送路线图变更。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// CreateNode 在指定路线图下新增学习节点，并按需触发自动同步。
func (h *Handler) CreateNode(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 定义新增节点的请求体变量。
	var in NodeInput
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层创建节点记录。
	node, err := h.svc.CreateNode(r.Context(), actor, id, in)
	// 创建失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则推送路线图变更。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 以 201 Created 状态码返回新创建的节点。
	httpx.Data(w, http.StatusCreated, node)
}

// UpdateNode 局部更新路线图中的指定节点，记录审计日志并按需触发自动同步。
func (h *Handler) UpdateNode(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与节点 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义接收节点补丁字段的请求体变量。
	var in NodePatchInput
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层更新节点信息。
	nv, err := h.svc.UpdateNode(r.Context(), actor, id, nodeID, in)
	// 更新失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则通知同步。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 写入节点更新审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "document",
		Action:       "roadmap.node_update",
		ResourceType: "roadmap_node",
		ResourceID:   nv.ID.String(),
		ResourceName: nv.Title,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新路线图节点 " + nv.Title,
	})
	// 以 200 状态码返回更新后的节点视图。
	httpx.Data(w, http.StatusOK, nv)
}

// DeleteNode 删除路线图中的指定节点，并按需触发自动同步。
func (h *Handler) DeleteNode(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与节点 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 提取当前请求操作者信息。
	actor := actorFrom(r)
	// 调用服务层删除节点记录。
	if err := h.svc.DeleteNode(r.Context(), actor, id, nodeID); err != nil {
		writeErr(w, r, err)
		return
	}
	// 若已注入自动同步回调，则推送路线图变更。
	if h.autoSync != nil {
		h.autoSync(r.Context(), actor, "roadmap", id)
	}
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// SetProgress 更新当前用户在指定路线图节点上的学习状态。
func (h *Handler) SetProgress(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与节点 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义节点学习状态更新请求体。
	var in struct {
		// Status 目标学习状态（如 todo/learning/review/mastered）。
		Status string `json:"status"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层持久化当前用户的节点进度状态。
	if err := h.svc.SetProgress(r.Context(), actorFrom(r), id, nodeID, in.Status); err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// ListCheckins 按可选路线图 ID 与可见范围（scope）查询学习打卡记录。
func (h *Handler) ListCheckins(w http.ResponseWriter, r *http.Request) {
	// 可选的路线图过滤 ID 指针。
	var rmID *uuid.UUID
	// 若查询参数携带 roadmap_id，则解析并校验 UUID 格式。
	if raw := r.URL.Query().Get("roadmap_id"); raw != "" {
		// 解析 roadmap_id 参数。
		id, err := uuid.Parse(raw)
		// 格式无效时返回 400 错误。
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
			return
		}
		// 绑定有效的路线图 ID 过滤指针。
		rmID = &id
	}
	// 读取查询范围参数 scope。
	scope := r.URL.Query().Get("scope")
	// 调用服务层按范围查询打卡记录列表。
	items, err := h.svc.ListCheckinsScoped(r.Context(), actorFrom(r), rmID, scope)
	// 查询失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回打卡记录列表。
	httpx.Data(w, http.StatusOK, items)
}

// UpdateCheckinVisibility 切换本人打卡记录在所属路线图内的可见性（private / roadmap）。
func (h *Handler) UpdateCheckinVisibility(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的打卡记录 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 打卡 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "打卡标识无效")
		return
	}
	// 定义切换可见性请求体结构。
	var in struct {
		// Visibility 目标可见性（private 或 roadmap）。
		Visibility string `json:"visibility"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新打卡记录可见性。
	item, err := h.svc.UpdateCheckinVisibility(r.Context(), actorFrom(r), id, in.Visibility)
	// 更新失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回更新后的打卡记录。
	httpx.Data(w, http.StatusOK, item)
}

// UpdateNodeQuizVisibility 切换本人节点自测题在所属路线图内的可见性（private / roadmap）。
func (h *Handler) UpdateNodeQuizVisibility(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID、节点 ID 与自测题 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	quizID, err3 := uuid.Parse(chi.URLParam(r, "quizId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil || err3 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义切换自测题可见性请求体结构。
	var in struct {
		// Visibility 目标可见性（private 或 roadmap）。
		Visibility string `json:"visibility"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层更新自测题可见性。
	item, err := h.svc.UpdateNodeQuizVisibility(r.Context(), actorFrom(r), id, nodeID, quizID, in.Visibility)
	// 更新失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回更新后的自测题记录。
	httpx.Data(w, http.StatusOK, item)
}

// CreateCheckin 为当前登录用户新增一条学习打卡记录。
func (h *Handler) CreateCheckin(w http.ResponseWriter, r *http.Request) {
	// 定义打卡创建请求体变量。
	var in CheckinInput
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 从请求上下文读取当前用户信息（忽略未命中布尔值）。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层以当前用户身份写入打卡记录。
	item, err := h.svc.CreateCheckin(r.Context(), user.ID, in)
	// 写入失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 201 Created 状态码返回新创建的打卡记录。
	httpx.Data(w, http.StatusCreated, item)
}

// TeamProgress 返回路线图团队共学进度看板。
func (h *Handler) TeamProgress(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 调用服务层汇总路线图下各成员学习进度。
	items, err := h.svc.TeamProgress(r.Context(), actorFrom(r), id)
	// 查询失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回团队成员进度列表。
	httpx.Data(w, http.StatusOK, items)
}

// Fork 克隆路线图至目标空间。
func (h *Handler) Fork(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的源路线图 ID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 路线图 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路线图标识无效")
		return
	}
	// 定义克隆目标空间请求体结构。
	var in struct {
		// SpaceID 克隆后的路线图要落入的目标空间 ID。
		SpaceID uuid.UUID `json:"space_id"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层克隆路线图及其阶段和节点到目标空间。
	newID, err := h.svc.Fork(r.Context(), actorFrom(r), id, in.SpaceID)
	// 克隆失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 201 Created 状态码返回新克隆路线图 ID。
	httpx.Data(w, http.StatusCreated, map[string]any{"id": newID})
}

// Heatmap 返回近 365 天打卡热力图与连续天数。
func (h *Handler) Heatmap(w http.ResponseWriter, r *http.Request) {
	// 从请求上下文读取当前登录用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 调用服务层聚合近 365 天打卡统计与连续天数。
	summary, err := h.svc.Heatmap(r.Context(), user.ID)
	// 聚合失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回热力图汇总对象。
	httpx.Data(w, http.StatusOK, summary)
}

// SaveNodePos 持久化 Vue Flow 节点位置。
func (h *Handler) SaveNodePos(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的路线图 ID 与节点 ID。
	id, err1 := uuid.Parse(chi.URLParam(r, "id"))
	nodeID, err2 := uuid.Parse(chi.URLParam(r, "nodeId"))
	// 任一 ID 格式无效时返回 400 错误。
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "标识无效")
		return
	}
	// 定义节点画布坐标请求体结构。
	var in struct {
		// X 节点在画布上的横坐标。
		X float64 `json:"x"`
		// Y 节点在画布上的纵坐标。
		Y float64 `json:"y"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层保存节点拖拽坐标。
	if err := h.svc.SaveNodePos(r.Context(), actorFrom(r), id, nodeID, in.X, in.Y); err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回操作成功标志。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// PreviewImportMarkdown 解析 Markdown 路线图并返回预览结果，不写库。
func (h *Handler) PreviewImportMarkdown(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 ID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从 multipart 上传或 JSON 请求体中读取 Markdown 导入参数。
	in, err := readImportInput(r)
	// 读取或校验失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 调用服务层解析并返回预览结构（不写入数据库）。
	parsed, err := h.svc.PreviewMarkdownImport(r.Context(), actorFrom(r), spaceID, in)
	// 预览解析失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 200 状态码返回解析预览结果。
	httpx.Data(w, http.StatusOK, parsed)
}

// ImportMarkdown 从粘贴文本或上传的 .md 文件导入结构化学习路线图。
func (h *Handler) ImportMarkdown(w http.ResponseWriter, r *http.Request) {
	// 解析路径参数中的目标空间 ID。
	spaceID, err := uuid.Parse(chi.URLParam(r, "id"))
	// 空间 ID 无效时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "空间标识无效")
		return
	}
	// 从 multipart 上传或 JSON 请求体中读取 Markdown 导入参数。
	in, err := readImportInput(r)
	// 读取或校验失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 调用服务层执行导入并返回落库后的路线图详情。
	detail, err := h.svc.ImportMarkdown(r.Context(), actorFrom(r), spaceID, in)
	// 导入失败时映射并返回 HTTP 错误。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 以 201 Created 状态码返回新导入的路线图详情。
	httpx.Data(w, http.StatusCreated, detail)
}

// readImportInput 兼容 multipart/form-data 文件上传和 application/json 两种方式读取 Markdown 导入入参，并限制内容体积。
func readImportInput(r *http.Request) (ImportMarkdownInput, error) {
	// 读取并小写化 Content-Type 请求头用于判断传输格式。
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	// 处理 multipart/form-data 文件上传分支。
	if strings.HasPrefix(ct, "multipart/form-data") {
		// 解析表单数据，内存上限为导入最大字节数加 1 MiB 额外开销。
		if err := r.ParseMultipartForm(MaxImportMarkdownBytes + (1 << 20)); err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		// 读取字段名为 file 的上传文件及其元数据。
		file, fh, err := r.FormFile("file")
		// 未找到文件或打开失败时返回 ErrInvalidMarkdown。
		if err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		// 确保函数退出前关闭上传文件句柄。
		defer file.Close()
		// 提取并小写化文件名扩展名。
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		// 仅允许 .md、.markdown 或 .txt 文本格式。
		if ext != ".md" && ext != ".markdown" && ext != ".txt" {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		// 最多读取 MaxImportMarkdownBytes+1 字节以检测是否超限。
		raw, err := io.ReadAll(io.LimitReader(file, MaxImportMarkdownBytes+1))
		// 读取文件内容失败时返回 ErrInvalidMarkdown。
		if err != nil {
			return ImportMarkdownInput{}, ErrInvalidMarkdown
		}
		// 文件字节数超出上限时返回 ErrImportTooLarge。
		if len(raw) > MaxImportMarkdownBytes {
			return ImportMarkdownInput{}, ErrImportTooLarge
		}
		// 优先取表单 title 字段并去除首尾空白作为兜底标题。
		fallback := strings.TrimSpace(r.FormValue("title"))
		// 表单未提供标题时使用上传文件去除扩展名后的基本名作为兜底标题。
		if fallback == "" {
			fallback = strings.TrimSuffix(filepath.Base(fh.Filename), filepath.Ext(fh.Filename))
		}
		// 返回封装好的 Markdown 导入参数。
		return ImportMarkdownInput{
			ContentMd:     string(raw),
			FallbackTitle: fallback,
			RangeMode:     r.FormValue("range_mode"),
		}, nil
	}

	// 处理 JSON 请求体分支。
	var in ImportMarkdownInput
	// 使用 MaxBytesReader 限制请求体总大小，上限为最大内容字节数加 1 MiB 封装开销。
	r.Body = http.MaxBytesReader(nil, r.Body, MaxImportMarkdownBytes+(1<<20))
	// 解码 JSON 请求体到导入参数结构。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// 判断是否因超过请求体字节上限导致的解码失败。
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return ImportMarkdownInput{}, ErrImportTooLarge
		}
		// 其他 JSON 解码错误统一映射为 ErrInvalidMarkdown。
		return ImportMarkdownInput{}, ErrInvalidMarkdown
	}
	// 再次校验 Markdown 正文长度是否超过允许上限。
	if len(in.ContentMd) > MaxImportMarkdownBytes {
		return ImportMarkdownInput{}, ErrImportTooLarge
	}
	// 返回解析得到的导入参数。
	return in, nil
}

// writeErr 将路线图、文档与空间领域的哨兵错误或结构化错误映射为标准 HTTP 错误响应。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 优先检查是否为敏感凭证扫描拦截错误。
	var scanErr *doc.SecretScanError
	if errors.As(err, &scanErr) {
		// 返回 409 Conflict 并附带扫描明细，暂缓同步或发布。
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "检测到疑似敏感凭证或私密连接串，已暂缓同步/发布", scanErr.Result)
		return
	}
	// 按业务错误类型分支映射 HTTP 状态码与业务错误码。
	switch {
	// 同步目标已被独立修改导致冲突。
	case errors.Is(err, ErrSyncConflict):
		httpx.Error(w, r, http.StatusConflict, "SYNC_CONFLICT", "目标内容自上次同步后已被独立修改，请确认是否覆盖")
	// 路线图、节点、关联文档或空间不存在。
	case errors.Is(err, ErrNotFound), errors.Is(err, doc.ErrNotFound), errors.Is(err, space.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "ROADMAP_NOT_FOUND", "路线图、节点或笔记不存在")
	// 操作者无权访问或修改路线图/同步目标。
	case errors.Is(err, ErrForbidden), errors.Is(err, doc.ErrForbidden), errors.Is(err, space.ErrForbidden):
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权操作该路线图或同步目标")
	// Markdown 导入内容超过大小或数量限制。
	case errors.Is(err, ErrImportTooLarge):
		httpx.Error(w, r, http.StatusBadRequest, "IMPORT_TOO_LARGE", "导入内容超出限制（单次最多 2 MB、50 个阶段、500 个节点）")
	// Markdown 文件格式或结构无法解析。
	case errors.Is(err, ErrInvalidMarkdown):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_MARKDOWN", "无法解析路线图（请上传 .md/.markdown/.txt 文件，并包含至少一个列表或任务节点）")
	// 路线图或打卡参数校验不通过。
	case errors.Is(err, ErrInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ROADMAP", "路线图或打卡参数无效")
	// 未预期内部错误：记录结构化错误日志（含请求 ID）并返回通用 500 响应。
	default:
		slog.Error("roadmap error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
