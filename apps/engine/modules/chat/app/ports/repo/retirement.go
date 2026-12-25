package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// RetirementJournal publishes one atomic known retirement after exact clean
// evidence validation, then closes its owned native descriptors. Failure leaves
// the retained claim fenced. Retirement is one-shot, never a recovery API.
type RetirementJournal interface {
	Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error)
}

// CleanRetirement is an origin-qualified proof supplied by the actual retiring
// live owner, or trusted boot's retained known-clean receipt after that owner and
// its exact backend child terminated. It is NOT implemented by decoding disk
// history, a request DTO, retired=true, PID/time liveness or an unknown reply.
// WithRetirement makes exactly one synchronous callback with an independent
// value, under the origin's gate. No IO or owner reentry is allowed in callback;
// constructors copy it before doing physical qualification outside that gate.
// Boot owns cross-process proof retention and must preserve uncertain outcomes.
type CleanRetirement interface {
	WithRetirement(context.Context, func(*journal.RetirementReceipt) error) error
}
