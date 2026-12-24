// Package intent supplies the stable persisted-intention fingerprint.
package intent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Fingerprint retains neither canonical intention bytes nor prompt content.
func Fingerprint(intent task.Intent, message, expectedDispatchID string) string {
	sum := sha256.Sum256(canonical(intent, message, expectedDispatchID))
	return hex.EncodeToString(sum[:])
}

// canonical preserves legacy bytes unless an exact parent is requested. The
// guard is durable through the existing operation fingerprint. Fixed structs, no
// maps: deterministic and content-free persistent intention.
func canonical(intent task.Intent, message, expectedDispatchID string) []byte {
	if expectedDispatchID == "" {
		bytes, _ := json.Marshal(struct {
			Intent  task.Intent
			Message string
		}{intent, message})
		return bytes
	}
	bytes, _ := json.Marshal(struct {
		Intent                      task.Intent
		Message, ExpectedDispatchID string
	}{intent, message, expectedDispatchID})
	return bytes
}
