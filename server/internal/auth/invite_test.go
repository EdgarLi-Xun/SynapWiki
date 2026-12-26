// 本文件测试邀请码校验与状态。
package auth

import (
	"testing"
	"time"
)

// TestValidateInvite 验证 Validate Invite。
func TestValidateInvite(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	consumed := now.Add(-time.Hour)

	if err := ValidateInvite(InviteState{ExpiresAt: now.Add(time.Hour)}, now); err != nil {
		t.Fatalf("fresh invite: %v", err)
	}
	if err := ValidateInvite(InviteState{ConsumedAt: &consumed, ExpiresAt: now.Add(time.Hour)}, now); err != ErrInviteConsumed {
		t.Fatalf("consumed invite: %v", err)
	}
	if err := ValidateInvite(InviteState{ExpiresAt: now}, now); err != ErrInviteExpired {
		t.Fatalf("expired invite: %v", err)
	}
}

// TestComputeInviteStatus 验证 Compute Invite Status。
func TestComputeInviteStatus(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	consumed := now.Add(-time.Minute)

	if got := ComputeInviteStatus(&consumed, now.Add(-time.Hour), now); got != "consumed" {
		t.Fatalf("consumed status = %q, want consumed", got)
	}
	if got := ComputeInviteStatus(nil, now, now); got != "expired" {
		t.Fatalf("boundary expired status = %q, want expired", got)
	}
	if got := ComputeInviteStatus(nil, now.Add(time.Minute), now); got != "active" {
		t.Fatalf("active status = %q, want active", got)
	}
}

// TestValidateInviteTTLAndRole 验证 Validate Invite TTL And Role。
func TestValidateInviteTTLAndRole(t *testing.T) {
	if !IsValidInviteRole("member") || !IsValidInviteRole("viewer") || IsValidInviteRole("admin") {
		t.Fatal("unexpected invite role validation")
	}
	if err := ValidateInviteTTL(0); err != ErrInvalidInviteInput {
		t.Fatalf("zero ttl err = %v", err)
	}
	if err := ValidateInviteTTL(-time.Hour); err != ErrInvalidInviteInput {
		t.Fatalf("negative ttl err = %v", err)
	}
	if err := ValidateInviteTTL(MaxInviteTTL + time.Second); err != ErrInvalidInviteInput {
		t.Fatalf("over-max ttl err = %v", err)
	}
	if err := ValidateInviteTTL(24 * time.Hour); err != nil {
		t.Fatalf("valid ttl err = %v", err)
	}
}

// TestValidateUserUpdate 验证 Validate User Update。
func TestValidateUserUpdate(t *testing.T) {
	member := "member"
	admin := "admin"
	badRole := "owner"
	emptyName := "   "
	validName := "  Alice  "
	tooLong := string(make([]rune, 81))

	if _, _, err := ValidateUserUpdate("member", UpdateUserInput{}, 1); err != ErrInvalidUserInput {
		t.Fatalf("empty patch err = %v", err)
	}
	if _, _, err := ValidateUserUpdate("member", UpdateUserInput{DisplayName: &emptyName}, 1); err != ErrInvalidUserInput {
		t.Fatalf("blank display_name err = %v", err)
	}
	if _, _, err := ValidateUserUpdate("member", UpdateUserInput{DisplayName: &tooLong}, 1); err != ErrInvalidUserInput {
		t.Fatalf("long display_name err = %v", err)
	}
	if _, _, err := ValidateUserUpdate("member", UpdateUserInput{GlobalRole: &badRole}, 2); err != ErrInvalidUserInput {
		t.Fatalf("invalid role err = %v", err)
	}
	if _, _, err := ValidateUserUpdate("admin", UpdateUserInput{GlobalRole: &member}, 1); err != ErrLastAdmin {
		t.Fatalf("last admin demote err = %v", err)
	}
	if _, _, err := ValidateUserUpdate("admin", UpdateUserInput{GlobalRole: &admin}, 1); err != nil {
		t.Fatalf("keeping last admin role err = %v", err)
	}
	role, name, err := ValidateUserUpdate("admin", UpdateUserInput{GlobalRole: &member, DisplayName: &validName}, 2)
	if err != nil || role != "member" || name == nil || *name != "Alice" {
		t.Fatalf("valid update = (%q, %v, %v)", role, name, err)
	}
}
