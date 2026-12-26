// 文件说明：定义按任务场景与知识库空间配置的模型路由规则、数据访问服务及 HTTP 管理接口。

package modelcfg

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
)

// validTaskTypes 定义允许配置自定义模型路由的任务场景白名单。
var validTaskTypes = map[string]bool{
	// chat 普通对话问答任务。
	"chat": true,
	// deep_synthesis 深度综合分析任务。
	"deep_synthesis": true,
	// assist 写作与编辑辅助任务。
	"assist": true,
	// ocr 图像文字识别任务。
	"ocr": true,
	// embedding 文本向量嵌入任务。
	"embedding": true,
	// rerank 检索结果重排任务。
	"rerank": true,
}

// ModelRoute 描述按任务场景与可选空间指定的模型路由与降级链。
type ModelRoute struct {
	// ID 路由规则主键 UUID。
	ID uuid.UUID `json:"id"`
	// TaskType 适用的任务类型标识（合法取值见 validTaskTypes）。
	TaskType string `json:"task_type"`
	// SpaceID 作用域空间 UUID；为 nil 表示全局默认路由。
	SpaceID *uuid.UUID `json:"space_id"`
	// PrimaryModelID 首选主模型配置 UUID。
	PrimaryModelID uuid.UUID `json:"primary_model_id"`
	// FallbackModelID 可选降级备选模型配置 UUID；为 nil 表示不配置备选模型。
	FallbackModelID *uuid.UUID `json:"fallback_model_id"`
	// UpdatedAt 路由规则最后更新时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListRoutes 查询全部自定义模型路由规则，按任务类型升序排列且全局规则优先。
func (s *Service) ListRoutes(ctx context.Context) ([]ModelRoute, error) {
	// 执行 SQL 查询全部路由记录，同一任务下将 space_id 为 NULL 的全局规则排在前面。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, task_type, space_id, primary_model_id, fallback_model_id, updated_at
		FROM model_routes ORDER BY task_type ASC, space_id NULLS FIRST
	`)
	// 查询失败时直接向上返回数据库错误。
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭结果集释放数据库连接。
	defer rows.Close()
	// 初始化非 nil 切片，保证无数据时 JSON 序列化为 [] 而非 null。
	out := []ModelRoute{}
	// 逐行扫描查询结果并追加到输出切片。
	for rows.Next() {
		// 声明单条路由规则接收变量。
		var mr ModelRoute
		// 将当前行各列按查询顺序扫描进 ModelRoute 字段。
		if err := rows.Scan(&mr.ID, &mr.TaskType, &mr.SpaceID, &mr.PrimaryModelID, &mr.FallbackModelID, &mr.UpdatedAt); err != nil {
			// 任一行扫描失败时立即终止并返回错误。
			return nil, err
		}
		// 追加解析完成的路由记录。
		out = append(out, mr)
	}
	// 返回结果切片及遍历过程中可能出现的迭代错误。
	return out, rows.Err()
}

// UpsertRoute 新增或按 (task_type, space_id) 覆盖模型路由规则。
func (s *Service) UpsertRoute(ctx context.Context, taskType string, spaceID *uuid.UUID, primaryID uuid.UUID, fallbackID *uuid.UUID) (ModelRoute, error) {
	// 将任务类型去除首尾空白并转为小写便于规范化校验。
	tt := strings.ToLower(strings.TrimSpace(taskType))
	// 校验任务类型是否在白名单内且主模型标识非空 UUID。
	if !validTaskTypes[tt] || primaryID == uuid.Nil {
		// 任一参数非法时返回统一的 ErrInvalid 错误。
		return ModelRoute{}, ErrInvalid
	}
	// 将指向零值 UUID 的备选模型指针归一化为 nil，避免写入无效外键。
	if fallbackID != nil && *fallbackID == uuid.Nil {
		fallbackID = nil
	}
	// 声明返回变量承接写入后的完整路由记录。
	var mr ModelRoute
	// 执行 upsert，利用 COALESCE 处理 space_id 为 NULL 时的唯一冲突键。
	err := s.rt.Pool().QueryRow(ctx, `
		INSERT INTO model_routes (task_type, space_id, primary_model_id, fallback_model_id, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (task_type, COALESCE(space_id, '00000000-0000-0000-0000-000000000000'::uuid))
		DO UPDATE SET primary_model_id = EXCLUDED.primary_model_id, fallback_model_id = EXCLUDED.fallback_model_id, updated_at = now()
		RETURNING id, task_type, space_id, primary_model_id, fallback_model_id, updated_at
	`, tt, spaceID, primaryID, fallbackID).Scan(&mr.ID, &mr.TaskType, &mr.SpaceID, &mr.PrimaryModelID, &mr.FallbackModelID, &mr.UpdatedAt)
	// 返回写入后的路由规则及可能的数据库错误。
	return mr, err
}

// ResolveForTask 查询指定任务与可选空间对应的主/备模型（优先空间级，回退全局级）。
func (s *Service) ResolveForTask(ctx context.Context, taskType string, spaceID *uuid.UUID) (*ModelRoute, error) {
	// 规范化任务类型字符串。
	tt := strings.ToLower(strings.TrimSpace(taskType))
	// 任务类型非法或运行时/连接池未就绪时直接视为未配置路由。
	if !validTaskTypes[tt] || s.rt == nil || s.rt.Pool() == nil {
		return nil, nil
	}
	// 声明目标路由记录。
	var mr ModelRoute
	// 同时匹配目标空间与全局记录，通过 NULLS LAST 确保空间级规则优先于全局默认规则。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id, task_type, space_id, primary_model_id, fallback_model_id, updated_at
		FROM model_routes
		WHERE task_type = $1 AND (space_id = $2 OR space_id IS NULL)
		ORDER BY space_id NULLS LAST
		LIMIT 1
	`, tt, spaceID).Scan(&mr.ID, &mr.TaskType, &mr.SpaceID, &mr.PrimaryModelID, &mr.FallbackModelID, &mr.UpdatedAt)
	// 未命中记录或查询异常时均返回 (nil, nil)，由调用方回退到默认模型逻辑。
	if err != nil {
		return nil, nil
	}
	// 返回命中的路由规则指针。
	return &mr, nil
}

// DeleteRoute 按主键删除一条自定义模型路由规则。
func (s *Service) DeleteRoute(ctx context.Context, id uuid.UUID) error {
	// 执行 DELETE 语句删除指定 ID 的路由记录。
	tag, err := s.rt.Pool().Exec(ctx, `DELETE FROM model_routes WHERE id = $1`, id)
	// 数据库执行失败时直接返回原始错误。
	if err != nil {
		return err
	}
	// 受影响行数为 0 说明目标路由不存在，返回 ErrNotFound。
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	// 删除成功返回 nil。
	return nil
}

// ListRoutes 返回全部自定义模型路由规则。
func (h *Handler) ListRoutes(w http.ResponseWriter, r *http.Request) {
	// 调用服务层读取所有路由规则。
	items, err := h.svc.ListRoutes(r.Context())
	// 失败时交由统一错误响应函数处理。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 HTTP 200 与路由规则列表。
	httpx.Data(w, http.StatusOK, items)
}

// UpsertRoute 新增或覆盖指定任务/空间的模型路由规则（Admin）。
func (h *Handler) UpsertRoute(w http.ResponseWriter, r *http.Request) {
	// 定义请求体结构体解析路由配置参数。
	var in struct {
		// TaskType 任务类型标识。
		TaskType string `json:"task_type"`
		// SpaceID 可选知识库空间 UUID，为空表示全局规则。
		SpaceID *uuid.UUID `json:"space_id"`
		// PrimaryModelID 主模型配置 UUID。
		PrimaryModelID uuid.UUID `json:"primary_model_id"`
		// FallbackModelID 可选备选降级模型配置 UUID。
		FallbackModelID *uuid.UUID `json:"fallback_model_id"`
	}
	// 从请求体解码 JSON 参数。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 INVALID_JSON 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用服务层执行路由新增或覆盖写入。
	mr, err := h.svc.UpsertRoute(r.Context(), in.TaskType, in.SpaceID, in.PrimaryModelID, in.FallbackModelID)
	// 处理写入失败分支。
	if err != nil {
		// 参数校验不通过时返回路由专用的 400 INVALID_ROUTE 错误码。
		if errors.Is(err, ErrInvalid) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_ROUTE", "任务类型或主模型标识无效")
			return
		}
		// 其余错误交由统一错误映射函数输出。
		writeErr(w, r, err)
		return
	}
	// 记录模型路由变更审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "model",
		Action:       "model_route.upsert",
		ResourceType: "model_route",
		ResourceID:   mr.ID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "配置模型路由 " + mr.TaskType,
	})
	// 返回 HTTP 200 与生效后的路由规则对象。
	httpx.Data(w, http.StatusOK, mr)
}

// DeleteRoute 删除自定义模型路由规则（Admin）。
func (h *Handler) DeleteRoute(w http.ResponseWriter, r *http.Request) {
	// 从路径参数提取并解析路由 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 标识格式无效时返回 400 INVALID_ID 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "路由标识无效")
		return
	}
	// 调用服务层删除指定路由规则。
	if err := h.svc.DeleteRoute(r.Context(), id); err != nil {
		// 删除失败时交由统一错误映射函数处理。
		writeErr(w, r, err)
		return
	}
	// 返回 HTTP 200 与成功确认标记。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}
