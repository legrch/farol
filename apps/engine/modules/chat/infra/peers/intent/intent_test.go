package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainread "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	domainturn "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	computer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

var (
	ctx     = context.Background()
	errLost = errors.New("lost")
	receipt = peer.ReadReceipt{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: "1", ParticipantID: "p", TurnID: "u", Generation: "2", OperationID: "a", StoreRevision: "5"}
	picked  = selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "key", ModelID: "model", Effort: "high", Mode: "standard"}
	capture = selection.Capture{Selection: picked, Required: selection.RequiredControls{Model: true, Effort: true},
		Resolution: selection.ModelResolution{RequestedAlias: "a", RequestedExecutor: "e", RequestedEffort: "f", RequestedMode: "m", Resolved: picked, ConfigSHA256: "d", TranslationID: "i"}}
)

// recorded is a labelled double of Computer's published contract.
type recorded struct {
	said any
	err  error
}

func (r *recorded) Admit(_ context.Context, in computer.AdmitRequest) (*computer.AdmitResponse, error) {
	r.said = in
	return &computer.AdmitResponse{Receipt: computer.Receipt(receipt)}, r.err
}
func (r *recorded) Approve(_ context.Context, in computer.ApproveRequest) (*computer.ApproveResponse, error) {
	r.said = in
	return &computer.ApproveResponse{}, r.err
}
func (r *recorded) Resolve(_ context.Context, in computer.ResolveRequest) (*computer.ResolveResponse, error) {
	out, err := in.Select("key")
	if err != nil {
		return nil, err
	}
	in.Select = nil
	r.said = in
	return &computer.ResolveResponse{Capture: *out}, r.err
}
func (r *recorded) Promote(_ context.Context, in computer.PromoteRequest) (*computer.PromoteResponse, error) {
	r.said = in
	return &computer.PromoteResponse{HandleID: "handle", Binding: computer.Binding{TaskID: "t", TaskEpoch: 1}}, r.err
}
func (r *recorded) Withdraw(_ context.Context, in computer.WithdrawRequest) (*computer.WithdrawResponse, error) {
	r.said = in
	return &computer.WithdrawResponse{}, r.err
}

func calls(p *Peer) map[string]func() error {
	choose := func(account string) (selection.Capture, error) {
		if account != "key" {
			return selection.Capture{}, errLost
		}
		return capture, nil
	}
	return map[string]func() error{
		"admit": func() error {
			got, err := p.Admit(ctx, peer.ReadAdmission{OperationID: "a", Publication: domainread.Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", Workspace: "w", Digest: "d"})
			if err == nil && got != receipt {
				return errors.New("crossed receipt")
			}
			return err
		},
		"approve": func() error {
			return p.Approve(ctx, "b", receipt, "key", approval.AccountObservation{State: "observed", Source: "page", PrincipalKey: "key", ObservedAtMillis: 1, ExpiresAtMillis: 2})
		},
		"resolve": func() error {
			got, err := p.Resolve(ctx, "c", receipt, [32]byte{1}, choose)
			if err == nil && got != capture {
				return errors.New("crossed capture")
			}
			return err
		},
		"promote": func() error {
			got, busy, err := p.Promote(ctx, "d", receipt, capture, "prompt")
			if err == nil && (busy || got != domainread.Turn{HandleID: "handle", Binding: domainturn.TurnBinding{TaskID: "t", TaskEpoch: 1}}) {
				return errors.New("crossed turn")
			}
			return err
		},
		"withdraw": func() error { return p.Withdraw(ctx, "e", receipt) },
	}
}

func TestEveryCallReachesComputerWholeAndKeepsItsError(t *testing.T) {
	owner := &recorded{}
	same := computer.Receipt(receipt)
	want := map[string]any{
		"admit":    computer.AdmitRequest{OperationID: "a", Publication: computer.Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", WorkspaceID: "w", Digest: "d"},
		"approve":  computer.ApproveRequest{OperationID: "b", Receipt: same, ConfirmedPrincipalKey: "key", State: "observed", Source: "page", PrincipalKey: "key", ObservedAtMillis: 1, ExpiresAtMillis: 2},
		"resolve":  computer.ResolveRequest{OperationID: "c", Receipt: same, Digest: [32]byte{1}},
		"promote":  computer.PromoteRequest{OperationID: "d", Receipt: same, Capture: given(capture), Prompt: "prompt"},
		"withdraw": computer.WithdrawRequest{OperationID: "e", Receipt: same},
	}
	for name, call := range calls(New(owner, nil, nil)) {
		owner.err = nil
		if err := call(); err != nil || !reflect.DeepEqual(owner.said, want[name]) {
			t.Errorf("%s: %+v %v", name, owner.said, err)
		}
		owner.err = errLost
		if err := call(); err != errLost {
			t.Error(name, err)
		}
	}
}

func TestAModelThatWasNotChosenIsNoCapture(t *testing.T) {
	_, err := New(&recorded{}, nil, nil).Resolve(ctx, "c", receipt, [32]byte{}, func(string) (selection.Capture, error) { return selection.Capture{}, errLost })
	if err != errLost {
		t.Fatal(err)
	}
}

// Only the refusal of a writer at work leaves the preview to be sent later.
func TestOnlyABusyChatIsBusy(t *testing.T) {
	for _, row := range []struct {
		err  error
		busy bool
	}{
		{failure.New(failure.Refused, busyCode), true},
		{failure.New(failure.Unknown, busyCode), false},
		{failure.New(failure.Refused, "read_intent_withdrawn"), false},
		{errors.New(busyCode), false},
	} {
		if _, busy, err := New(&recorded{err: row.err}, nil, nil).Promote(ctx, "d", receipt, capture, "prompt"); busy != row.busy || err != row.err {
			t.Error(row.err, busy, err)
		}
	}
}

func TestAFileIsReadAsTheAdmittedTurn(t *testing.T) {
	var asked workspace.ReadRequest
	mint := func() (string, error) { return "call", nil }
	fetched := func(change func(*workspace.ReadResponse), err error) *Peer {
		return New(&recorded{}, func(_ context.Context, in workspace.ReadRequest) (*workspace.ReadResponse, error) {
			asked = in
			out := &workspace.ReadResponse{TaskID: in.TaskID, TurnID: in.TurnID, CallID: in.CallID, WorkspaceID: in.WorkspaceID, RelativePath: in.RelativePath, Text: "text", Bytes: 4}
			change(out)
			return out, err
		}, mint)
	}
	keep := func(*workspace.ReadResponse) {}
	got, err := fetched(keep, nil).Read(ctx, receipt, "w", "note.md")
	if err != nil || got != (peer.ReadFile{Text: "text", Bytes: 4}) {
		t.Fatal(got, err)
	}
	if asked != (workspace.ReadRequest{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: 1, ParticipantID: "p", TurnID: "u", Generation: 2, CallID: "call", WorkspaceID: "w", RelativePath: "note.md"}) {
		t.Fatal(asked)
	}
	refused := &workspace.Failure{Code: "WORKSPACE_NOT_TEXT", Source: "native-workspace", Retry: "never"}
	if got, err := fetched(keep, refused).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_NOT_TEXT" {
		t.Fatal(got, err)
	}
	excluded := &workspace.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "computer-approval", Retry: "never", Excluded: true}
	if got, err := fetched(keep, excluded).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_PATH_EXCLUDED" {
		t.Fatal(got, err)
	}
	if got, err := fetched(keep, errLost).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || err != errLost {
		t.Fatal(got, err)
	}
	for _, cross := range []func(*workspace.ReadResponse){
		func(r *workspace.ReadResponse) { r.CallID = "other" }, func(r *workspace.ReadResponse) { r.TaskID = "other" }, func(r *workspace.ReadResponse) { r.RelativePath = "other" },
	} {
		if got, err := fetched(cross, nil).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || err != errCrossed {
			t.Fatal(got, err)
		}
	}
	if _, err := New(&recorded{}, nil, func() (string, error) { return "", errLost }).Read(ctx, receipt, "w", "p"); err != errLost {
		t.Fatal(err)
	}
}
