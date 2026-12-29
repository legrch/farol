package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// RecordValidator supplies the checks to recovery ports.
type RecordValidator struct{}

// Validate checks the stored projection.
func (RecordValidator) Validate(r handoff.Record) error { return r.Validate() }

// ValidateTransition checks adjacent steps for recovery.
func (RecordValidator) ValidateTransition(previous *handoff.Record, previousDigest [32]byte, next handoff.Record) error {
	return next.ValidateTransition(previous, previousDigest)
}

var (
	_ capability.EmptyRecoveryRecordValidator = RecordValidator{}
	_ capability.HandoffRules                 = RecordValidator{}
)
