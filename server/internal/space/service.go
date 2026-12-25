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

var (
	ErrNotFound       = errors.New("space not found")
	ErrForbidden      = errors.New("forbidden")
	ErrInvalid        = errors.New("invalid space")
	ErrConflict       = errors.New("space conflict")
	ErrOwnerProtected = errors.New("space owner protected")
	ErrMemberNotFound = errors.New("space member not found")
	ErrUserNotFound   = errors.New("user not found")
)

// CanRemoveMember 校验是否允许移除目标空间成员（禁止移除空间拥有者）。
func CanRemoveMember(sp Space, targetUserID uuid.UUID) error {
	if targetUserID == uuid.Nil {
		return ErrInvalid
	}
	if targetUserID == sp.OwnerID {
		return ErrOwnerProtected
	}
	return nil
}

// CanUpdateMemberRole 校验是否允许调整目标空间成员角色（禁止降级空间拥有者）。
func CanUpdateMemberRole(sp Space, targetUserID uuid.UUID, newRole string) error {
	if targetUserID == uuid.Nil || !isValidMemberRole(newRole) {
		return ErrInvalid
	}
	if targetUserID == sp.OwnerID && newRole != RoleAdmin {
		return ErrOwnerProtected
	}
	return nil
}

func isValidVisibility(v string) bool {
	return v == VisPrivate || v == VisInternal || v == VisLink || v == VisPublic
}

func isValidDefaultView(v string) bool {
	return v == "rfc" || v == "tech_doc" || v == "faq" || v == "blog" || v == "roadmap"
}

func isValidMemberRole(v string) bool {
	return v == RoleAdmin || v == RoleEditor || v == RoleViewer
}

// Service 处理空间与成员。
type Service struct {
	rt *runtime.Runtime
}

// NewService 创建空间服务。
func NewService(rt *runtime.Runtime) *Service {
	return &Service{rt: rt}
}

func (s *Service) q() *dbgen.Queries {
	return s.rt.Queries()
}

// PublicSpace 是对外返回的空间信息。
type PublicSpace struct {
	ID               uuid.UUID       `json:"id"`
	Slug             string          `json:"slug"`
	Name             string          `json:"name"`
	Description      *string         `json:"description"`
	SpaceType        string          `json:"space_type"`
	DefaultView      string          `json:"default_view"`
	Visibility       string          `json:"visibility"`
	OwnerID          uuid.UUID       `json:"owner_id"`
	Settings         json.RawMessage `json:"settings"`
	CanManage        bool            `json:"can_manage"`
	CanManageMembers bool            `json:"can_manage_members"`
	CanWrite         bool            `json:"can_write"`
}

// SpaceMember 是团队空间成员信息。
type SpaceMember struct {
	SpaceID     uuid.UUID `json:"space_id"`
	UserID      uuid.UUID `json:"user_id"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	IsOwner     bool      `json:"is_owner"`
}

// CandidateUser 是可添加到团队空间的候选用户基础信息。
type CandidateUser struct {
	ID          uuid.UUID `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	GlobalRole  string    `json:"global_role"`
}

// UpdateMemberInput 是更新成员角色的请求。
type UpdateMemberInput struct {
	Role string `json:"role"`
}

// GroupedSpaces 按个人/团队分组返回空间。
type GroupedSpaces struct {
	Personal []PublicSpace `json:"personal"`
	Team     []PublicSpace `json:"team"`
}

// CreateInput 是创建团队空间的请求。
type CreateInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	DefaultView string `json:"default_view"`
}

// UpdateInput 是更新空间设置的请求。
type UpdateInput struct {
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	DefaultView *string         `json:"default_view"`
	Visibility  *string         `json:"visibility"`
	Settings    json.RawMessage `json:"settings"`
}

// MemberInput 是添加成员请求。
type MemberInput struct {
	UserID uuid.UUID `json:"user_id"`
	Role   string    `json:"role"`
}

// List 返回当前用户可见空间。
func (s *Service) List(ctx context.Context, actor Actor) (GroupedSpaces, error) {
	rows, err := s.q().ListVisibleSpaces(ctx, dbgen.ListVisibleSpacesParams{
		UserID:  actor.ID,
		IsAdmin: actor.GlobalRole == RoleAdmin,
	})
	if err != nil {
		return GroupedSpaces{}, err
	}
	memberships := map[uuid.UUID]*Membership{}
	memberRows, err := s.rt.Pool().Query(ctx, `SELECT space_id, role FROM space_members WHERE user_id = $1`, actor.ID)
	if err != nil {
		return GroupedSpaces{}, err
	}
	defer memberRows.Close()
	for memberRows.Next() {
		var spaceID uuid.UUID
		var role string
		if err := memberRows.Scan(&spaceID, &role); err != nil {
			return GroupedSpaces{}, err
		}
		memberships[spaceID] = &Membership{Role: role}
	}
	if err := memberRows.Err(); err != nil {
		return GroupedSpaces{}, err
	}

	out := GroupedSpaces{Personal: []PublicSpace{}, Team: []PublicSpace{}}
	for _, row := range rows {
		item := toPublicSpaceWithAccess(row, actor, memberships[row.ID])
		if row.SpaceType == TypePersonal {
			out.Personal = append(out.Personal, item)
			continue
		}
		out.Team = append(out.Team, item)
	}
	return out, nil
}

// Create 创建团队空间并同事务加入创建者为管理员。
func (s *Service) Create(ctx context.Context, actor Actor, input CreateInput) (PublicSpace, error) {
	name := strings.TrimSpace(input.Name)
	slug := strings.TrimSpace(input.Slug)
	if name == "" || slug == "" {
		return PublicSpace{}, ErrInvalid
	}
	visibility := input.Visibility
	if visibility == "" {
		visibility = VisPrivate
	}
	if !isValidVisibility(visibility) {
		return PublicSpace{}, ErrInvalid
	}
	view := input.DefaultView
	if view == "" {
		view = "tech_doc"
	}
	if !isValidDefaultView(view) {
		return PublicSpace{}, ErrInvalid
	}
	tx, err := s.rt.Pool().Begin(ctx)
	if err != nil {
		return PublicSpace{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q().WithTx(tx)

	space, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        slug,
		Name:        name,
		Description: textOrNull(input.Description),
		SpaceType:   TypeTeam,
		DefaultView: view,
		Visibility:  visibility,
		OwnerID:     actor.ID,
		Settings:    []byte(`{}`),
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return PublicSpace{}, ErrConflict
		}
		return PublicSpace{}, err
	}
	if _, err := q.AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: space.ID,
		UserID:  actor.ID,
		Role:    RoleAdmin,
	}); err != nil {
		return PublicSpace{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PublicSpace{}, err
	}
	return toPublicSpaceWithAccess(space, actor, &Membership{Role: RoleAdmin}), nil
}

// Update 更新空间设置。
func (s *Service) Update(ctx context.Context, actor Actor, spaceID uuid.UUID, input UpdateInput) (PublicSpace, error) {
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return PublicSpace{}, err
	}
	if !CanManage(actor, toAccessSpace(current), member) {
		return PublicSpace{}, ErrForbidden
	}
	name := current.Name
	if input.Name != nil && strings.TrimSpace(*input.Name) != "" {
		name = strings.TrimSpace(*input.Name)
	}
	description := current.Description
	if input.Description != nil {
		description = textOrNull(*input.Description)
	}
	view := current.DefaultView
	if input.DefaultView != nil && *input.DefaultView != "" {
		if !isValidDefaultView(*input.DefaultView) {
			return PublicSpace{}, ErrInvalid
		}
		view = *input.DefaultView
	}
	visibility := current.Visibility
	if input.Visibility != nil && *input.Visibility != "" {
		if !isValidVisibility(*input.Visibility) {
			return PublicSpace{}, ErrInvalid
		}
		visibility = *input.Visibility
	}
	settings := current.Settings
	if len(input.Settings) > 0 {
		if !json.Valid(input.Settings) {
			return PublicSpace{}, ErrInvalid
		}
		settings = input.Settings
	}
	updated, err := s.q().UpdateSpace(ctx, dbgen.UpdateSpaceParams{
		ID:          current.ID,
		Name:        name,
		Description: description,
		DefaultView: view,
		Visibility:  visibility,
		Settings:    settings,
	})
	if err != nil {
		return PublicSpace{}, err
	}
	return toPublicSpaceWithAccess(updated, actor, member), nil
}

// ListMembers 返回可访问空间的成员列表，严守个人空间隔离。
func (s *Service) ListMembers(ctx context.Context, actor Actor, spaceID uuid.UUID) ([]SpaceMember, error) {
	current, _, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return nil, err
	}
	rows, err := s.q().ListSpaceMembers(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	out := make([]SpaceMember, 0, len(rows))
	for _, row := range rows {
		out = append(out, SpaceMember{
			SpaceID:     row.SpaceID,
			UserID:      row.UserID,
			Role:        row.Role,
			JoinedAt:    row.JoinedAt.Time,
			Username:    row.Username,
			DisplayName: row.DisplayName,
			Email:       row.Email,
			IsOwner:     row.UserID == current.OwnerID,
		})
	}
	return out, nil
}

// ListCandidateUsers 返回尚未加入目标团队空间的候选用户（仅限可管理成员者调用）。
func (s *Service) ListCandidateUsers(ctx context.Context, actor Actor, spaceID uuid.UUID) ([]CandidateUser, error) {
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return nil, err
	}
	if current.SpaceType == TypePersonal {
		return nil, ErrForbidden
	}
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return nil, ErrForbidden
	}
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT u.id, u.username, u.display_name, u.email, u.global_role
		FROM users u
		WHERE NOT EXISTS (
			SELECT 1 FROM space_members m
			WHERE m.space_id = $1 AND m.user_id = u.id
		)
		ORDER BY u.display_name, u.username
	`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CandidateUser{}
	for rows.Next() {
		var item CandidateUser
		if err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.Email, &item.GlobalRole); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// AddMember 向团队空间添加成员。
func (s *Service) AddMember(ctx context.Context, actor Actor, spaceID uuid.UUID, input MemberInput) error {
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	if input.UserID == uuid.Nil {
		return ErrInvalid
	}
	role := strings.TrimSpace(input.Role)
	if role == "" {
		role = RoleEditor
	}
	if !isValidMemberRole(role) {
		return ErrInvalid
	}
	_, err = s.q().AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: spaceID,
		UserID:  input.UserID,
		Role:    role,
	})
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique") {
			return ErrConflict
		}
		if strings.Contains(msg, "foreign key") || strings.Contains(msg, "23503") {
			return ErrUserNotFound
		}
	}
	return err
}

// UpdateMemberRole 调整团队空间成员角色（禁止降级空间拥有者）。
func (s *Service) UpdateMemberRole(ctx context.Context, actor Actor, spaceID, userID uuid.UUID, input UpdateMemberInput) error {
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	role := strings.TrimSpace(input.Role)
	if err := CanUpdateMemberRole(toAccessSpace(current), userID, role); err != nil {
		return err
	}
	tag, err := s.rt.Pool().Exec(ctx, `
		UPDATE space_members
		SET role = $3
		WHERE space_id = $1 AND user_id = $2
	`, spaceID, userID, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	return nil
}

// RemoveMember 从团队空间移除成员（禁止移除空间拥有者）。
func (s *Service) RemoveMember(ctx context.Context, actor Actor, spaceID, userID uuid.UUID) error {
	current, member, err := s.load(ctx, actor, spaceID)
	if err != nil {
		return err
	}
	if current.SpaceType == TypePersonal {
		return ErrForbidden
	}
	if !CanManageMembers(actor, toAccessSpace(current), member) {
		return ErrForbidden
	}
	if err := CanRemoveMember(toAccessSpace(current), userID); err != nil {
		return err
	}
	tag, err := s.rt.Pool().Exec(ctx, `
		DELETE FROM space_members
		WHERE space_id = $1 AND user_id = $2
	`, spaceID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMemberNotFound
	}
	return nil
}

// ResolveAccess 返回当前用户可访问的空间及成员角色。
func (s *Service) ResolveAccess(ctx context.Context, actor Actor, spaceID uuid.UUID) (dbgen.Space, *Membership, error) {
	return s.load(ctx, actor, spaceID)
}

func (s *Service) load(ctx context.Context, actor Actor, spaceID uuid.UUID) (dbgen.Space, *Membership, error) {
	current, err := s.q().GetSpaceByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Space{}, nil, ErrNotFound
		}
		return dbgen.Space{}, nil, err
	}
	var member *Membership
	row, err := s.q().GetSpaceMember(ctx, dbgen.GetSpaceMemberParams{SpaceID: spaceID, UserID: actor.ID})
	if err == nil {
		member = &Membership{Role: row.Role}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return dbgen.Space{}, nil, err
	}
	if !CanAccess(actor, toAccessSpace(current), member) {
		return dbgen.Space{}, nil, ErrNotFound
	}
	return current, member, nil
}

func toAccessSpace(sp dbgen.Space) Space {
	return Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}
}

func toPublicSpaceWithAccess(sp dbgen.Space, actor Actor, member *Membership) PublicSpace {
	item := toPublicSpace(sp)
	accessSpace := toAccessSpace(sp)
	item.CanManage = CanManage(actor, accessSpace, member)
	item.CanManageMembers = CanManageMembers(actor, accessSpace, member)
	item.CanWrite = CanWrite(actor, accessSpace, member)
	return item
}

func toPublicSpace(sp dbgen.Space) PublicSpace {
	var description *string
	if sp.Description.Valid {
		description = &sp.Description.String
	}
	settings := json.RawMessage(sp.Settings)
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	return PublicSpace{
		ID:          sp.ID,
		Slug:        sp.Slug,
		Name:        sp.Name,
		Description: description,
		SpaceType:   sp.SpaceType,
		DefaultView: sp.DefaultView,
		Visibility:  sp.Visibility,
		OwnerID:     sp.OwnerID,
		Settings:    settings,
	}
}

func textOrNull(value string) pgtype.Text {
	value = strings.TrimSpace(value)
	if value == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: value, Valid: true}
}

// ParseID 解析路径中的 UUID。
func ParseID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid id")
	}
	return id, nil
}
