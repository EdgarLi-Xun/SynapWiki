package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
)

var (
	ErrNotFound  = errors.New("space not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid space")
)

// Service 处理空间与成员。
type Service struct {
	q *dbgen.Queries
}

// NewService 创建空间服务。
func NewService(q *dbgen.Queries) *Service {
	return &Service{q: q}
}

// PublicSpace 是对外返回的空间信息。
type PublicSpace struct {
	ID          uuid.UUID       `json:"id"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description *string         `json:"description"`
	SpaceType   string          `json:"space_type"`
	DefaultView string          `json:"default_view"`
	Visibility  string          `json:"visibility"`
	OwnerID     uuid.UUID       `json:"owner_id"`
	Settings    json.RawMessage `json:"settings"`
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
	rows, err := s.q.ListVisibleSpaces(ctx, dbgen.ListVisibleSpacesParams{
		UserID:  actor.ID,
		IsAdmin: actor.GlobalRole == RoleAdmin,
	})
	if err != nil {
		return GroupedSpaces{}, err
	}
	out := GroupedSpaces{Personal: []PublicSpace{}, Team: []PublicSpace{}}
	for _, row := range rows {
		item := toPublicSpace(row)
		if row.SpaceType == TypePersonal {
			out.Personal = append(out.Personal, item)
			continue
		}
		out.Team = append(out.Team, item)
	}
	return out, nil
}

// Create 创建团队空间。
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
	view := input.DefaultView
	if view == "" {
		view = "tech_doc"
	}
	space, err := s.q.CreateSpace(ctx, dbgen.CreateSpaceParams{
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
		return PublicSpace{}, err
	}
	if _, err := s.q.AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: space.ID,
		UserID:  actor.ID,
		Role:    RoleAdmin,
	}); err != nil {
		return PublicSpace{}, err
	}
	return toPublicSpace(space), nil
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
		view = *input.DefaultView
	}
	visibility := current.Visibility
	if input.Visibility != nil && *input.Visibility != "" {
		visibility = *input.Visibility
	}
	settings := current.Settings
	if len(input.Settings) > 0 {
		settings = input.Settings
	}
	updated, err := s.q.UpdateSpace(ctx, dbgen.UpdateSpaceParams{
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
	return toPublicSpace(updated), nil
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
	role := input.Role
	if role == "" {
		role = RoleEditor
	}
	_, err = s.q.AddSpaceMember(ctx, dbgen.AddSpaceMemberParams{
		SpaceID: spaceID,
		UserID:  input.UserID,
		Role:    role,
	})
	return err
}

// RemoveMember 从团队空间移除成员。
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
	return s.q.RemoveSpaceMember(ctx, dbgen.RemoveSpaceMemberParams{SpaceID: spaceID, UserID: userID})
}

func (s *Service) load(ctx context.Context, actor Actor, spaceID uuid.UUID) (dbgen.Space, *Membership, error) {
	current, err := s.q.GetSpaceByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dbgen.Space{}, nil, ErrNotFound
		}
		return dbgen.Space{}, nil, err
	}
	var member *Membership
	row, err := s.q.GetSpaceMember(ctx, dbgen.GetSpaceMemberParams{SpaceID: spaceID, UserID: actor.ID})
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
