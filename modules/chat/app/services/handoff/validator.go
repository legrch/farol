package handoff

import "github.com/legrch/farol/modules/chat/app/port"

// RecordValidator lends the canonical handoff record rules to the recovery
// selections, which take them as their record-validator port instead of
// importing this service. It holds no state.
type RecordValidator struct{}

// Validate applies ValidateRecord unchanged.
func (RecordValidator) Validate(r port.HandoffRecord) error { return ValidateRecord(r) }

var _ port.EmptyRecoveryRecordValidator = RecordValidator{}
