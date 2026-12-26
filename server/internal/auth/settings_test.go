// 本文件测试注册策略设置。
package auth

import (
	"context"
	"strings"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/config"
)

// TestRegistrationModeHelpers 验证 Registration Mode Helpers。
func TestRegistrationModeHelpers(t *testing.T) {
	if !IsValidRegistrationMode(RegistrationModeInviteOnly) ||
		!IsValidRegistrationMode(RegistrationModeDisabled) ||
		!IsValidRegistrationMode(RegistrationModeOpen) {
		t.Fatal("expected invite_only, disabled, and open to be valid")
	}
	for _, bad := range []string{"", "true", "INVITE_ONLY", "OPEN"} {
		if IsValidRegistrationMode(bad) {
			t.Fatalf("expected %q to be invalid registration mode", bad)
		}
	}

	if got := EffectiveRegistrationMode(RegistrationModeInviteOnly, false); got != RegistrationModeInviteOnly {
		t.Fatalf("got %q, want invite_only", got)
	}
	if got := EffectiveRegistrationMode(RegistrationModeDisabled, false); got != RegistrationModeDisabled {
		t.Fatalf("got %q, want disabled", got)
	}
	if got := EffectiveRegistrationMode(RegistrationModeOpen, false); got != RegistrationModeOpen {
		t.Fatalf("got %q, want open", got)
	}
	if got := EffectiveRegistrationMode(RegistrationModeInviteOnly, true); got != RegistrationModeDisabled {
		t.Fatalf("env override invite_only failed: got %q, want disabled", got)
	}
	if got := EffectiveRegistrationMode(RegistrationModeOpen, true); got != RegistrationModeDisabled {
		t.Fatalf("env override open failed: got %q, want disabled", got)
	}
	if got := EffectiveRegistrationMode("", false); got != RegistrationModeInviteOnly {
		t.Fatalf("empty stored mode got %q, want invite_only", got)
	}
}

// TestGetRegistrationStatusEnvLockWithoutDB 验证 Get Registration Status Env Lock Without DB。
func TestGetRegistrationStatusEnvLockWithoutDB(t *testing.T) {
	svcDefault := NewService(nil, config.Config{DisableRegistration: false})
	mode, locked, err := svcDefault.GetRegistrationStatus(context.Background())
	if err != nil || mode != RegistrationModeInviteOnly || locked {
		t.Fatalf("default status = (%q, %v, %v), want (invite_only, false, nil)", mode, locked, err)
	}

	svcLocked := NewService(nil, config.Config{DisableRegistration: true})
	mode, locked, err = svcLocked.GetRegistrationStatus(context.Background())
	if err != nil || mode != RegistrationModeDisabled || !locked {
		t.Fatalf("locked status = (%q, %v, %v), want (disabled, true, nil)", mode, locked, err)
	}
}

// TestValidateCreateUserInput 验证 Validate Create User Input。
func TestValidateCreateUserInput(t *testing.T) {
	valid := CreateUserInput{
		Email:       "  alice@example.com ",
		Username:    " alice_01.dev-x ",
		DisplayName: " Alice ",
		Password:    "strong-pass-123",
		GlobalRole:  "",
	}
	got, err := ValidateCreateUserInput(valid)
	if err != nil {
		t.Fatalf("valid input err = %v", err)
	}
	if got.Email != "alice@example.com" || got.Username != "alice_01.dev-x" || got.DisplayName != "Alice" || got.GlobalRole != "member" {
		t.Fatalf("unexpected normalized user: %+v", got)
	}

	validAdmin := valid
	validAdmin.GlobalRole = "admin"
	if gotAdmin, err := ValidateCreateUserInput(validAdmin); err != nil || gotAdmin.GlobalRole != "admin" {
		t.Fatalf("valid admin input = (%+v, %v)", gotAdmin, err)
	}

	cases := []struct {
		name string
		mod  func(*CreateUserInput)
	}{
		{"blank display name", func(u *CreateUserInput) { u.DisplayName = "  " }},
		{"long display name", func(u *CreateUserInput) { u.DisplayName = strings.Repeat("名", 81) }},
		{"short username", func(u *CreateUserInput) { u.Username = "ab" }},
		{"invalid username", func(u *CreateUserInput) { u.Username = "bad user" }},
		{"invalid email", func(u *CreateUserInput) { u.Email = "bad-email" }},
		{"short password", func(u *CreateUserInput) { u.Password = "short" }},
		{"long password", func(u *CreateUserInput) { u.Password = strings.Repeat("a", MaxPasswordBytes+1) }},
		{"invalid role", func(u *CreateUserInput) { u.GlobalRole = "owner" }},
	}
	for _, tc := range cases {
		in := valid
		tc.mod(&in)
		if _, err := ValidateCreateUserInput(in); err != ErrInvalidCreateUser {
			t.Fatalf("%s: err = %v, want ErrInvalidCreateUser", tc.name, err)
		}
	}
}
