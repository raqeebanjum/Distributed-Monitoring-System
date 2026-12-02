package auth

import (
	"encoding/hex"
	"testing"
)

func TestNewAgentKey(t *testing.T) {
	key, err := NewAgentKey()
	if err != nil {
		t.Fatalf("NewAgentKey: %v", err)
	}

	if len(key) != 64 {
		t.Errorf("key length = %d, want 64 hex characters", len(key))
	}
	if _, err := hex.DecodeString(key); err != nil {
		t.Errorf("key %q is not hex: %v", key, err)
	}

	other, err := NewAgentKey()
	if err != nil {
		t.Fatalf("NewAgentKey: %v", err)
	}
	if key == other {
		t.Error("two generated keys are identical")
	}
}

func TestHashAgentKey(t *testing.T) {
	// SHA-256 of "abc", as printed by `printf abc | shasum -a 256`.
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

	if got := HashAgentKey("abc"); got != want {
		t.Errorf("HashAgentKey(abc) = %q, want %q", got, want)
	}
}
