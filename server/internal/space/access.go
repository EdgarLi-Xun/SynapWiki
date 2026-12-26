// Package space 提供空间访问控制、成员权限校验以及空间与成员管理的 HTTP 接口和业务服务。
package space

import "github.com/google/uuid"

// 空间类型、可见性与角色常量定义。
const (
	// TypePersonal 表示个人空间，仅所有者本人可访问和修改。
	TypePersonal = "personal"
	// TypeTeam 表示团队空间，支持成员协作和基于角色的访问控制。
	TypeTeam = "team"

	// VisPrivate 表示私有空间，仅所有者、成员或全局管理员可见。
	VisPrivate = "private"
	// VisInternal 表示内部空间，所有已登录用户可见。
	VisInternal = "internal"
	// VisLink 表示仅持链接可访问的空间（在列表/鉴权中不默认对所有人开放）。
	VisLink = "link"
	// VisPublic 表示公开空间，所有用户可见。
	VisPublic = "public"

	// RoleAdmin 表示空间管理员或全局管理员角色，拥有最高管理权限。
	RoleAdmin = "admin"
	// RoleEditor 表示编辑者角色，可在空间内创建和修改文档。
	RoleEditor = "editor"
	// RoleViewer 表示只读成员角色，仅可查看空间内容。
	RoleViewer = "viewer"
)

// Actor 是当前登录用户的权限快照。
type Actor struct {
	// ID 是当前用户的唯一标识（UUID）。
	ID uuid.UUID
	// GlobalRole 是用户的全局角色（如 admin、editor、viewer）。
	GlobalRole string
}

// Space 是鉴权所需的空间字段。
type Space struct {
	// ID 是空间的唯一标识（UUID）。
	ID uuid.UUID
	// SpaceType 是空间类型，取值为 personal 或 team。
	SpaceType string
	// Visibility 是空间可见性，取值为 private、internal、link 或 public。
	Visibility string
	// OwnerID 是空间拥有者的用户标识（UUID）。
	OwnerID uuid.UUID
}

// Membership 是团队空间成员关系；个人空间应为空。
type Membership struct {
	// Role 是用户在该团队空间中的角色，取值为 admin、editor 或 viewer。
	Role string
}

// CanAccess 判断用户能否读取空间。个人空间仅所有者可见，Admin 也不能越权。
func CanAccess(actor Actor, sp Space, member *Membership) bool {
	// 个人空间严格隔离，仅允许空间所有者本人访问。
	if sp.SpaceType == TypePersonal {
		// 校验当前用户标识是否与空间所有者一致。
		return actor.ID == sp.OwnerID
	}
	// 团队空间所有者默认拥有访问权限。
	if sp.OwnerID == actor.ID {
		return true
	}
	// 团队空间的正式成员无论何种角色均可访问。
	if member != nil {
		return true
	}
	// 全局管理员可访问任意团队空间。
	if actor.GlobalRole == RoleAdmin {
		return true
	}
	// 非成员的普通用户仅可访问内部或公开可见的团队空间。
	return sp.Visibility == VisInternal || sp.Visibility == VisPublic
}

// CanManage 判断用户能否修改空间设置。
func CanManage(actor Actor, sp Space, member *Membership) bool {
	// 个人空间仅允许所有者本人管理。
	if sp.SpaceType == TypePersonal {
		// 比较当前用户与空间所有者的标识。
		return actor.ID == sp.OwnerID
	}
	// 团队空间的所有者或全局管理员拥有管理权限。
	if sp.OwnerID == actor.ID || actor.GlobalRole == RoleAdmin {
		return true
	}
	// 其余情况仅当用户为该团队空间成员且角色为 admin 时允许管理。
	return member != nil && member.Role == RoleAdmin
}

// CanManageMembers 判断用户能否增删团队空间成员。
func CanManageMembers(actor Actor, sp Space, member *Membership) bool {
	// 个人空间不支持成员管理，直接拒绝。
	if sp.SpaceType == TypePersonal {
		return false
	}
	// 团队空间的成员管理权限与空间设置管理权限保持一致。
	return CanManage(actor, sp, member)
}

// CanWrite 判断用户能否在空间内创建或修改文档。
func CanWrite(actor Actor, sp Space, member *Membership) bool {
	// 先校验读取权限，无权访问空间则必定无法写入。
	if !CanAccess(actor, sp, member) {
		return false
	}
	// 个人空间仅允许所有者本人写入。
	if sp.SpaceType == TypePersonal {
		// 校验当前用户是否为空间所有者。
		return actor.ID == sp.OwnerID
	}
	// 团队空间的所有者或全局管理员拥有写入权限。
	if sp.OwnerID == actor.ID || actor.GlobalRole == RoleAdmin {
		return true
	}
	// 仅非只读（非 viewer）的正式团队成员允许创建或修改文档。
	return member != nil && member.Role != RoleViewer
}
