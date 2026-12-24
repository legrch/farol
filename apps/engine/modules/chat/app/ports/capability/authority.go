package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// SendCurrent is a send-scoped capability issued by the actual Chat owner after
// its exact dispatch is committed and controls verified. It is not an ordinary
// positive admission while an effect is pending. It expires before Send returns.
// Computer qualifies its access first, then enters this synchronous no-IO guard.
type SendCurrent interface {
	// AccountSnapshot reads only this dispatch's immutable witness, under the
	// Chat gate. It neither refreshes the provider nor authorizes disclosure.
	AccountSnapshot(context.Context) (approval.AccountObservation, error)
	WithCurrent(context.Context, func(turn.TurnBinding) error) error
}

// SendAuthorization is captured once by trusted composition during promotion.
// A refusal means the physical Send has not run. No callback may perform browser
// IO or retain SendCurrent as authority for a later operation.
// A function keeps absent authorization directly nil-checkable at admission.
// Implementations are trusted synchronous callbacks; this is not a panic sandbox.
type SendAuthorization func(context.Context, SendCurrent) error
