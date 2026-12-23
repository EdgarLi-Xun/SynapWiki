package auth

import (
	"errors"
	"time"
)

var (
	ErrInviteConsumed = errors.New("invite already consumed")
	ErrInviteExpired  = errors.New("invite expired")
)

// InviteState 描述邀请码当前是否可消费。
type InviteState struct {
	ConsumedAt *time.Time
	ExpiresAt  time.Time
}

// ValidateInvite 校验邀请码是否仍可一次性消费。
func ValidateInvite(state InviteState, now time.Time) error {
	if state.ConsumedAt != nil {
		return ErrInviteConsumed
	}
	if !state.ExpiresAt.After(now) {
		return ErrInviteExpired
	}
	return nil
}
