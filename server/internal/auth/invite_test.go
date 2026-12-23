package auth

import (
	"testing"
	"time"
)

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
