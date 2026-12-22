package handoff

import "github.com/legrch/farol/modules/chat/app/port"

// RecordValidator lends the canonical handoff record rules to the recovery
// selections and the handoff store, which take them as their ports instead of
// importing this service. It holds no state.
type RecordValidator struct{}

// Validate applies ValidateRecord unchanged.
func (RecordValidator) Validate(r port.HandoffRecord) error { return ValidateRecord(r) }

// ValidateTransition applies ValidateTransition unchanged.
func (RecordValidator) ValidateTransition(previous *port.HandoffRecord, previousDigest [32]byte, next port.HandoffRecord) error {
	return ValidateTransition(previous, previousDigest, next)
}

var (
	_ port.EmptyRecoveryRecordValidator = RecordValidator{}
	_ port.HandoffRules                 = RecordValidator{}
)
