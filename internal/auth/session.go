package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Signer signs and verifies session cookie values with HMAC-SHA256.
type Signer struct {
	secret []byte
}

// NewSigner returns a Signer that uses secret as the HMAC key.
func NewSigner(secret string) *Signer {
	return &Signer{secret: []byte(secret)}
}

// Session is the content of a valid session cookie.
type Session struct {
	Username string
	Expiry   time.Time
}

// Sign returns the cookie value: base64(username|expiry_unix) + "." +
// hex(HMAC-SHA256(value, secret)).
func (s *Signer) Sign(username string, expiry time.Time) string {
	payload := username + "|" + strconv.FormatInt(expiry.Unix(), 10)
	encoded := base64.StdEncoding.EncodeToString([]byte(payload))

	return encoded + "." + s.signature(encoded)
}

// signature is the hex HMAC for one encoded payload.
func (s *Signer) signature(encoded string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(encoded))

	return hex.EncodeToString(mac.Sum(nil))
}

// Verify checks the signature in constant time and then the expiry. It
// returns false for anything malformed.
func (s *Signer) Verify(value string, now time.Time) (Session, bool) {
	encoded, signature, ok := strings.Cut(value, ".")
	if !ok || encoded == "" || signature == "" {
		return Session{}, false
	}

	got, err := hex.DecodeString(signature)
	if err != nil {
		return Session{}, false
	}

	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(encoded))
	if !hmac.Equal(mac.Sum(nil), got) {
		return Session{}, false
	}

	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Session{}, false
	}

	// Split at the last "|" so the username itself may contain one.
	payload := string(raw)
	separator := strings.LastIndexByte(payload, '|')
	if separator < 0 {
		return Session{}, false
	}

	expiryUnix, err := strconv.ParseInt(payload[separator+1:], 10, 64)
	if err != nil {
		return Session{}, false
	}

	expiry := time.Unix(expiryUnix, 0).UTC()
	if !now.Before(expiry) {
		return Session{}, false
	}

	return Session{
		Username: payload[:separator],
		Expiry:   expiry,
	}, true
}
