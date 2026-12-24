package read

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

// owned records the command it was given and answers with err or its result.
type owned struct {
	said     any
	err      error
	prepared service.PrepareResult
	sent     service.SubmitResult
}

func (o *owned) Prepare(_ context.Context, cmd service.PrepareCommand) (*service.PrepareResult, error) {
	o.said = cmd
	return &o.prepared, o.err
}
func (o *owned) Approve(_ context.Context, cmd service.ApproveCommand) (*service.ApproveResult, error) {
	o.said = cmd
	return &service.ApproveResult{}, o.err
}
func (o *owned) Discard(_ context.Context, cmd service.DiscardCommand) (*service.DiscardResult, error) {
	o.said = cmd
	return &service.DiscardResult{}, o.err
}
func (o *owned) Submit(_ context.Context, cmd service.SubmitCommand) (*service.SubmitResult, error) {
	o.said = cmd
	return &o.sent, o.err
}

var mapping = Mapping{
	Facts: func(body wire.ChatTaskFacts) task.Facts { return task.Facts{Build: body.BuildId} },
	Models: func(policy wire.ChatModelPolicy, _ []wire.ChatBrowserModelProfile) (client.ModelPolicy, []client.BrowserModelProfile, error) {
		if len(policy.Harnesses) == 0 {
			return client.ModelPolicy{}, nil, errors.New("no harness")
		}
		return client.ModelPolicy{DefaultHarness: policy.DefaultHarness}, nil, nil
	},
	Capture: func(c client.ModelSelectionCapture) (wire.BrowserSelection, wire.BrowserResolution, wire.BrowserRequiredControls) {
		selected := wire.BrowserSelection{Provider: c.Selection.Provider, Alias: c.Selection.Alias, AccountId: c.Selection.AccountID, ModelId: c.Selection.ModelID, Effort: c.Selection.Effort, Mode: c.Selection.Mode}
		return selected, wire.BrowserResolution{RequestedAlias: "a", RequestedExecutor: "e", Resolved: selected, ConfigSHA256: c.Resolution.ConfigSHA256, TranslationId: "i"}, wire.BrowserRequiredControls{}
	},
}

func call(t *testing.T, owner Owner, method, operation string, body any) *desktop.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Methods(owner, mapping)["chat.readonly."+method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: raw})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Preparation and discard write Chat's journal on the reader; the two that may
// wait for the page leave it.
func TestWhichMethodsLeaveTheReader(t *testing.T) {
	methods := Methods(&owned{}, mapping)
	if len(methods) != 4 {
		t.Fatal(len(methods))
	}
	for name, concurrent := range map[string]bool{"prepare": false, "discard": false, "approve": true, "submit": true} {
		if methods["chat.readonly."+name].Concurrent != concurrent {
			t.Error(name)
		}
	}
}

func TestADiscardIsAnsweredByItsKind(t *testing.T) {
	body := wire.ChatReadonlyDiscard{OperationId: id}
	for _, row := range []struct {
		err          error
		status, code string
	}{
		{nil, "ok", ""},
		{failure.New(failure.Refused, "NO"), "refused", "NO"},
		{failure.New(failure.Unknown, "LOST"), "unknown", "LOST"},
		{failure.New(failure.Unavailable, "AWAY"), "unknown", "AWAY"},
		{errors.New("private detail"), "unknown", unconfirmed},
	} {
		owner := &owned{err: row.err}
		if out := call(t, owner, "discard", "op", body); out.Status != row.status || out.Code != row.code || owner.said != (service.DiscardCommand{ID: id}) {
			t.Error(row, out)
		}
	}
}

func TestABadCallReachesNoOwner(t *testing.T) {
	owner := &owned{}
	for operation, body := range map[string]any{"": wire.ChatReadonlyDiscard{OperationId: id}, "op": wire.ChatReadonlyDiscard{OperationId: "short"}} {
		if out := call(t, owner, "discard", operation, body); out.Status != "refused" || owner.said != nil {
			t.Error(out)
		}
	}
}
