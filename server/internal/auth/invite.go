// 本文件定义邀请码消费状态及一次性有效性校验逻辑。

package auth

import (
	"errors"
	"time"
)

// 邀请码有效性校验错误集合。
var (
	// ErrInviteConsumed 表示邀请码已被消费使用，不可重复兑换。
	ErrInviteConsumed = errors.New("invite already consumed")
	// ErrInviteExpired 表示邀请码已超过有效期。
	ErrInviteExpired = errors.New("invite expired")
)

// InviteState 描述邀请码当前是否可消费。
type InviteState struct {
	// ConsumedAt 记录邀请码被消费的时间；为 nil 表示尚未被使用。
	ConsumedAt *time.Time
	// ExpiresAt 记录邀请码的过期时间；当前时间达到或超过该值即视为过期。
	ExpiresAt time.Time
}

// ValidateInvite 校验邀请码是否仍可一次性消费。
func ValidateInvite(state InviteState, now time.Time) error {
	// 若已记录消费时间，说明该邀请码已被使用过，直接拒绝复用。
	if state.ConsumedAt != nil {
		// 返回邀请码已消费错误。
		return ErrInviteConsumed
	}
	// 仅当过期时间严格晚于当前时间时邀请码才有效，否则视为已过期。
	if !state.ExpiresAt.After(now) {
		// 返回邀请码已过期错误。
		return ErrInviteExpired
	}
	// 未被消费且仍在有效期内，允许继续兑换。
	return nil
}
