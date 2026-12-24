// Package check is the desktop adapter of the check that the owner starts by
// hand: the chat.check.* methods over its one owner. None of them is concurrent,
// so the answers leave in the order of the changes. The desktop app drives the
// page between them and is their caller.
//
// An "ok" answer is done, a "refused" one wrote and permitted nothing and an
// "unknown" one may have written. A done intent permits the one Send only where
// it says granted.
package check

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Mapping spells what the adapters beside this one own. Composition supplies it.
type Mapping struct {
	// Record is an operation as the ledger's file holds it.
	Record func(operation.Record) wire.ChatOperationRecord
}

// Methods exposes the owner of the check.
func Methods(owner *service.Service, mapping Mapping) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.check.begin":  begin(owner),
		"chat.check.intent": intent(owner),
		"chat.check.finish": finish(owner, mapping),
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

func done(data any) (*envelope.Outcome, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &envelope.Outcome{Status: "ok", Data: body}, nil
}

// refusal is the closed answer to a call that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "unknown"
	if own.Kind() == failure.Refused {
		status = "refused"
	}
	return &envelope.Outcome{Status: status, Code: own.Code()}, nil
}
