// Package task is the desktop adapter of the prepared ChatGPT task: the
// chat.task.* methods over its one owner. Only prepare is concurrent: it may
// wait for the files to be copied, and the others are answered meanwhile. The
// desktop app's previews are their caller.
//
// An "ok" answer is done, a "refused" one wrote and sent nothing and an
// "unknown" one may have written. A done submit permits the one Send only where
// it says granted. No answer and no code carries a prompt or a file name, save
// the facts of the files a preparation copied.
package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Mapping spells what the adapters beside this one own.
type Mapping struct {
	// Saved is what is known of the conversation.
	Saved func(client.Known) wire.ChatSaved
	// Record is an operation as the ledger's file holds it.
	Record func(operation.Record) wire.ChatOperationRecord
}

// Methods exposes the owner of the prepared task.
func Methods(owner *service.Service, mapping Mapping) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.task.recover": recovery(owner),
		"chat.task.current": current(owner),
		"chat.task.prepare": prepare(owner),
		"chat.task.submit":  submit(owner),
		"chat.task.finish":  finish(owner, mapping),
		"chat.task.cancel":  cancel(owner),
	}
}

// effect is a method that may change something. It carries an operation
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
