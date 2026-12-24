package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// RecordValidator lends the canonical handoff record rules to the recovery
// selections and the handoff store, which take them as their ports instead of
// importing this service. It holds no state.
type RecordValidator struct{}

// Validate applies ValidateRecord unchanged.
func (RecordValidator) Validate(r handoff.Record) error { return ValidateRecord(r) }

// ValidateTransition applies ValidateTransition unchanged.
func (RecordValidator) ValidateTransition(previous *handoff.Record, previousDigest [32]byte, next handoff.Record) error {
	return ValidateTransition(previous, previousDigest, next)
}

var (
	_ capability.EmptyRecoveryRecordValidator = RecordValidator{}
	_ capability.HandoffRules                 = RecordValidator{}
)
