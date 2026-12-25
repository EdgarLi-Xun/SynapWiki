package space

import "github.com/google/uuid"

const (
	TypePersonal = "personal"
	TypeTeam     = "team"

	VisPrivate  = "private"
	VisInternal = "internal"
	VisLink     = "link"
	VisPublic   = "public"

	RoleAdmin  = "admin"
	RoleEditor = "editor"
	RoleViewer = "viewer"
)

// Actor 是当前登录用户的权限快照。
type Actor struct {
	ID         uuid.UUID
	GlobalRole string
}

// Space 是鉴权所需的空间字段。
type Space struct {
	ID         uuid.UUID
	SpaceType  string
	Visibility string
	OwnerID    uuid.UUID
}

// Membership 是团队空间成员关系；个人空间应为空。
type Membership struct {
	Role string
}

// CanAccess 判断用户能否读取空间。个人空间仅所有者可见，Admin 也不能越权。
func CanAccess(actor Actor, sp Space, member *Membership) bool {
	if sp.SpaceType == TypePersonal {
		return actor.ID == sp.OwnerID
	}
	if sp.OwnerID == actor.ID {
		return true
	}
	if member != nil {
		return true
	}
	if actor.GlobalRole == RoleAdmin {
		return true
	}
	return sp.Visibility == VisInternal || sp.Visibility == VisPublic
}

// CanManage 判断用户能否修改空间设置。
func CanManage(actor Actor, sp Space, member *Membership) bool {
	if sp.SpaceType == TypePersonal {
		return actor.ID == sp.OwnerID
	}
	if sp.OwnerID == actor.ID || actor.GlobalRole == RoleAdmin {
		return true
	}
	return member != nil && member.Role == RoleAdmin
}

// CanManageMembers 判断用户能否增删团队空间成员。
func CanManageMembers(actor Actor, sp Space, member *Membership) bool {
	if sp.SpaceType == TypePersonal {
		return false
	}
	return CanManage(actor, sp, member)
}

// CanWrite 判断用户能否在空间内创建或修改文档。
func CanWrite(actor Actor, sp Space, member *Membership) bool {
	if !CanAccess(actor, sp, member) {
		return false
	}
	if sp.SpaceType == TypePersonal {
		return actor.ID == sp.OwnerID
	}
	if sp.OwnerID == actor.ID || actor.GlobalRole == RoleAdmin {
		return true
	}
	return member != nil && member.Role != RoleViewer
}
