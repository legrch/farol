package session

import (
	"context"
	"encoding/json"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// closing is concurrent: the drain waits for owners that still need replies from
// the desktop.
func closing(owner Closer) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var in wire.CoreFreshClose
		malformed := request.OperationID == "" || envelope.DecodeBody(request, "CoreFreshClose", &in) != nil
		_, err := owner.Close(ctx, app.CloseCommand{Malformed: malformed})
		if errors.Is(err, app.Refused) {
			return &envelope.Outcome{Status: "refused", Code: string(app.Refused)}, nil
		}
		if err != nil {
			return &envelope.Outcome{Status: "unknown", Code: string(app.Unconfirmed)}, nil
		}
		return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{"drained":true}`)}, nil
	}}
}
