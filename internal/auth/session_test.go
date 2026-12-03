package auth

import (
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef" // 32 characters

func TestSignAndVerify(t *testing.T) {
	s := NewSigner(testSecret)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	expiry := now.Add(time.Hour)

	value := s.Sign("admin", expiry)
	session, ok := s.Verify(value, now)
	if !ok {
		t.Fatal("Verify rejected a valid session")
	}
	if session.Username != "admin" {
		t.Errorf("username = %q, want admin", session.Username)
	}
	if !session.Expiry.Equal(expiry) {
		t.Errorf("expiry = %v, want %v", session.Expiry, expiry)
	}
}

func TestVerifyExpiry(t *testing.T) {
	s := NewSigner(testSecret)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	value := s.Sign("admin", now)

	if _, ok := s.Verify(value, now); ok {
		t.Error("session accepted at its exact expiry time")
	}
	if _, ok := s.Verify(value, now.Add(-time.Second)); !ok {
		t.Error("session rejected one second before expiry")
	}
}

func TestVerifyRejectsTamperedValues(t *testing.T) {
	s := NewSigner(testSecret)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	valid := s.Sign("admin", now.Add(time.Hour))
	parts := strings.SplitN(valid, ".", 2)

	// A correctly signed value whose payload is not valid base64.
	badPayload := "not base64!"
	badPayloadValue := badPayload + "." + s.signature(badPayload)

	tests := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"no separator", "abc"},
		{"tampered payload", "x" + valid},
		{"tampered signature", parts[0] + "." + flipFirstHex(parts[1])},
		{"odd-length signature", valid + "x"},
		{"invalid payload with a valid signature", badPayloadValue},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.Verify(tc.value, now); ok {
				t.Errorf("Verify accepted %q", tc.value)
			}
		})
	}
}

func flipFirstHex(s string) string {
	if s == "" {
		return "0"
	}
	if s[0] == '0' {
		return "1" + s[1:]
	}

	return "0" + s[1:]
}
