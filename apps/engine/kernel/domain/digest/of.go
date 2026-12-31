package digest

import (
	"crypto/sha256"
	"encoding/hex"
)

// Of spells the SHA-256 of data in lower-case hexadecimal. Valid holds of every
// result.
func Of(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
