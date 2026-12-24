package envelope

import (
	"crypto/rand"
	"encoding/hex"
)

// idLimit is the longest identifier an adapter admits, tighter than the wire
// "id" kind so one bound holds for every identifier a peer may echo back.
const idLimit = 120

// ValidID reports whether id is a wire "id" of at most 120 bytes. The length
// bound is checked first so an oversized value is never matched.
func ValidID(id string) bool {
	return len(id) <= idLimit && ValidateValue("id", id) == nil
}

// NewID returns 16 random bytes from the system source as 32 lowercase hex
// characters. A failed read yields no identifier, never a weak one.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
