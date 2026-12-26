// 本文件测试个人资料与头像。
package auth

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
)

func strPtr(s string) *string { return &s }

// TestValidateProfileUpdate 验证 Validate Profile Update。
func TestValidateProfileUpdate(t *testing.T) {
	tooLongName := strings.Repeat("名", 81)
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{}); err != ErrInvalidProfile {
		t.Fatalf("empty input err = %v, want ErrInvalidProfile", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{DisplayName: strPtr("   ")}); err != ErrInvalidProfile {
		t.Fatalf("blank display_name err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{DisplayName: strPtr(tooLongName)}); err != ErrInvalidProfile {
		t.Fatalf("long display_name err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{Username: strPtr("ab")}); err != ErrInvalidProfile {
		t.Fatalf("short username err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{Username: strPtr("bad user")}); err != ErrInvalidProfile {
		t.Fatalf("space username err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{Username: strPtr("../admin")}); err != ErrInvalidProfile {
		t.Fatalf("slash username err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{Email: strPtr("not-an-email")}); err != ErrInvalidProfile {
		t.Fatalf("invalid email err = %v", err)
	}
	if _, _, _, err := ValidateProfileUpdate(UpdateProfileInput{Email: strPtr("Alice <alice@example.com>")}); err != ErrInvalidProfile {
		t.Fatalf("display-addr email err = %v", err)
	}

	name, username, email, err := ValidateProfileUpdate(UpdateProfileInput{
		DisplayName: strPtr("  Alice  "),
		Username:    strPtr("  alice_01.dev-x  "),
		Email:       strPtr("  alice@example.com  "),
	})
	if err != nil {
		t.Fatalf("valid input err = %v", err)
	}
	if name == nil || *name != "Alice" || username == nil || *username != "alice_01.dev-x" || email == nil || *email != "alice@example.com" {
		t.Fatalf("unexpected normalized values: name=%v username=%v email=%v", name, username, email)
	}
}

// TestValidatePasswordChange 验证 Validate Password Change。
func TestValidatePasswordChange(t *testing.T) {
	if err := ValidatePasswordChange("", "new-pass-123"); err != ErrInvalidPassword {
		t.Fatalf("empty current err = %v", err)
	}
	if err := ValidatePasswordChange("old-pass-123", "short"); err != ErrInvalidPassword {
		t.Fatalf("short new err = %v", err)
	}
	if err := ValidatePasswordChange("old-pass-123", strings.Repeat("a", MaxPasswordBytes+1)); err != ErrInvalidPassword {
		t.Fatalf("too long new err = %v", err)
	}
	if err := ValidatePasswordChange("same-pass-123", "same-pass-123"); err != ErrInvalidPassword {
		t.Fatalf("same password err = %v", err)
	}
	if err := ValidatePasswordChange("old-pass-123", "new-pass-456"); err != nil {
		t.Fatalf("valid change err = %v", err)
	}
}

// TestAvatarURLExtraction 验证 Avatar URL Extraction。
func TestAvatarURLExtraction(t *testing.T) {
	uid := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	otherID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	key := "33333333-3333-3333-3333-333333333333.png"

	built := BuildAvatarURL(uid, key)
	got, ok := ExtractAvatarKey(uid, built)
	if !ok || got != key {
		t.Fatalf("ExtractAvatarKey(%q) = (%q, %v), want (%q, true)", built, got, ok, key)
	}
	if _, ok := ExtractAvatarKey(otherID, built); ok {
		t.Fatal("expected mismatching user id to be rejected")
	}
	for _, bad := range []string{
		"",
		"https://example.com/api/v1/users/" + uid.String() + "/avatar?v=" + key,
		"/api/v1/users/" + uid.String() + "/avatar?v=../secret.png",
		"/api/v1/users/" + uid.String() + "/avatar?v=not-a-uuid.png",
		"/api/v1/users/" + uid.String() + "/avatar?v=33333333-3333-3333-3333-333333333333.svg",
	} {
		if _, ok := ExtractAvatarKey(uid, bad); ok {
			t.Fatalf("expected invalid avatar url %q to be rejected", bad)
		}
	}
}

// TestToPublicUserIncludesAvatarURL 验证 To Public User Includes Avatar URL。
func TestToPublicUserIncludesAvatarURL(t *testing.T) {
	u := dbgen.User{
		ID:          uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		Email:       "a@example.com",
		Username:    "alice",
		DisplayName: "Alice",
		GlobalRole:  "member",
	}
	pub := toPublicUser(u)
	if pub.AvatarURL != nil {
		t.Fatalf("expected nil avatar_url, got %v", *pub.AvatarURL)
	}

	url := "/api/v1/users/" + u.ID.String() + "/avatar?v=33333333-3333-3333-3333-333333333333.png"
	u.AvatarUrl = pgtype.Text{String: url, Valid: true}
	pub = toPublicUser(u)
	if pub.AvatarURL == nil || *pub.AvatarURL != url {
		t.Fatalf("avatar_url = %v, want %q", pub.AvatarURL, url)
	}
}

// TestUploadAvatarRejectsEmptyAndOversized 验证 Upload Avatar Rejects Empty And Oversized。
func TestUploadAvatarRejectsEmptyAndOversized(t *testing.T) {
	store, err := storage.NewLocalDisk(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	h := NewHandler(NewService(nil, config.Config{}), nil, false, 0, 0)
	h.SetStore(store)

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"oversized", bytes.Repeat([]byte{0x89}, MaxAvatarBytes+1)},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		fw, err := w.CreateFormFile("file", "avatar.png")
		if err != nil {
			t.Fatalf("%s create form file: %v", tc.name, err)
		}
		if len(tc.data) > 0 {
			if _, err := fw.Write(tc.data); err != nil {
				t.Fatalf("%s write: %v", tc.name, err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatalf("%s close writer: %v", tc.name, err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/users/me/avatar", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req = req.WithContext(context.Background())
		rec := httptest.NewRecorder()
		h.UploadAvatar(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
	}
}
