package read

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

// owned records the command it was given and answers with err or its result.
type owned struct {
	valid     func(selection.Capture) bool
	said      any
	err       error
	prepared  readsvc.PreparePreviewResult
	sent      readsvc.SubmitPreviewResult
	discarded readsvc.DiscardPreviewResult
}

func (o *owned) PreparePreview(_ context.Context, cmd readsvc.PreparePreviewCommand) (*readsvc.PreparePreviewResult, error) {
	o.said = cmd
	return &o.prepared, o.err
}
func (o *owned) ApprovePreview(_ context.Context, cmd readsvc.ApprovePreviewCommand) error {
	o.said = cmd
	return o.err
}
func (o *owned) DiscardPreview(_ context.Context, cmd readsvc.DiscardPreviewCommand) (*readsvc.DiscardPreviewResult, error) {
	o.said = cmd
	return &o.discarded, o.err
}
func (o *owned) For(valid func(selection.Capture) bool) readsvc.Submitter {
	o.valid = valid
	return o
}

func (o *owned) SubmitPreview(_ context.Context, cmd readsvc.SubmitPreviewCommand) (*readsvc.SubmitPreviewResult, error) {
	o.said = cmd
	return &o.sent, o.err
}

var mapping = Mapping{
	Prepare: func(in *chatv1.TaskFacts, cmd *readsvc.PreparePreviewCommand) {
		cmd.Facts = task.Facts{Build: in.GetBuildId()}
	},
	Submit: func(in *chatv1.TaskFacts, cmd *readsvc.SubmitPreviewCommand) {
		cmd.Facts = task.Facts{Build: in.GetBuildId()}
	},
	Configure: func(in *chatv1.ReadSubmit, cmd *readsvc.SubmitPreviewCommand) error {
		if len(in.GetPolicy().GetHarnesses()) == 0 {
			return errors.New("no harness")
		}
		cmd.Policy = selection.TaskPolicy{DefaultHarness: in.GetPolicy().GetDefaultHarness()}
		return nil
	},
	Started: func(turn *chatv1.TurnHandle, c selection.Capture) *chatv1.TurnStarted {
		s := c.Selection
		selected := &chatv1.TurnSelection{
			Provider:  s.Provider,
			Alias:     s.Alias,
			AccountId: s.AccountID,
			ModelId:   s.ModelID,
			Effort:    s.Effort,
			Mode:      s.Mode,
		}
		return &chatv1.TurnStarted{
			Handle:    turn,
			Selection: selected,
			Required:  &chatv1.TurnControls{},
			Resolution: &chatv1.TurnResolution{
				RequestedAlias:    "a",
				RequestedExecutor: "e",
				Resolved:          selected,
				ConfigSha256:      c.Resolution.ConfigSHA256,
				TranslationId:     "i",
			},
		}
	},
}

// methods are those over owner, opened as boot does.
func methods(t *testing.T, owner Owner) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner, mapping).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, chatv1connect.ReadServicePrepareProcedure, chatv1connect.ReadServiceApproveProcedure,
		chatv1connect.ReadServiceDiscardProcedure, chatv1connect.ReadServiceSubmitProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened)
}

func callIn(ctx context.Context, t *testing.T, owner Owner, method, operation string, body any) *envelope.Outcome {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := methods(t, owner)["chat.readonly."+method].Handle(ctx, envelope.Request{
		OperationID: operation,
		Body:        raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func call(t *testing.T, owner Owner, method, operation string, body any) *envelope.Outcome {
	t.Helper()
	return callIn(context.Background(), t, owner, method, operation, body)
}

// bodies are one admitted body of each method.
func bodies() map[string]any {
	return map[string]any{
		"prepare": preparation(),
		"approve": confirmation(),
		"discard": wire.ChatReadonlyDiscard{OperationId: id},
		"submit":  sending(),
	}
}

// Preparation and discard write Chat's journal on the reader; the two that may
// wait for the page leave it.
func TestWhichMethodsLeaveTheReader(t *testing.T) {
	served := methods(t, &owned{})
	if len(served) != 4 {
		t.Fatal(len(served))
	}
	for name, concurrent := range map[string]bool{
		"prepare": false,
		"discard": false,
		"approve": true,
		"submit":  true,
	} {
		if served["chat.readonly."+name].Concurrent != concurrent {
			t.Error(name)
		}
	}
}

func TestABadCallReachesNoOwner(t *testing.T) {
	owner := &owned{}
	for name, body := range bodies() {
		for _, operation := range []string{"", "not an id", strings.Repeat("o", 500)} {
			if out := call(t, owner, name, operation, body); out.Status != "refused" || out.Code != "invalid_ingress_request" || owner.said != nil {
				t.Error(name, operation, out)
			}
		}
	}
	if out := call(t, owner, "discard", "op", wire.ChatReadonlyDiscard{OperationId: "short"}); out.Status != "refused" || owner.said != nil {
		t.Error(out)
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	owner := &owned{}
	for name, body := range bodies() {
		if out := callIn(ctx, t, owner, name, "op", body); out.Status != "unknown" || out.Code != unconfirmed || owner.said != nil {
			t.Error(name, out)
		}
	}
}
