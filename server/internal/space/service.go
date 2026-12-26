// service.go 实现空间与成员管理的核心业务逻辑、参数校验、数据库查询及事务处理。

package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

// 空间业务层哨兵错误定义。
var (
	// ErrNotFound 表示空间不存在或当前用户无权访问该空间。
	ErrNotFound = errors.New("space not found")
	// ErrForbidden 表示当前用户无权执行目标空间操作。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示输入的空间参数或成员参数不合法。
	ErrInvalid = errors.New("invalid space")
	// ErrConflict 表示空间标识或成员记录发生唯一约束冲突。
	ErrConflict = errors.New("space conflict")
	// ErrOwnerProtected 表示尝试移除或降级受保护的空间拥有者。
	ErrOwnerProtected = errors.New("space owner protected")
	// ErrMemberNotFound 表示指定的空间成员关系不存在。
	ErrMemberNotFound = errors.New("space member not found")
	// ErrUserNotFound 表示添加成员时引用的目标用户不存在。
	ErrUserNotFound = errors.New("user not found")
)

// CanRemoveMember 校验是否允许移除目标空间成员（禁止移除空间拥有者）。
func CanRemoveMember(sp Space, targetUserID uuid.UUID) error {
	// 拒绝空 UUID 作为目标成员标识。
	if targetUserID == uuid.Nil {
		return ErrInvalid
	}
	// 保护空间拥有者，禁止将其从成员中移除。
	if targetUserID == sp.OwnerID {
		return ErrOwnerProtected
	}
	// 校验通过，允许移除该成员。
	return nil
}

// CanUpdateMemberRole 校验是否允许调整目标空间成员角色（禁止降级空间拥有者）。
func CanUpdateMemberRole(sp Space, targetUserID uuid.UUID, newRole string) error {
	// 拒绝空 UUID 或非法的成员角色枚举值。
	if targetUserID == uuid.Nil || !isValidMemberRole(newRole) {
		return ErrInvalid
	}
	// 禁止将空间拥有者调整为非管理员角色。
	if targetUserID == sp.OwnerID && newRole != RoleAdmin {
		return ErrOwnerProtected
	}
	// 校验通过，允许更新该成员角色。
	return nil
}

// isValidVisibility 检查空间可见性取值是否在允许集合内。
func isValidVisibility(v string) bool {
	// 仅接受 private、internal、link 和 public 四种可见性。
	return v == VisPrivate || v == VisInternal || v == VisLink || v == VisPublic
}

// isValidDefaultView 检查空间默认视图类型是否合法。
func isValidDefaultView(v string) bool {
	// 仅接受 rfc、tech_doc、faq、blog 和 roadmap 五种预设视图。
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog" || v == "roadmap"
}

// isValidMemberRole 检查团队空间成员角色是否合法。
func isValidMemberRole(v string) bool {
	// 仅接受 admin、editor 和 viewer 三种成员角色。
	return v == RoleAdmin || v == RoleEditor || v == RoleViewer
}

// Service 处理空间与成员。
type Service struct {
	// rt 提供数据库连接池与 sqlc 查询器等运行时依赖。
	rt *runtime.Runtime
}

// NewService 创建空间服务。
func NewService(rt *runtime.Runtime) *Service {
	// 保存运行时引用并返回服务实例。
	return &Service{rt: rt}
}

// q 返回绑定当前连接池的 sqlc 查询接口。
func (s *Service) q() *dbgen.Queries {
	// 从运行时获取默认查询器。
	return s.rt.Queries()
}

// PublicSpace 是对外返回的空间信息。
type PublicSpace struct {
	// ID 是空间的唯一标识（UUID）。
	ID uuid.UUID `json:"id"`
	// Slug 是空间的 URL 友好唯一短标识。
	Slug string `json:"slug"`
	// Name 是空间的显示名称。
	Name string `json:"name"`
	// Description 是空间简介，为空时序列化为 null。
	Description *string `json:"description"`
	// SpaceType 是空间类型，取值为 personal 或 team。
	SpaceType string `json:"space_type"`
	// DefaultView 是空间默认视图，取值为 rfc、tech_doc、faq、blog 或 roadmap。
	DefaultView string `json:"default_view"`
	// Visibility 是空间可见性，取值为 private、internal、link 或 public。
	Visibility string `json:"visibility"`
	// OwnerID 是空间拥有者的用户标识（UUID）。
	OwnerID uuid.UUID `json:"owner_id"`
	// Settings 是空间扩展配置 JSON 对象，为空时默认返回 `{}`。
	Settings json.RawMessage `json:"settings"`
	// CanManage 表示当前用户是否可以修改空间设置或删除团队空间。
	CanManage bool `json:"can_manage"`
	// CanManageMembers 表示当前用户是否可以管理团队空间成员。
	CanManageMembers bool `json:"can_manage_members"`
	// CanWrite 表示当前用户是否可以在该空间创建或修改文档。
	CanWrite bool `json:"can_write"`
}

// SpaceMember 是团队空间成员信息。
type SpaceMember struct {
	// SpaceID 是所属空间的唯一标识（UUID）。
	SpaceID uuid.UUID `json:"space_id"`
	// UserID 是成员用户的唯一标识（UUID）。
	UserID uuid.UUID `json:"user_id"`
	// Role 是成员在该空间内的角色，取值为 admin、editor 或 viewer。
	Role string `json:"role"`
	// JoinedAt 是成员加入空间的时间戳。
	JoinedAt time.Time `json:"joined_at"`
	// Username 是成员的登录用户名。
	Username string `json:"username"`
	// DisplayName 是成员的显示名称。
	DisplayName string `json:"display_name"`
	// Email 是成员的电子邮箱。
	Email string `json:"email"`
	// IsOwner 标识该成员是否为空间拥有者。
	IsOwner bool `json:"is_owner"`
}

// CandidateUser 是可添加到团队空间的候选用户基础信息。
type CandidateUser struct {
	// ID 是候选用户的唯一标识（UUID）。
	ID uuid.UUID `json:"id"`
	// Username 是候选用户的登录用户名。
	Username string `json:"username"`
	// DisplayName 是候选用户的显示名称。
	DisplayName string `json:"display_name"`
	// Email 是候选用户的电子邮箱。
	Email string `json:"email"`
	// GlobalRole 是候选用户的全局角色。
	GlobalRole string `json:"global_role"`
}

// UpdateMemberInput 是更新成员角色的请求。
type UpdateMemberInput struct {
	// Role 是目标新角色，取值为 admin、editor 或 viewer。
	Role string `json:"role"`
}

// GroupedSpaces 按个人/团队分组返回空间。
type GroupedSpaces struct {
	// Personal 是当前用户的个人空间列表。
	Personal []PublicSpace `json:"personal"`
	// Team 是当前用户可见的团队空间列表。
	Team []PublicSpace `json:"team"`
}

// CreateInput 是创建团队空间的请求。
type CreateInput struct {
	// Name 是团队空间名称（必填，自动去除首尾空白）。
	Name string `json:"name"`
	// Slug 是团队空间唯一短标识（必填，自动去除首尾空白）。
	Slug string `json:"slug"`
	// Description 是空间描述，留空或纯空白时存为 NULL。
	Description string `json:"description"`
	// Visibility 是可见性设置，留空时默认使用 private。
	Visibility string `json:"visibility"`
	// DefaultView 是默认视图类型，留空时默认使用 tech_doc。
	DefaultView string `json:"default_view"`
}

// UpdateInput 是更新空间设置的请求。
type UpdateInput struct {
	// Name 是待更新的空间名称；为 nil 或仅空白时保持原值。
	Name *string `json:"name"`
	// Description 是待更新的空间描述；非 nil 时按去空白结果更新（空串转 NULL）。
	Description *string `json:"description"`
	// DefaultView 是待更新的默认视图；为 nil 或空串时保持原值。
	DefaultView *string `json:"default_view"`
	// Visibility 是待更新的可见性；为 nil 或空串时保持原值。
	Visibility *string `json:"visibility"`
	// Settings 是待更新的扩展配置 JSON；长度大于 0 时校验合法性并覆盖原配置。
	Settings json.RawMessage `json:"settings"`
}

// MemberInput 是添加成员请求。
type MemberInput struct {
	// UserID 是要加入团队空间的用户标识（必填且不能为 Nil）。
	UserID uuid.UUID `json:"user_id"`
	// Role 是成员角色，留空时默认赋予 editor。
	Role string `json:"role"`
}

// List 返回当前用户可见空间。
func (s *Service) List(ctx context.Context, actor Actor) (GroupedSpaces, error) {
	// 查询当前用户（按管理员标志放行可见团队空间）可见的全部空间记录。
	rows, err := s.q().ListVisibleSpaces(ctx, dbgen.ListVisibleSpacesParams{
		UserID:  actor.ID,                      // 当前登录用户 ID
		IsAdmin: actor.GlobalRole == RoleAdmin, // 标识是否为全局管理员
	})
	// 查询失败时直接返回空分组与错误。
	if err != nil {
		return GroupedSpaces{}, err
	}
	// 初始化当前用户在各空间中的成员角色映射，供后续计算权限位。
	memberships := map[uuid.UUID]*Membership{}
	// 查询当前用户全部空间成员关系记录。
	memberRows, err := s.rt.Pool().Query(ctx, `SELECT space_id, role FROM space_members WHERE user_id = $1`, actor.ID)
	// 查询失败时返回错误。
	if err != nil {
		return GroupedSpaces{}, err
	}
	// 确保函数返回前关闭数据库结果集。
	defer memberRows.Close()
	// 逐行扫描成员关系并写入映射表。
	for memberRows.Next() {
		// 声明当前行的空间 ID 与成员角色。
		var spaceID uuid.UUID
		var role string
		// 扫描字段失败时立即中止并返回错误。
		if err := memberRows.Scan(&spaceID, &role); err != nil {
			return GroupedSpaces{}, err
		}
		// 按空间 ID 存储对应的成员角色快照。
		memberships[spaceID] = &Membership{Role: role}
	}
	// 检查结果集遍历过程中是否发生底层读取错误。
	if err := memberRows.Err(); err != nil {
		return GroupedSpaces{}, err
	}

	// 初始化空的个人与团队切片，避免 JSON 序列化为 null。
	out := GroupedSpaces{Personal: []PublicSpace{}, Team: []PublicSpace{}}
	// 遍历可见空间并按空间类型分组，同时附带权限标志。
	for _, row := range rows {
		// 转换为对外空间结构并计算管理/成员管理/写入权限位。
		item := toPublicSpaceWithAccess(row, actor, memberships[row.ID])
		// 个人空间归入 Personal 分组。
		if row.SpaceType == TypePersonal {
			out.Personal = append(out.Personal, item)
			continue
		}
		// 其余团队空间归入 Team 分组。
		out.Team = append(out.Team, item)
	}
	// 返回分组完成的空间列表。
	return out, nil
}

// Create 创建团队空间并同事务加入创建者为管理员。
func (s *Service) Create(ctx context.Context, actor Actor, input CreateInput) (PublicSpace, error) {
	// 去除名称与短标识首尾空白字符。
	name := strings.TrimSpace(input.Name)
	slug := strings.TrimSpace(input.Slug)
	// 名称或短标识为空时拒绝创建。
	if name == "" || slug == "" {
		return PublicSpace{}, ErrInvalid
	}
	// 读取可见性配置，缺省时默认为私有空间。
	visibility := input.Visibility
	if visibility == "" {
		visibility = VisPrivate
	}
	// 校验可见性取值是否合法。
	if !isValidVisibility(visibility) {
		return PublicSpace{}, ErrInvalid
	}
	// 读取默认视图配置，缺省时默认为 tech_doc。
	view := input.DefaultView
	if view == "" {
		view = "tech_doc"
	}
	// 校验默认视图取值是否合法。
	if !isValidDefaultView(view) {
		return PublicSpace{}, ErrInvalid
	}
	// 开启数据库事务，确保创建空间与添加创建者成员原子执行。
	tx, err := s.rt.Pool().Begin(ctx)
	// 开启事务失败时直接返回错误。
	if err != nil {
		return PublicSpace{}, err
	}
	// 确保未提交退出时回滚事务（已提交时 Rollback 为空操作）。
	defer tx.Rollback(ctx)
	// 获取绑定到当前事务的 sqlc 查询器。
	q := s.q().WithTx(tx)

	// 插入团队空间记录，初始扩展配置为空 JSON 对象。
	space, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        slug,                          // 空间唯一短标识
		Name:        name,                          // 空间显示名称
		Description: textOrNull(input.Description), // 空间简介（空串转 NULL）
		SpaceType:   TypeTeam,                      // 固定创建为团队空间
		DefaultView: view,                          // 空间默认视图
		Visibility:  visibility,                    // 空间可见性
		OwnerID:     actor.ID,                      // 以创建者作为空间拥有者
		Settings:    []byte(`{}`),                  // 默认空扩展配置 JSON
	})
	// 插入失败时识别唯一约束冲突错误并映射为 ErrConflict。
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return PublicSpace{}, ErrConflict
		}
		return PublicSpace{}, err
	}
	// 将创建者以 admin 角色写入空间成员表。
	if _, err := q.AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: space.ID,  // 新建空间 ID
		UserID:  actor.ID,  // 创建者用户 ID
		Role:    RoleAdmin, // 赋予管理员角色
	}); err != nil {
		return PublicSpace{}, err
	}
	// 提交事务使空间与初始成员关系同时生效。
	if err := tx.Commit(ctx); err != nil {
		return PublicSpace{}, err
	}
	// 返回带权限标志的新建团队空间信息。
	return toPublicSpaceWithAccess(space, actor, &Membership{Role: RoleAdmin}), nil
}

// Update 更新空间设置。
func (s *Service) Update(ctx context.Context, actor Actor, spaceID uuid.UUID, input UpdateInput) (PublicSpace, error) {
	// 加载目标空间与当前用户成员关系，并自动校验访问权限。
	current, member, err := s.load(ctx, actor, spaceID)
	// 加载或访问鉴权失败时直接返回。
	if err != nil {
		return PublicSpace{}, err
	}
	// 校验当前用户是否具备管理该空间的权限。
	if !CanManage(actor, toAccessSpace(current), member) {
		return PublicSpace{}, ErrForbidden
	}
	// 默认沿用原空间名称；仅当传入非空白新名称时覆盖。
	name := current.Name
	if input.Name != nil && strings.TrimSpace(*input.Name) != "" {
		name = strings.TrimSpace(*input.Name)
	}
	// 默认沿用原描述；指针非 nil 时更新（空串或空白转 NULL）。
	description := current.Description
	if input.Description != nil {
		description = textOrNull(*input.Description)
	}
	// 默认沿用原默认视图；传入非空新值时校验合法性并覆盖。
	view := current.DefaultView
	if input.DefaultView != nil && *input.DefaultView != "" {
		if !isValidDefaultView(*input.DefaultView) {
			return PublicSpace{}, ErrInvalid
		}
		view = *input.DefaultView
	}
	// 默认沿用原可见性；传入非空新值时校验合法性并覆盖。
	visibility := current.Visibility
	if input.Visibility != nil && *input.Visibility != "" {
		if !isValidVisibility(*input.Visibility) {
			return PublicSpace{}, ErrInvalid
		}
		visibility = *input.Visibility
	}
	// 默认沿用原扩展配置；传入非空字节切片时校验 JSON 合法性并覆盖。
	settings := current.Settings
	if len(input.Settings) > 0 {
		if !json.Valid(input.Settings) {
			return PublicSpace{}, ErrInvalid
		}
		settings = input.Settings
	}
	// 执行更新并将新字段持久化到数据库。
	updated, err := s.q().UpdateSpace(ctx, dbgen.UpdateSpaceParams{
		ID:          current.ID,  // 目标空间 ID
		Name:        name,        // 更新后名称
		Description: description, // 更新后简介
		DefaultView: view,        // 更新后默认视图
		Visibility:  visibility,  // 更新后可见性
		Settings:    settings,    // 更新后扩展配置
	})
	// 更新失败时透传数据库错误。
	if err != nil {
		return PublicSpace{}, err
	}
	// 返回带权限标志的更新后空间详情。
	return toPublicSpaceWithAccess(updated, actor, member), nil
}

// Delete 永久删除团队空间及其级联数据（禁止删除个人空间，需要空间管理权限或全局管理员权限）。
func (s *Service) Delete(ctx context.Context, actor Actor, spaceID uuid.UUID) (PublicSpace, error) {
	// 加载目标空间与成员关系并完成基础访问鉴权。
	current, member, err := s.load(ctx, actor, spaceID)
	// 不存在或无权访问时直接返回错误。
	if err != nil {
		return PublicSpace{}, err
	}
	// 严禁删除个人空间。
	if current.SpaceType == TypePersonal {
		return PublicSpace{}, ErrForbidden
	}
	// 校验当前用户是否具备管理（删除）该团队空间的权限。
	if !CanManage(actor, toAccessSpace(current), member) {
		return PublicSpace{}, ErrForbidden
	}
	// 删除前先构造空间快照信息，供调用方记录审计日志。
	info := toPublicSpaceWithAccess(current, actor, member)
	// 执行限定 space_type = 'team' 的物理删除（关联数据由数据库外键级联清理）。
	if _, err := s.rt.Pool().Exec(ctx, `DELETE FROM spaces WHERE id = $1 AND space_type = 'team'`, spaceID); err != nil {
		return PublicSpace{}, err
	}
	// 返回被删除空间的快照信息。
	return info, nil
}

// ListMembers 返回可访问空间的成员列表，严守个人空间隔离。
func (s *Service) ListMembers(ctx context.Context, actor Actor, spaceID uuid.UUID) ([]SpaceMember, error) {
	// 通过 load 确认空间存在且当前用户有权访问（个人空间仅所有者可通过）。
	current, _, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return nil, err
	}
	// 查询空间关联的成员及用户基础资料。
	rows, err := s.q().ListSpaceMembers(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	// 预分配与结果集等容的切片。
	out := make([]SpaceMember, 0, len(rows))
	// 遍历成员行并组装对外成员结构，标记空间拥有者。
	for _, row := range rows {
		out = append(out, SpaceMember{
			SpaceID:     row.SpaceID,                   // 空间 ID
			UserID:      row.UserID,                    // 成员用户 ID
			Role:        row.Role,                      // 空间内角色
			JoinedAt:    row.JoinedAt.Time,             // 加入时间
			Username:    row.Username,                  // 登录名
			DisplayName: row.DisplayName,               // 显示名
			Email:       row.Email,                     // 邮箱
			IsOwner:     row.UserID == current.OwnerID, // 是否为空间拥有者
		})
	}
	// 返回空间成员列表。
	return out, nil
}

// ListCandidateUsers 返回尚未加入目标团队空间的候选用户（仅限可管理成员者调用）。
func (s *Service) ListCandidateUsers(ctx context.Context, actor Actor, spaceID uuid.UUID) ([]CandidateUser, error) {
	// 加载目标空间与当前用户成员关系并完成访问鉴权。
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return nil, err
	}
	// 个人空间不支持成员管理，拒绝查询候选用户。
	if current.SpaceType == TypePersonal {
		return nil, ErrForbidden
	}
	// 仅允许拥有成员管理权限的用户获取候选用户列表。
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return nil, ErrForbidden
	}
	// 查询尚未存在于该空间 space_members 表中的所有用户，并按显示名和用户名排序。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT u.id, u.username, u.display_name, u.email, u.global_role
		FROM users u
		WHERE NOT EXISTS (
			SELECT 1 FROM space_members m
			WHERE m.space_id = $1 AND m.user_id = u.id
		)
		ORDER BY u.display_name, u.username
	`, spaceID)
	// 查询失败时返回错误。
	if err != nil {
		return nil, err
	}
	// 确保返回前释放数据库游标。
	defer rows.Close()

	// 初始化空切片避免序列化为 null。
	out := []CandidateUser{}
	// 逐行扫描候选用户基础信息并追加到结果切片。
	for rows.Next() {
		var item CandidateUser
		// 扫描字段失败时立即返回错误。
		if err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.Email, &item.GlobalRole); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	// 返回候选用户列表及迭代期间可能出现的错误。
	return out, rows.Err()
}

// AddMember 向团队空间添加成员。
func (s *Service) AddMember(ctx context.Context, actor Actor, spaceID uuid.UUID, input MemberInput) error {
	// 加载目标空间与当前用户成员关系并完成访问鉴权。
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	// 个人空间禁止添加成员。
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	// 校验当前用户是否具备管理团队成员的权限。
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	// 拒绝空用户 ID。
	if input.UserID == uuid.Nil {
		return ErrInvalid
	}
	// 去除角色字符串首尾空白，缺省时默认为 editor。
	role := strings.TrimSpace(input.Role)
	if role == "" {
		role = RoleEditor
	}
	// 校验成员角色取值是否合法。
	if !isValidMemberRole(role) {
		return ErrInvalid
	}
	// 插入新的空间成员记录。
	_, err = s.q().AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: spaceID,      // 目标空间 ID
		UserID:  input.UserID, // 待添加用户 ID
		Role:    role,         // 赋予的空间角色
	})
	// 将常见数据库约束错误映射为业务哨兵错误。
	if err != nil {
		// 提取错误信息文本用于匹配冲突类型。
		msg := err.Error()
		// 成员已存在时返回冲突错误。
		if strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique") {
			return ErrConflict
		}
		// 外键违例（含 PostgreSQL 错误码 23503）表示目标用户不存在。
		if strings.Contains(msg, "foreign key") || strings.Contains(msg, "23503") {
			return ErrUserNotFound
		}
	}
	// 成功时返回 nil，其他错误原样透传。
	return err
}

// UpdateMemberRole 调整团队空间成员角色（禁止降级空间拥有者）。
func (s *Service) UpdateMemberRole(ctx context.Context, actor Actor, spaceID, userID uuid.UUID, input UpdateMemberInput) error {
	// 加载目标空间与当前用户成员关系并完成访问鉴权。
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	// 个人空间不支持成员角色变更。
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	// 校验当前用户是否具备管理团队成员的权限。
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	// 去除角色字符串首尾空白。
	role := strings.TrimSpace(input.Role)
	// 校验目标用户 ID、角色合法性以及空间拥有者保护规则。
	if err := CanUpdateMemberRole(toAccessSpace(current), userID, role); err != nil {
		return err
	}
	// 更新指定成员在该团队空间中的角色。
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE space_members
		SET role = $3
		WHERE space_id = $1 AND user_id = $2
	`, spaceID, userID, role)
	// 数据库执行失败时直接返回错误。
	if err != nil {
		return err
	}
	// 未命中任何记录时返回成员不存在错误。
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	// 更新成功返回 nil。
	return nil
}

// RemoveMember 从团队空间移除成员（禁止移除空间拥有者）。
func (s *Service) RemoveMember(ctx context.Context, actor Actor, spaceID, userID uuid.UUID) error {
	// 加载目标空间与当前用户成员关系并完成访问鉴权。
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	// 个人空间不支持移除成员。
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	// 校验当前用户是否具备管理团队成员的权限。
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	// 校验目标用户 ID 并确保不移除空间拥有者。
	if err := CanRemoveMember(toAccessSpace(current), userID); err != nil {
		return err
	}
	// 删除指定的团队空间成员记录。
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM space_members
		WHERE space_id = $1 AND user_id = $2
	`, spaceID, userID)
	// 数据库执行失败时直接返回错误。
	if err != nil {
		return err
	}
	// 未删除任何记录时返回成员不存在错误。
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	// 移除成功返回 nil。
	return nil
}

// ResolveAccess 返回当前用户可访问的空间及成员角色。
func (s *Service) ResolveAccess(ctx context.Context, actor Actor, spaceID uuid.UUID) (dbgen.Space, *Membership, error) {
	// 复用内部 load 方法完成空间读取、成员查询及访问权限校验。
	return s.load(ctx, actor, spaceID)
}

// load 读取空间记录与当前用户成员关系，并在无权访问时统一返回 ErrNotFound。
func (s *Service) load(ctx context.Context, actor Actor, spaceID uuid.UUID) (dbgen.Space, *Membership, error) {
	// 按空间 ID 查询空间记录。
	current, err := s.q().GetSpaceByID(ctx, spaceID)
	if err != nil {
		// 空间不存在时映射为 ErrNotFound。
		if errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Space{}, nil, ErrNotFound
		}
		// 其他数据库错误原样透传。
		return dbgen.Space{}, nil, err
	}
	// 声明当前用户的成员关系快照（非成员保持为 nil）。
	var member *Membership
	// 查询当前用户在该空间内的成员记录。
	row, err := s.q().GetSpaceMember(ctx, dbgen.GetSpaceMemberParams{SpaceID: spaceID, UserID: actor.ID})
	if err == nil {
		// 存在成员记录时提取角色构建快照。
		member = &Membership{Role: row.Role}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		// 非“未找到”的数据库异常直接返回。
		return dbgen.Space{}, nil, err
	}
	// 校验读取权限；无权访问时统一返回 ErrNotFound 避免泄露空间存在性。
	if !CanAccess(actor, toAccessSpace(current), member) {
		return dbgen.Space{}, nil, ErrNotFound
	}
	// 返回空间记录与可选成员关系。
	return current, member, nil
}

// toAccessSpace 将数据库空间实体转换为鉴权模块所需的精简 Space 结构。
func toAccessSpace(sp dbgen.Space) Space {
	// 仅复制鉴权判定需要的标识、类型、可见性与拥有者字段。
	return Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}
}

// toPublicSpaceWithAccess 转换空间基础信息并附带当前操作者的权限标志。
func toPublicSpaceWithAccess(sp dbgen.Space, actor Actor, member *Membership) PublicSpace {
	// 先构造不含权限标志的基础对外空间对象。
	item := toPublicSpace(sp)
	// 提取鉴权所需字段，避免重复构造。
	accessSpace := toAccessSpace(sp)
	// 计算当前用户是否可管理空间设置。
	item.CanManage = CanManage(actor, accessSpace, member)
	// 计算当前用户是否可管理团队成员。
	item.CanManageMembers = CanManageMembers(actor, accessSpace, member)
	// 计算当前用户是否可创建或修改文档。
	item.CanWrite = CanWrite(actor, accessSpace, member)
	// 返回填充权限位后的空间对象。
	return item
}

// toPublicSpace 将数据库空间实体转换为基础对外响应结构。
func toPublicSpace(sp dbgen.Space) PublicSpace {
	// 将可空文本描述转换为 *string（NULL 保持为 nil）。
	var description *string
	if sp.Description.Valid {
		description = &sp.Description.String
	}
	// 复制扩展配置 JSON；为空时兜底为空对象 `{}`。
	settings := json.RawMessage(sp.Settings)
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	// 组装并返回对外空间结构体。
	return PublicSpace{
		ID:          sp.ID,          // 空间 ID
		Slug:        sp.Slug,        // 空间短标识
		Name:        sp.Name,        // 空间名称
		Description: description,    // 空间简介指针
		SpaceType:   sp.SpaceType,   // 空间类型
		DefaultView: sp.DefaultView, // 默认视图
		Visibility:  sp.Visibility,  // 可见性
		OwnerID:     sp.OwnerID,     // 拥有者用户 ID
		Settings:    settings,       // 扩展配置 JSON
	}
}

// textOrNull 将字符串去除首尾空白后转换为 pgtype.Text，空串返回无效 NULL 值。
func textOrNull(value string) pgtype.Text {
	// 去除输入首尾空白。
	value = strings.TrimSpace(value)
	// 空字符串视为数据库 NULL。
	if value == "" {
		return pgtype.Text{}
	}
	// 非空字符串返回有效的文本值。
	return pgtype.Text{String: value, Valid: true}
}

// ParseID 解析路径中的 UUID。
func ParseID(raw string) (uuid.UUID, error) {
	// 调用 uuid.Parse 校验并解析字符串标识。
	id, err := uuid.Parse(raw)
	// 解析失败时返回统一的错误提示。
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid id")
	}
	// 返回解析成功的 UUID。
	return id, nil
}
