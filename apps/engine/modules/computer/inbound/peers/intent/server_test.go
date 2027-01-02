package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

var ctx = context.Background()

// recorded is a labelled double of the read intent service.
type recorded struct {
	catalogue func() (peerport.IntentCatalogue, error)
	valid     func(intent.Capture) bool
	said      any
	err       error
}

func (r *recorded) Available() bool { return r != nil }

func (r *recorded) AdmitIntent(_ context.Context, cmd intentsvc.AdmitIntentCommand) (*intentsvc.AdmitIntentResult, error) {
	r.said = cmd
	return &intentsvc.AdmitIntentResult{Receipt: held}, r.err
}
func (r *recorded) ApproveIntent(_ context.Context, cmd intentsvc.ApproveIntentCommand) (*intentsvc.ApproveIntentResult, error) {
	r.said = cmd
	return &intentsvc.ApproveIntentResult{}, r.err
}
func (r *recorded) For(catalogue func() (peerport.IntentCatalogue, error), valid func(intent.Capture) bool) intentsvc.Resolver {
	r.catalogue, r.valid = catalogue, valid
	return r
}

func (r *recorded) ResolveSelection(_ context.Context, cmd intentsvc.ResolveSelectionCommand) (*intentsvc.ResolveSelectionResult, error) {
	catalogue, err := r.catalogue()
	if err != nil {
		return nil, err
	}
	out, err := catalogue.Resolve(peerport.ResolveParams{
		Request: intent.Request{},
		Account: "key",
	})
	if err != nil {
		return nil, domain.IntentRefusal(err.Error())
	}
	if !r.valid(*out) {
		return nil, errors.New("invalid")
	}
	r.said = cmd
	return &intentsvc.ResolveSelectionResult{Capture: *out}, r.err
}
func (r *recorded) PromoteIntent(_ context.Context, cmd intentsvc.PromoteIntentCommand) (*intentsvc.PromoteIntentResult, error) {
	r.said = cmd
	return &intentsvc.PromoteIntentResult{Handle: intent.Handle{
		ID: "handle",
		Binding: intent.Binding{
			TaskID:         "task",
			TaskEpoch:      1,
			TurnGeneration: 2,
		},
	}}, r.err
}
func (r *recorded) WithdrawIntent(_ context.Context, cmd intentsvc.WithdrawIntentCommand) error {
	r.said = cmd
	return r.err
}

var (
	held = intent.Receipt{
		OwnerID:       "o",
		SessionID:     "s",
		TaskID:        "t",
		TaskEpoch:     "1",
		ParticipantID: "p",
		TurnID:        "u",
		Generation:    "1",
		OperationID:   "a",
		StoreRevision: "5",
	}
	receipt = Receipt(held)
	picked  = Selection{
		Provider:         "farol",
		Alias:            "chatgpt",
		AccountID:        "key",
		ModelID:          "model",
		Effort:           "high",
		Mode:             "standard",
		ToolsEnabled:     true,
		ConnectorID:      "c",
		ConnectorGrantID: "g",
	}
	capture = Capture{
		Selection: picked,
		Required: Controls{
			Model: true,
			Mode:  true,
		},
		Resolution: Resolution{
			RequestedAlias:    "a",
			RequestedExecutor: "e",
			RequestedEffort:   "f",
			RequestedMode:     "m",
			Resolved:          picked,
			ConfigSHA256:      "d",
			TranslationID:     "i",
		},
	}
	port = intent.Capture{
		Selection: intent.Selection(picked),
		Required: intent.Controls{
			Model: true,
			Mode:  true,
		},
		Resolution: intent.Resolution{
			RequestedAlias:    "a",
			RequestedExecutor: "e",
			RequestedEffort:   "f",
			RequestedMode:     "m",
			Resolved:          intent.Selection(picked),
			ConfigSHA256:      "d",
			TranslationID:     "i",
		},
	}
)

func every(c *Server) map[string]func() error {
	return map[string]func() error{
		"admit": func() error {
			_, err := c.Admit(ctx, AdmitRequest{
				OperationID: "a",
				Publication: Publication{Fence: "7"},
				SessionID:   "s",
				TaskID:      "t",
				TurnID:      "u",
				WorkspaceID: "w",
				Digest:      "d",
			})
			return err
		},
		"approve": func() error {
			_, err := c.Approve(ctx, ApproveRequest{
				OperationID:           "b",
				Receipt:               receipt,
				ConfirmedPrincipalKey: "key",
				State:                 "observed",
				Source:                "page",
				PrincipalKey:          "key",
				ObservedAtMillis:      1,
				ExpiresAtMillis:       20,
			})
			return err
		},
		"resolve": func() error {
			_, err := c.Resolve(ctx, ResolveRequest{
				OperationID: "c",
				Receipt:     receipt,
				Digest:      [32]byte{1},
				Select:      func(string) (*Capture, error) { return &capture, nil },
			})
			return err
		},
		"promote": func() error {
			_, err := c.Promote(ctx, PromoteRequest{
				OperationID: "d",
				Receipt:     receipt,
				Capture:     capture,
				Prompt:      "prompt",
			})
			return err
		},
		"withdraw": func() error {
			_, err := c.Withdraw(ctx, WithdrawRequest{
				OperationID: "e",
				Receipt:     receipt,
			})
			return err
		},
	}
}

func TestEveryCallReachesTheOwnerWhole(t *testing.T) {
	owner := &recorded{}
	want := map[string]any{
		"admit": intentsvc.AdmitIntentCommand{
			OperationID:  "a",
			Publication:  identity.Publication{Fence: "7"},
			SessionID:    "s",
			TaskID:       "t",
			TurnID:       "u",
			WorkspaceIDs: []string{"w"},
			Digest:       "d",
		},
		"approve": intentsvc.ApproveIntentCommand{
			OperationID: "b",
			Receipt:     held,
			Confirmation: intentsvc.Confirmation{
				ConfirmedPrincipalKey: "key",
				State:                 "observed",
				Source:                "page",
				PrincipalKey:          "key",
				ObservedAtMillis:      "1",
				ExpiresAtMillis:       "20",
			},
		},
		"resolve": intentsvc.ResolveSelectionCommand{OperationID: "c", Receipt: held, Digest: [32]byte{1}},
		"promote": intentsvc.PromoteIntentCommand{
			OperationID: "d",
			Receipt:     held,
			Promotion: intent.Promotion{
				Selection:  port.Selection,
				Resolution: port.Resolution,
				Required:   port.Required,
				Prompt:     "prompt",
			},
		},
		"withdraw": intentsvc.WithdrawIntentCommand{OperationID: "e", Receipt: held},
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
	refusal, lost := domain.IntentRefusal("read_intent_no"), errors.New("lost")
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
	var none *Server
	for _, contract := range []*Server{none, New(nil), New(intentsvc.Previews{})} {
		for name, call := range every(contract) {
			if err := call(); failure.Of(err) != failure.Refused {
				t.Error(name, err)
			}
		}
	}
}
