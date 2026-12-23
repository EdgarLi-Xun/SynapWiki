package crypto

import "testing"

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct-horse")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !VerifyPassword("correct-horse", hash) {
		t.Fatal("expected password to match")
	}
	if VerifyPassword("wrong-password", hash) {
		t.Fatal("expected password to mismatch")
	}
}

func TestAESGCMRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	encrypted, err := EncryptAESGCM(key, []byte("sk-test-secret"))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	plain, err := DecryptAESGCM(key, encrypted)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(plain) != "sk-test-secret" {
		t.Fatalf("plain = %q", plain)
	}
}
