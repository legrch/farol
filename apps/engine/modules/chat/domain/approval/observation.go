package approval

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

const MaxSafeMillis = uint64(1<<53 - 1)

// Validate checks evidence before the owner samples its clock. A malformed
// interval invalidates an approval request but makes a model capture stale.
func (o AccountObservation) Validate(invalidInterval domain.ApprovalCode) error {
	switch o.State {
	case "unknown":
		return domain.ErrApprovalUnavailable
	case "observed":
	default:
		return domain.ErrApprovalInvalid
	}
	if o.Source != "provider-session-v1" || !digest.Valid(o.PrincipalKey) {
		return domain.ErrApprovalInvalid
	}
	if o.ObservedAtMillis == 0 || o.ObservedAtMillis > MaxSafeMillis ||
		o.ExpiresAtMillis > MaxSafeMillis || o.ExpiresAtMillis <= o.ObservedAtMillis {
		return invalidInterval
	}
	return nil
}

// FreshAt checks a validated observation against one sample. Expiry is exclusive.
func (o AccountObservation) FreshAt(now uint64) bool {
	return now > 0 && now <= MaxSafeMillis && now >= o.ObservedAtMillis &&
		now < o.ExpiresAtMillis && now-o.ObservedAtMillis <= MaxObservationAgeMs
}
