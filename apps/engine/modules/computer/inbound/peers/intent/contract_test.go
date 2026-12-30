package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var ctx = context.Background()

// recorded is a labelled double of the read intent service.
type recorded struct {
	catalogue func() (peer.IntentCatalogue, error)
	valid     func(domain.Capture) bool
	said      any
	err       error
}

func (r *recorded) Available() bool { return r != nil }

func (r *recorded) Admit(_ context.Context, cmd app.AdmitCommand) (*app.AdmitResult, error) {
	r.said = cmd
	return &app.AdmitResult{Receipt: held}, r.err
}
func (r *recorded) Approve(_ context.Context, cmd app.ApproveCommand) (*app.ApproveResult, error) {
	r.said = cmd
	return &app.ApproveResult{}, r.err
}
func (r *recorded) For(catalogue func() (peer.IntentCatalogue, error), valid func(domain.Capture) bool) app.Resolver {
	r.catalogue, r.valid = catalogue, valid
	return r
}

func (r *recorded) Resolve(_ context.Context, cmd app.ResolveCommand) (*app.ResolveResult, error) {
	catalogue, err := r.catalogue()
	if err != nil {
		return nil, err
	}
	out, err := catalogue.Resolve(domain.Request{}, "key")
	if err != nil {
		return nil, domain.Refusal(err.Error())
	}
	if !r.valid(*out) {
		return nil, errors.New("invalid")
	}
	r.said = cmd
	return &app.ResolveResult{Capture: *out}, r.err
}
func (r *recorded) Promote(_ context.Context, cmd app.PromoteCommand) (*app.PromoteResult, error) {
	r.said = cmd
	return &app.PromoteResult{Handle: domain.Handle{ID: "handle", Binding: domain.Binding{TaskID: "task", TaskEpoch: 1, TurnGeneration: 2}}}, r.err
}
func (r *recorded) Withdraw(_ context.Context, cmd app.WithdrawCommand) (*app.WithdrawResult, error) {
	r.said = cmd
	return &app.WithdrawResult{}, r.err
}

var (
	held    = domain.Receipt{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: "1", ParticipantID: "p", TurnID: "u", Generation: "1", OperationID: "a", StoreRevision: "5"}
	receipt = Receipt(held)
	picked  = Selection{Provider: "farol", Alias: "chatgpt", AccountID: "key", ModelID: "model", Effort: "high", Mode: "standard", ToolsEnabled: true, ConnectorID: "c", ConnectorGrantID: "g"}
	capture = Capture{Selection: picked, Required: Controls{Model: true, Mode: true},
		Resolution: Resolution{RequestedAlias: "a", RequestedExecutor: "e", RequestedEffort: "f", RequestedMode: "m", Resolved: picked, ConfigSHA256: "d", TranslationID: "i"}}
	port = domain.Capture{Selection: domain.Selection(picked), Required: domain.Controls{Model: true, Mode: true},
		Resolution: domain.Resolution{RequestedAlias: "a", RequestedExecutor: "e", RequestedEffort: "f", RequestedMode: "m", Resolved: domain.Selection(picked), ConfigSHA256: "d", TranslationID: "i"}}
)

func every(c *Contract) map[string]func() error {
	return map[string]func() error{
		"admit": func() error {
			_, err := c.Admit(ctx, AdmitRequest{OperationID: "a", Publication: Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", WorkspaceID: "w", Digest: "d"})
			return err
		},
		"approve": func() error {
			_, err := c.Approve(ctx, ApproveRequest{OperationID: "b", Receipt: receipt, ConfirmedPrincipalKey: "key", State: "observed", Source: "page", PrincipalKey: "key", ObservedAtMillis: 1, ExpiresAtMillis: 20})
			return err
		},
		"resolve": func() error {
			_, err := c.Resolve(ctx, ResolveRequest{OperationID: "c", Receipt: receipt, Digest: [32]byte{1}, Select: func(string) (*Capture, error) { return &capture, nil }})
			return err
		},
		"promote": func() error {
			_, err := c.Promote(ctx, PromoteRequest{OperationID: "d", Receipt: receipt, Capture: capture, Prompt: "prompt"})
			return err
		},
		"withdraw": func() error {
			_, err := c.Withdraw(ctx, WithdrawRequest{OperationID: "e", Receipt: receipt})
			return err
		},
	}
}

func TestEveryCallReachesTheOwnerWhole(t *testing.T) {
	owner := &recorded{}
	want := map[string]any{
		"admit":    app.AdmitCommand{OperationID: "a", Publication: wire.Publication{Fence: "7"}, SessionID: "s", TaskID: "t", TurnID: "u", WorkspaceIDs: []string{"w"}, Digest: "d"},
		"approve":  app.ApproveCommand{OperationID: "b", Receipt: held, Approval: app.Approval{ConfirmedPrincipalKey: "key", State: "observed", Source: "page", PrincipalKey: "key", ObservedAtMillis: "1", ExpiresAtMillis: "20"}},
		"resolve":  app.ResolveCommand{OperationID: "c", Receipt: held, Digest: [32]byte{1}},
		"promote":  app.PromoteCommand{OperationID: "d", Receipt: held, Promotion: domain.Promotion{Selection: port.Selection, Resolution: port.Resolution, Required: port.Required, Prompt: "prompt"}},
		"withdraw": app.WithdrawCommand{OperationID: "e", Receipt: held},
	}
	for name, call := range every(New(owner)) {
		if err := call(); err != nil || !reflect.DeepEqual(owner.said, want[name]) {
			t.Errorf("%s: %+v %v", name, owner.said, err)
		}
	}
	out, err := New(owner).Admit(ctx, AdmitRequest{})
	if err != nil || out.Receipt != receipt {
		t.Fatal(out, err)
	}
}

// Only the service's own refusals say that nothing changed; a withdrawal has
// none.
func TestOnlyAKnownRefusalIsOne(t *testing.T) {
	refusal, lost := domain.Refusal("read_intent_no"), errors.New("lost")
	owner := &recorded{}
	for name, call := range every(New(owner)) {
		owner.err = refusal
		kind := failure.Refused
		if name == "withdraw" {
			kind = failure.Unknown
		}
		if err := call(); failure.Of(err) != kind || err.Error() != "read_intent_no" || !errors.Is(err, refusal) {
			t.Error(name, err)
		}
		owner.err = lost
		if err := call(); err != lost {
			t.Error(name, err)
		}
	}
}

func TestAnAbsentServiceRefusesEveryCall(t *testing.T) {
	var none *Contract
	for _, contract := range []*Contract{none, New(nil), New(app.Previews{})} {
		for name, call := range every(contract) {
			if err := call(); failure.Of(err) != failure.Refused {
				t.Error(name, err)
			}
		}
	}
}
