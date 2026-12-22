package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// ResultRead names one previously qualified terminal publication. The caller
// must establish original terminal/cleanup evidence and CURRENT read authority
// before storage IO, then recheck authority before exposing returned content.
// A storage match alone cannot qualify an orphan Retain as a terminal result.
type ResultRead struct {
	Binding     turn.TurnBinding
	Result      turn.Result
	Publication journal.ResultPublication
}

// DurableResults is the existing retention owner's durable adapter seam. Read
// performs no provider call, ACK, journal transition or admission restoration.
// It returns an independent exact request only after physical qualification,
// closed decoding and digest/binding/result checks. There is no discovery API.
// Fence preserves a late/lost caller outcome after possible publication. It is
// one-shot best effort; failure remains uncertainty, never permission to reload
// apparently valid bytes or switch storage. Boot owns accepted reopen authority.
type DurableResults interface {
	ResultRetention
	Read(context.Context, ResultRead) (*RetainRequest, error)
	Fence(context.Context) error
}
