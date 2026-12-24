package session

import (
	"context"
	"encoding/json"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// closing is concurrent: the drain waits for owners that still need replies from
// the desktop.
func closing(owner Closer) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var in wire.CoreFreshClose
		malformed := request.OperationID == "" || desktop.DecodeBody(request, "CoreFreshClose", &in) != nil
		_, err := owner.Close(ctx, app.CloseCommand{Malformed: malformed})
		if errors.Is(err, app.Refused) {
			return &desktop.Outcome{Status: "refused", Code: string(app.Refused)}, nil
		}
		if err != nil {
			return &desktop.Outcome{Status: "unknown", Code: string(app.Unconfirmed)}, nil
		}
		return &desktop.Outcome{Status: "ok", Data: json.RawMessage(`{"drained":true}`)}, nil
	}}
}
