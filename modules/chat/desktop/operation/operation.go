// Package operation is the desktop adapter of the ledger of one-shot ChatGPT
// operations: the chat.operation.* methods over its one owner. None of them is
// concurrent, so the answers leave in the order of the changes. The desktop
// app's operation ledger is their caller.
//
// An "ok" answer is done, a "refused" one wrote nothing and an "unknown" one may
// have written. A done intent permits the one Send only where it says granted.
//
// prepare and intent take the journal of a deep test attempt only. The shared
// journal's preview and intent are the task owner's, which writes them in
// process: a desktop call could otherwise grant a Send past its rules.
package operation

import (
	"context"

	ledger "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/transport/desktop"
)

// Methods exposes the owner of the ledger.
func Methods(service *ledger.Service) map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.operation.prepare":     prepare(service),
		"chat.operation.intent":      intent(service),
		"chat.operation.retain":      retain(service),
		"chat.operation.acknowledge": acknowledge(service),
		"chat.operation.recover":     recovery(service),
		"chat.operation.read":        read(service),
	}
}

// effect is a method that may change the ledger. It carries an operation
// identity, which nothing here deduplicates: the desktop never resends a call.
// The body is strict JSON of the closed wire shape before it is decoded.
func effect[T any](shape string, handle func(context.Context, T) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}
