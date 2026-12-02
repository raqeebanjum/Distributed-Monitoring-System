// Package auth holds credential helpers. Phase 6 adds the admin session on
// top of these.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// NewAgentKey returns 32 random bytes as a 64-character hex string.
func NewAgentKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return hex.EncodeToString(b), nil
}

// HashAgentKey returns the hex SHA-256 hash of an agent key.
//
// Only this hash is stored, so a stolen database does not contain working
// keys. It also means the key can never be shown again after creation.
func HashAgentKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
