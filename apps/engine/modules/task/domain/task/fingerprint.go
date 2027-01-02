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

type identifiedAdmission struct {
	Client        string `json:",omitzero"`
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
}

// identified fixes the members an identity covers and their order. A missing
// admission, a default client and an unscoped dispatch are left out, as in the
// operations published before those members existed.
type identified struct {
	Admission       identifiedAdmission `json:",omitzero"`
	OperationID     string
	TaskID          string
	Digest          string
	Action          Action
	Binding         Binding
	Parent          Parent
	Expected        Reference
	ExactDispatchID string `json:",omitzero"`
}

// canonical preserves legacy bytes unless an exact parent is requested. The
// guard is durable through the existing operation fingerprint. Fixed structs, no
// maps: deterministic and content-free persistent intention.
func canonical(intent Intent, message, expectedDispatchID string) []byte {
	bytes, _ := json.Marshal(struct {
		Intent             identified
		Message            string
		ExpectedDispatchID string `json:",omitzero"`
	}{
		Intent: identified{
			Admission:       identifiedAdmission(intent.Admission),
			OperationID:     intent.OperationID,
			TaskID:          intent.TaskID,
			Digest:          intent.Digest,
			Action:          intent.Action,
			Binding:         intent.Binding,
			Parent:          intent.Parent,
			Expected:        intent.Expected,
			ExactDispatchID: intent.ExactDispatchID,
		},
		Message:            message,
		ExpectedDispatchID: expectedDispatchID,
	})
	return bytes
}
