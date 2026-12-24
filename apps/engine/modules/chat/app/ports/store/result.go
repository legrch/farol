// Package store declares what Chat's application asks of its own files that are
// not a journal: retained results, the reply archive and the files of recovery
// and preservation.
package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ResultRetention keeps transient delivery bytes outside journal/Activity.
// A successful receipt attests the exact unmodified payload, metadata and byte
// count held for delivery until the initiating client's explicit ACK. Reading/rendering is not that ACK.
// The adapter owns accepted storage/bounds; errors are never permission to retry.
type RetainRequest struct {
	Binding      turn.TurnBinding
	Result       turn.Result
	Payload      []byte
	Conversation conversation.Retained
}

type RetainReceipt struct {
	Binding      turn.TurnBinding
	Result       turn.Result
	Bytes        int
	Conversation conversation.Retained
	Publication  journal.ResultPublication
}

type ResultRetention interface {
	Retain(context.Context, RetainRequest) (*RetainReceipt, error)
}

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
