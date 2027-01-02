package task

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// Fingerprint returns the lowercase SHA-256 identity of one intention with its
// message. An empty expectedDispatchID requests no exact parent and keeps the
// identity of operations published without one. It retains neither canonical
// intention bytes nor prompt content.
func Fingerprint(intent Intent, message, expectedDispatchID string) string {
	return digest.Of(canonical(intent, message, expectedDispatchID))
}

// canonical preserves legacy bytes unless an exact parent is requested. The
// guard is durable through the existing operation fingerprint. Fixed structs, no
// maps: deterministic and content-free persistent intention.
func canonical(intent Intent, message, expectedDispatchID string) []byte {
	if expectedDispatchID == "" {
		bytes, _ := json.Marshal(struct {
			Intent  Intent
			Message string
		}{intent, message})
		return bytes
	}
	bytes, _ := json.Marshal(struct {
		Intent             Intent
		Message            string
		ExpectedDispatchID string
	}{intent, message, expectedDispatchID})
	return bytes
}
