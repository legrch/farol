// Package read is the desktop adapter of the read-only ChatGPT task: the
// chat.readonly.* methods over its one owner. The desktop app picks the file,
// observes the account on the page and shows the preview; every other step is
// taken here.
//
// An "ok" answer is done, a "refused" one sent nothing and an "unknown" one may
// have. No answer and no code carries a prompt or the text of a file.
package read

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// unconfirmed is the code of an unknown answer that names none of its own.
const unconfirmed = "CHATGPT_CONVERSATION_UNCONFIRMED"

// Owner is the consumer-owned view of the read-only task's owner.
type Owner interface {
	Prepare(context.Context, service.PrepareCommand) (*service.PrepareResult, error)
	Approve(context.Context, service.ApproveCommand) (*service.ApproveResult, error)
	Discard(context.Context, service.DiscardCommand) (*service.DiscardResult, error)
	Submit(context.Context, service.SubmitCommand) (*service.SubmitResult, error)
}

// Mapping is the wire values that other adapters of Chat own. Composition
// supplies their maps.
type Mapping struct {
	Facts   func(wire.ChatTaskFacts) task.Facts
	Models  func(wire.ChatModelPolicy, []wire.ChatBrowserModelProfile) (client.ModelPolicy, []client.BrowserModelProfile, error)
	Capture func(client.ModelSelectionCapture) (wire.BrowserSelection, wire.BrowserResolution, wire.BrowserRequiredControls)
}

// Methods exposes the owner of the read-only task. Preparation and discard write
// Chat's journal and stay on the pipe reader: a browser reply that is read
// during such a write can resume an observation against a pending Chat writer,
// which fences Chat. Approval and Send may wait for that reader, so they leave
// it.
//
// So submit withdraws a preview that is over off the reader. No observation can
// be resumed then: the desktop admits no preview and no Send beside a running
// conversation, whose page is the only one that is observed. Its tests hold it to
// that in apps/desktop/configuration/chatgpt.test.ts ("the saved conversation
// between a preview and its Send").
func Methods(owner Owner, mapping Mapping) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.readonly.prepare": prepare(owner, mapping),
		"chat.readonly.approve": approve(owner),
		"chat.readonly.discard": discard(owner),
		"chat.readonly.submit":  submit(owner, mapping),
	}
}

// effect is a method that may change something. The body is strict JSON of the
// closed wire shape before it is decoded.
func effect[T any](shape string, handle func(context.Context, string, T) (any, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if !envelope.ValidID(r.OperationID) || envelope.DecodeBody(r, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		answer, err := handle(ctx, r.OperationID, body)
		if err != nil {
			return failed(err), nil
		}
		data, err := json.Marshal(answer)
		if err != nil {
			return nil, err
		}
		return &envelope.Outcome{Status: "ok", Data: data}, nil
	}}
}

// failed is the closed answer to a call that was not done. Its kind says whether
// something may have happened; a failure of no kind may have.
func failed(err error) *envelope.Outcome {
	code := unconfirmed
	var own *failure.Error
	if errors.As(err, &own) {
		code = own.Code()
	}
	if failure.Of(err) == failure.Refused {
		return &envelope.Outcome{Status: "refused", Code: code}
	}
	return &envelope.Outcome{Status: "unknown", Code: code}
}
