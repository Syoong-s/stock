package store

import (
	"strings"
	"testing"
)

// TestUserScopedKey checks roundtrip, tamper rejection and endpoint isolation
// on an actual Windows account. The test credential has no external value.
func TestUserScopedKey(t *testing.T) {
	v := DPAPI{}
	const key = "local-test-only-never-a-credential"
	const endpoint = "https://example.org/v1/responses"
	ciphertext, err := v.Seal(key, endpoint)
	if err != nil || ciphertext == "" || strings.Contains(ciphertext, key) {
		t.Fatal("DPAPI did not protect the key", err)
	}
	got, err := v.Open(ciphertext, endpoint)
	if err != nil || got != key {
		t.Fatal("DPAPI round trip failed", err)
	}
	if _, err := v.Open(ciphertext, "https://different.example.org/v1/responses"); err == nil {
		t.Fatal("decrypted for different recipient")
	}
	if _, err := v.Open(ciphertext[:len(ciphertext)/2], endpoint); err == nil {
		t.Fatal("accepted truncated key")
	}
}
