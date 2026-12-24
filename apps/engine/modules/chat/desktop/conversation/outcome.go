package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// outcome maps a classified history failure to its closed desktop code. Only an
// invalid or refused handoff is refused; every other failure, classified or
// not, stays unknown rather than retryable.
func outcome(shape string, value any, err error) (*desktop.Outcome, error) {
	if err == nil {
		return desktop.ShapedResult(shape, value, nil)
	}
	status, code := "unknown", "CHAT_HISTORY_UNAVAILABLE"
	var failure *conversationct.Failure
	if errors.As(err, &failure) {
		code = failure.Code
		if code == "CHAT_HANDOFF_INVALID" || code == "CHAT_HANDOFF_REFUSED" {
			status = "refused"
		}
	}
	return &desktop.Outcome{Status: status, Code: code}, nil
}

// effect is a method that may change the saved conversation. It carries an
// operation identity, which nothing here deduplicates: the desktop never resends
// a call. The body is strict JSON of the closed wire shape before it is decoded.
func effect[T any](shape string, handle func(context.Context, T) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}

// Told is the wire spelling of what is known of the conversation.
func Told(known client.Known) wire.ChatSaved {
	out := wire.ChatSaved{View: string(known.State), Continuity: string(known.Continuity)}
	if known.Refusal != "" {
		refusal := string(known.Refusal)
		out.Refusal = &refusal
	}
	return out
}

func done(data any) (*desktop.Outcome, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &desktop.Outcome{Status: "ok", Data: body}, nil
}

// refusal is the closed answer to a change that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*desktop.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "refused"
	if own.Kind() == failure.Unknown {
		status = "unknown"
	}
	return &desktop.Outcome{Status: status, Code: own.Code()}, nil
}
