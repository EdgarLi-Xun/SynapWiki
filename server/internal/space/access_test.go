// 本文件测试空间访问控制。
package space

import (
	"testing"

	"github.com/google/uuid"
)

// TestPersonalSpaceAdminCannotAccessOthers 验证 Personal Space Admin Cannot Access Others。
func TestPersonalSpaceAdminCannotAccessOthers(t *testing.T) {
	owner := uuid.New()
	admin := Actor{ID: uuid.New(), GlobalRole: RoleAdmin}
	sp := Space{ID: uuid.New(), SpaceType: TypePersonal, Visibility: VisPrivate, OwnerID: owner}

	if CanAccess(admin, sp, nil) {
		t.Fatal("admin must not access another user's personal space")
	}
	if CanManage(admin, sp, nil) {
		t.Fatal("admin must not manage another user's personal space")
	}
	if CanManageMembers(admin, sp, nil) {
		t.Fatal("personal space must reject member management")
	}
}

// TestPersonalSpaceOwnerCanAccess 验证 Personal Space Owner Can Access。
func TestPersonalSpaceOwnerCanAccess(t *testing.T) {
	ownerID := uuid.New()
	owner := Actor{ID: ownerID, GlobalRole: "member"}
	sp := Space{ID: uuid.New(), SpaceType: TypePersonal, Visibility: VisPrivate, OwnerID: ownerID}
	if !CanAccess(owner, sp, nil) {
		t.Fatal("owner should access personal space")
	}
}

// TestTeamVisibilityMatrix 验证 Team Visibility Matrix。
func TestTeamVisibilityMatrix(t *testing.T) {
	ownerID := uuid.New()
	memberID := uuid.New()
	stranger := Actor{ID: uuid.New(), GlobalRole: "member"}
	member := Actor{ID: memberID, GlobalRole: "member"}
	admin := Actor{ID: uuid.New(), GlobalRole: RoleAdmin}

	privateTeam := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisPrivate, OwnerID: ownerID}
	if CanAccess(stranger, privateTeam, nil) {
		t.Fatal("stranger must not access private team space")
	}
	if !CanAccess(member, privateTeam, &Membership{Role: RoleEditor}) {
		t.Fatal("member should access private team space")
	}

	internalTeam := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisInternal, OwnerID: ownerID}
	if !CanAccess(stranger, internalTeam, nil) {
		t.Fatal("authenticated user should access internal team space")
	}

	if !CanAccess(admin, privateTeam, nil) {
		t.Fatal("admin should access private team space")
	}
}

// TestViewerCannotWriteTeamSpace 验证 Viewer Cannot Write Team Space。
func TestViewerCannotWriteTeamSpace(t *testing.T) {
	ownerID := uuid.New()
	viewer := Actor{ID: uuid.New(), GlobalRole: "viewer"}
	sp := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisInternal, OwnerID: ownerID}
	if CanWrite(viewer, sp, &Membership{Role: RoleViewer}) {
		t.Fatal("viewer must not write team documents")
	}
}

// TestLinkAndPublicTeamReadableWhenAuthenticated 验证 Link And Public Team Readable When Authenticated。
func TestLinkAndPublicTeamReadableWhenAuthenticated(t *testing.T) {
	ownerID := uuid.New()
	stranger := Actor{ID: uuid.New(), GlobalRole: "viewer"}
	linkTeam := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisLink, OwnerID: ownerID}
	publicTeam := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisPublic, OwnerID: ownerID}

	if CanAccess(stranger, linkTeam, nil) {
		t.Fatal("link visibility should not grant workspace access without membership")
	}
	if !CanAccess(stranger, publicTeam, nil) {
		t.Fatal("public team space should be readable by authenticated users")
	}
}

// TestOwnerMemberProtection 验证 Owner Member Protection。
func TestOwnerMemberProtection(t *testing.T) {
	ownerID := uuid.New()
	otherID := uuid.New()
	sp := Space{ID: uuid.New(), SpaceType: TypeTeam, Visibility: VisInternal, OwnerID: ownerID}

	if err := CanRemoveMember(sp, ownerID); err != ErrOwnerProtected {
		t.Fatalf("remove owner err = %v, want ErrOwnerProtected", err)
	}
	if err := CanRemoveMember(sp, uuid.Nil); err != ErrInvalid {
		t.Fatalf("remove nil err = %v, want ErrInvalid", err)
	}
	if err := CanRemoveMember(sp, otherID); err != nil {
		t.Fatalf("remove member err = %v, want nil", err)
	}

	if err := CanUpdateMemberRole(sp, ownerID, RoleEditor); err != ErrOwnerProtected {
		t.Fatalf("demote owner err = %v, want ErrOwnerProtected", err)
	}
	if err := CanUpdateMemberRole(sp, ownerID, RoleAdmin); err != nil {
		t.Fatalf("keep owner admin err = %v, want nil", err)
	}
	if err := CanUpdateMemberRole(sp, otherID, "superadmin"); err != ErrInvalid {
		t.Fatalf("invalid member role err = %v, want ErrInvalid", err)
	}
	if err := CanUpdateMemberRole(sp, otherID, RoleViewer); err != nil {
		t.Fatalf("update member role err = %v, want nil", err)
	}
}
