// 本文件实现文档多语言翻译版本查询与克隆，以及基于内存的轻量级在线编辑心跳（Presence）注册表与接口。
package doc

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
)

// TranslationItem 描述同一翻译组下的多语言文档条目。
type TranslationItem struct {
	// ID 文档唯一标识。
	ID     uuid.UUID `json:"id"`
	// Locale 文档语言区域代码（如 zh-CN、en-US、ja-JP）。
	Locale string    `json:"locale"`
	// Title 文档标题。
	Title  string    `json:"title"`
	// Slug 文档 URL 友好标识。
	Slug   string    `json:"slug"`
	// Status 文档状态（如 draft、published 等业务状态值）。
	Status string    `json:"status"`
}

// ListTranslations 查询指定文档所在翻译组的全部多语言关联版本。
func (h *Handler) ListTranslations(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 通过业务服务读取当前文档以校验其存在性与访问权限。
	cur, err := h.svc.Get(r.Context(), actorFrom(r), id)
	// 读取失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 声明当前文档的翻译组 ID（可为空指针）及语言代码变量。
	var (
		groupID *uuid.UUID
		locale  string
	)
	// 查询当前文档所属翻译组 ID 与语言代码（为空时默认回退 'zh-CN'），忽略扫描错误。
	_ = h.svc.rt.Pool().QueryRow(r.Context(), `SELECT translation_group_id, COALESCE(locale, 'zh-CN') FROM documents WHERE id = $1`, cur.ID).Scan(&groupID, &locale)
	// 先将当前文档自身放入多语言版本结果切片。
	items := []TranslationItem{{ID: cur.ID, Locale: locale, Title: cur.Title, Slug: cur.Slug, Status: cur.Status}}
	// 若当前文档已关联翻译组，则继续查询同组下未删除的其他语言版本。
	if groupID != nil {
		// 按语言代码升序读取同组非自身的未删除文档。
		rows, qErr := h.svc.rt.Pool().Query(r.Context(), `
			SELECT id, COALESCE(locale, 'zh-CN'), title, slug, status
			FROM documents
			WHERE translation_group_id = $1 AND deleted_at IS NULL AND id <> $2
			ORDER BY locale ASC
		`, *groupID, cur.ID)
		// 仅在查询成功时遍历结果集，避免单次查询失败影响当前文档自身返回。
		if qErr == nil {
			// 函数退出前关闭结果集游标释放连接资源。
			defer rows.Close()
			// 逐行读取同组其他语言版本的文档摘要。
			for rows.Next() {
				// 保存单行扫描结果。
				var it TranslationItem
				// 扫描成功时追加到返回列表中，失败行自动跳过。
				if rows.Scan(&it.ID, &it.Locale, &it.Title, &it.Slug, &it.Status) == nil {
					items = append(items, it)
				}
			}
		}
	}
	// 返回 200 OK，携带当前语言代码、翻译组 ID 及关联文档条目列表。
	httpx.Data(w, http.StatusOK, map[string]any{"current_locale": locale, "group_id": groupID, "items": items})
}

// CreateTranslation 克隆当前文档为目标语言版本草稿并共享 translation_group_id。
func (h *Handler) CreateTranslation(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析源文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 定义创建翻译版本的请求体载荷。
	var in struct {
		// Locale 目标语言区域代码（必填，去空白后长度需在 1..16 之间）。
		Locale string `json:"locale"`
		// Title 目标语言文档标题（可选，留空时默认使用“原标题 (locale)”）。
		Title  string `json:"title"`
	}
	// 解析 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 去除目标语言代码首尾空白字符。
	loc := strings.TrimSpace(in.Locale)
	// 校验语言代码非空且字节长度不超过 16。
	if loc == "" || len(loc) > 16 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_LOCALE", "目标语言代码无效（如 en-US、ja-JP）")
		return
	}
	// 从请求上下文中提取当前操作者身份信息。
	actor := actorFrom(r)
	// 获取源文档详情并校验当前操作者的访问权限。
	cur, err := h.svc.Get(r.Context(), actor, id)
	// 获取失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 声明源文档已有翻译组 ID 指针。
	var groupID *uuid.UUID
	// 查询源文档当前的 translation_group_id，忽略扫描错误。
	_ = h.svc.rt.Pool().QueryRow(r.Context(), `SELECT translation_group_id FROM documents WHERE id = $1`, cur.ID).Scan(&groupID)
	// 预先生成新的翻译组 UUID。
	gid := uuid.New()
	// 若源文档已有翻译组则复用其组 ID，否则将新组 ID 回写到源文档。
	if groupID != nil {
		gid = *groupID
	} else {
		_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET translation_group_id = $2 WHERE id = $1`, cur.ID, gid)
	}
	// 去除输入标题的首尾空白。
	title := strings.TrimSpace(in.Title)
	// 未指定标题时按“源文档标题 (目标语言)”生成默认标题。
	if title == "" {
		title = cur.Title + " (" + loc + ")"
	}
	// 复用源文档的父节点、类型与 Markdown 内容，在同空间内创建翻译草稿。
	created, err := h.svc.Create(r.Context(), actor, cur.SpaceID, CreateInput{
		ParentID:  cur.ParentID,
		Title:     title,
		DocType:   cur.DocType,
		ContentMd: cur.ContentMd,
	})
	// 创建失败时映射为统一的文档 HTTP 错误响应。
	if err != nil {
		writeDocError(w, r, err)
		return
	}
	// 为新建翻译文档写入目标语言代码及共享的翻译组 ID，忽略执行错误。
	_, _ = h.svc.rt.Pool().Exec(r.Context(), `UPDATE documents SET locale = $2, translation_group_id = $3 WHERE id = $1`, created.ID, loc, gid)
	// 返回 201 Created，携带新建文档详情、目标语言代码及翻译组 ID。
	httpx.Data(w, http.StatusCreated, map[string]any{"document": created, "locale": loc, "group_id": gid})
}

// ActiveEditor 描述当前正在编辑某文档的在线协作者信息。
type ActiveEditor struct {
	// UserID 在线协作者的用户 UUID。
	UserID   uuid.UUID `json:"user_id"`
	// Name 在线协作者的展示名称。
	Name     string    `json:"name"`
	// LastSeen 最近一次收到该协作者心跳的时间戳。
	LastSeen time.Time `json:"last_seen"`
}

// presenceTTL 在线编辑状态的过期时长，超过 45 秒未收到心跳则视为离线。
const presenceTTL = 45 * time.Second

// presenceRegistry 维护各文档在线编辑协作者的内存注册表。
type presenceRegistry struct {
	// mu 保护 rooms 映射并发读写的互斥锁。
	mu    sync.Mutex
	// rooms 以文档 ID 为外层键、用户 ID 为内层键存储各文档的活跃编辑者状态。
	rooms map[uuid.UUID]map[uuid.UUID]ActiveEditor
}

// docPresence 进程级共享的文档在线编辑状态注册表实例。
var docPresence = &presenceRegistry{rooms: map[uuid.UUID]map[uuid.UUID]ActiveEditor{}}

// Heartbeat 更新文档在线编辑状态，清理过期成员并返回除当前用户外的活跃编辑者列表。
func (p *presenceRegistry) Heartbeat(docID, userID uuid.UUID, name string, now time.Time) []ActiveEditor {
	// 加锁保护内存注册表的并发安全。
	p.mu.Lock()
	// 函数退出时自动释放互斥锁。
	defer p.mu.Unlock()
	// 若房间表尚未初始化或文档数量超过 4096 上限，则重置映射以限制内存占用。
	if p.rooms == nil || len(p.rooms) > 4096 {
		p.rooms = map[uuid.UUID]map[uuid.UUID]ActiveEditor{}
	}
	// 读取当前文档对应的在线编辑者房间。
	room := p.rooms[docID]
	// 房间尚不存在时创建并登记到 rooms 中。
	if room == nil {
		room = map[uuid.UUID]ActiveEditor{}
		p.rooms[docID] = room
	}
	// 遍历房间内的编辑者，剔除心跳已超过 presenceTTL 的离线成员。
	for uid, ed := range room {
		if now.Sub(ed.LastSeen) > presenceTTL {
			delete(room, uid)
		}
	}
	// 写入或刷新当前用户在该文档房间中的最新心跳记录。
	room[userID] = ActiveEditor{UserID: userID, Name: name, LastSeen: now}
	// 收集除当前用户以外的其他在线编辑者列表。
	others := []ActiveEditor{}
	for uid, ed := range room {
		if uid != userID {
			others = append(others, ed)
		}
	}
	// 返回其他活跃协作者切片。
	return others
}

// Presence 处理轻量编辑在线心跳（45s TTL，内存零落库），返回当前文档的其他活跃编辑者。
func (h *Handler) Presence(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析文档 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// 文档标识格式非法时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "文档标识无效")
		return
	}
	// 先校验文档存在性及当前操作者的访问权限。
	if _, err := h.svc.Get(r.Context(), actorFrom(r), id); err != nil {
		writeDocError(w, r, err)
		return
	}
	// 从请求上下文中提取当前登录用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 优先使用上下文中的用户展示名。
	displayName := strings.TrimSpace(user.DisplayName)
	// 若上下文缺少展示名且数据库连接池可用，则回查用户表获取展示名或用户名，忽略错误。
	if displayName == "" && h.svc.rt != nil && h.svc.rt.Pool() != nil {
		_ = h.svc.rt.Pool().QueryRow(r.Context(), `SELECT COALESCE(NULLIF(display_name,''), username) FROM users WHERE id = $1`, user.ID).Scan(&displayName)
	}
	// 若仍为空则回退使用上下文中的用户名。
	if displayName == "" {
		displayName = strings.TrimSpace(user.Username)
	}
	// 若仍为空则截取用户 UUID 的前 8 位作为兜底展示名。
	if displayName == "" {
		displayName = user.ID.String()[:8]
	}
	// 上报当前用户心跳并获取同文档下的其他活跃协作者列表。
	others := docPresence.Heartbeat(id, user.ID, displayName, time.Now())
	// 返回 200 OK 及活跃协作者列表。
	httpx.Data(w, http.StatusOK, map[string]any{"active_editors": others})
}
