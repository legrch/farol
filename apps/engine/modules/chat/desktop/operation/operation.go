// Package operation is the desktop adapter of the ledger of one-shot ChatGPT
// operations: the chat.operation.* methods over its one owner. None of them is
// concurrent, so the answers leave in the order of the changes. The desktop
// app's operation ledger is their caller.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written.
//
// What is prepared, sent and retained is written in process by the owners of the
// operations: a desktop call could otherwise grant a Send past their rules.
package operation

import (
	"context"

	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/pkg/envelope"
)

// Methods exposes the owner of the ledger.
func Methods(service *ledger.Service) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.operation.acknowledge": acknowledge(service),
		"chat.operation.recover":     recovery(service),
		"chat.operation.read":        read(service),
	}
}

// effect is a method that may change the ledger. It carries an operation
// identity, which nothing here deduplicates: the desktop never resends a call.
// The body is strict JSON of the closed wire shape before it is decoded.
func effect[T any](shape string, handle func(context.Context, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if r.OperationID == "" || envelope.DecodeBody(r, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}
