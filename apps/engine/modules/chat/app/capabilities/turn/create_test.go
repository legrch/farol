package turn

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The claim and the admission are one critical section. Nobody else is there to
// hold the gate, so a free one was let go.
func TestAnAdmissionHoldsTheRegistry(t *testing.T) {
	r, admissions := newRegistry(t), 0
	r.chats.admitting = func() {
		admissions++
		if r.gate.TryLock() {
			r.gate.Unlock()
			t.Error("the registry was free during an admission")
		}
	}
	first := r.create(t, "create").Handle
	r.start(t, "start")
	if _, err := r.Create(context.Background(), capabilityport.NewTurn{
		OperationID: "follow",
		SessionID:   "session",
		Previous:    &first,
	}); err != nil || admissions != 3 {
		t.Fatal(err, admissions)
	}
}

// Both kinds of admission spend from one ledger.
func TestOneOfTwoConcurrentAdmissionsOfAnOperationAdmits(t *testing.T) {
	ctx := context.Background()
	create := func(r *registry) error {
		_, err := r.Create(ctx, capabilityport.NewTurn{
			OperationID: "operation",
			SessionID:   "session",
		})
		return err
	}
	start := func(r *registry) error {
		_, err := r.Start(ctx, started("operation"))
		return err
	}
	for name, pair := range map[string][2]func(*registry) error{
		"create": {create, create},
		"start":  {start, start},
		"both":   {create, start},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRegistry(t)
			var errs [2]error
			var both sync.WaitGroup
			for i, admit := range pair {
				both.Go(func() { errs[i] = admit(r) })
			}
			both.Wait()
			if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs[:]...), capabilityport.ErrOperationRefused) || len(r.chats.calls) != 1 || r.retained(t) != 1 || !r.spent(t, "operation") {
				t.Fatal(errs, r.chats.calls, r.retained(t))
			}
		})
	}
}

func TestAnOperationStaysSpentAfterAnAdmissionThatFailed(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	r.chats.live, r.chats.err = nil, errStep
	if _, err := r.Create(ctx, capabilityport.NewTurn{OperationID: "operation"}); err != errStep {
		t.Fatal("the failure was not returned as it is", err)
	}
	r.chats.live, r.chats.err = &scriptedLive{}, nil
	if _, err := r.Create(ctx, capabilityport.NewTurn{OperationID: "operation"}); err != capabilityport.ErrOperationRefused || len(r.chats.calls) != 1 {
		t.Fatal(err, r.chats.calls)
	}
}

func TestACallerThatLeftSpendsNoOperation(t *testing.T) {
	r := newRegistry(t)
	gone, leave := context.WithCancel(context.Background())
	leave()
	for _, ctx := range []context.Context{nil, gone} {
		if _, err := r.Create(ctx, capabilityport.NewTurn{OperationID: "operation"}); err != capabilityport.ErrOperationRefused || r.retained(t) != 0 {
			t.Fatal(err, r.retained(t))
		}
	}
	r.create(t, "operation")
}

func TestAConversationReturnedWithAnErrorIsRetained(t *testing.T) {
	ctx := context.Background()
	lost := errors.New("the reply was lost")
	for want, admit := range map[string]func(*registry) error{
		"create": func(r *registry) error {
			_, err := r.Create(ctx, capabilityport.NewTurn{OperationID: "operation"})
			return err
		},
		"authorized": func(r *registry) error {
			_, err := r.Start(ctx, started("operation"))
			return err
		},
		"follow": func(r *registry) error {
			previous := "previous"
			if err := r.Retain(RetainParams{
				Handle:     previous,
				Binding:    turn.TurnBinding{},
				Live:       &scriptedLive{},
				BeforeSend: nil,
			}); err != nil {
				t.Fatal(err)
			}
			_, err := r.Create(ctx, capabilityport.NewTurn{
				OperationID: "operation",
				Previous:    &previous,
			})
			return err
		},
	} {
		t.Run(want, func(t *testing.T) {
			r := newRegistry(t)
			live := &scriptedLive{}
			r.chats.live, r.chats.err = live, lost
			if err := admit(r); err != lost || len(r.chats.calls) != 1 || r.chats.calls[0] != want {
				t.Fatal(err, r.chats.calls)
			}
			// Its page still finds it, and so does its Send.
			r.chats.prepared = &r.chats.inputs[0].Binding
			handle, _, err := r.next(ctx, 0)
			if err != nil {
				t.Fatal("the admitted turn is unreachable", err)
			}
			if err := r.sendPage(ctx, handle, 0); err != nil || live.sent != 1 {
				t.Fatal(err, live.sent)
			}
		})
	}
}

func TestAnAdmissionWithoutAConversationIsUnknown(t *testing.T) {
	r := newRegistry(t)
	r.chats.live = nil
	if createResult, err := r.Create(context.Background(), capabilityport.NewTurn{OperationID: "operation"}); createResult != nil || err != errAdmissionUnknown || r.retained(t) != 0 || !r.spent(t, "operation") {
		t.Fatal(createResult, err, r.retained(t))
	}
}

func TestANewConversationIsBoundToTheOwnerAndToItsOwnTask(t *testing.T) {
	r := newRegistry(t)
	first, second := r.create(t, "first"), r.create(t, "second")
	want := turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "id-2",
		TaskEpoch:         1,
		TurnID:            "id-3",
		ParticipantID:     "id-4",
		OperationID:       "first",
		TurnGeneration:    1,
	}
	if first.Handle != "id-1" || first.Binding != want || r.chats.inputs[0].Binding != want {
		t.Fatal(first)
	}
	if second.Binding.TaskID == want.TaskID || second.Binding.ParticipantID == want.ParticipantID || second.Binding.TurnID == want.TurnID || second.Handle == first.Handle {
		t.Fatal(second)
	}
}

func TestAFollowUpInheritsItsPredecessor(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	first := r.start(t, "first")
	predecessor := r.chats.live
	r.chats.live = &scriptedLive{name: "second"}
	asked := capabilityport.NewTurn{
		OperationID: "second",
		SessionID:   "session",
		Previous:    &first.Handle,
		Prompt:      "again",
		Required:    selection.RequiredControls{Mode: true},
		Selection:   selection.Selection{ModelID: "model"},
		Resolution:  selection.ModelResolution{TranslationID: "translation"},
	}
	createResult, err := r.Create(ctx, asked)
	if err != nil {
		t.Fatal(err)
	}
	handle, binding := createResult.Handle, createResult.Binding
	second := admitted{handle, binding}
	want := first.Binding
	want.TurnID, want.OperationID, want.TurnGeneration = second.Binding.TurnID, "second", 2
	input := r.chats.inputs[1]
	if second.Binding != want || second.Binding.TurnID == first.Binding.TurnID || second.Handle == first.Handle || r.chats.previous != predecessor {
		t.Fatal(second, r.chats.previous)
	}
	if input.Binding != want || input.Prompt != asked.Prompt || input.Required != asked.Required || input.Selection != asked.Selection || input.Resolution != asked.Resolution {
		t.Fatal(input)
	}
	// It is not approved again: it keeps the model captured for the first turn.
	if len(r.consent.captured) != 1 || len(r.consent.bound) != 1 || r.entries[second.Handle].model != r.entries[first.Handle].model || r.entries[second.Handle].model == nil {
		t.Fatal("the follow-up lost the captured model", r.consent.captured)
	}
}

func TestAPredecessorThatCannotBeFollowedIsRefused(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		previous   string
		session    string
		generation uint64
	}{
		"unknown":         {"none", "session", 1},
		"another session": {"previous", "other", 1},
		"last generation": {"previous", "session", math.MaxUint64},
	} {
		r := newRegistry(t)
		binding := turn.TurnBinding{
			SessionID:      "session",
			TurnGeneration: c.generation,
		}
		if err := r.Retain(RetainParams{
			Handle:     "previous",
			Binding:    binding,
			Live:       scriptedAdmission(binding),
			BeforeSend: nil,
		}); err != nil {
			t.Fatal(err)
		}
		if createResult, err := r.Create(ctx, capabilityport.NewTurn{
			OperationID: "operation",
			SessionID:   c.session,
			Previous:    &c.previous,
		}); createResult != nil || err != errPreviousHandleRefused || len(r.chats.calls) != 0 {
			t.Fatal(name, createResult, err, r.chats.calls)
		}
	}
}

// Nothing hands an approved account a predecessor today; the admission itself
// refuses it, and an account without a captured model.
func TestAnApprovedAccountAdmitsOnlyItsOwnNewConversation(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	previous := r.create(t, "first").Handle
	r.gate.Lock()
	defer r.gate.Unlock()
	account := capabilityport.ApprovedAccount{
		Grant:      willing{},
		ApprovalID: "approval",
	}
	if out, _, err := r.admit(ctx, capabilityport.NewTurn{
		OperationID: "second",
		SessionID:   "session",
		Previous:    &previous,
	}, &approved{
		account: account,
		model:   "captured",
	}); out != "" || err != errPreviousAccountRefused {
		t.Fatal(out, err)
	}
	if out, _, err := r.admit(ctx, capabilityport.NewTurn{
		OperationID: "third",
		SessionID:   "session",
	}, &approved{account: account}); out != "" || err != errAuthorizationInvalid {
		t.Fatal(out, err)
	}
	if len(r.chats.calls) != 1 || len(r.entries) != 1 {
		t.Fatal(r.chats.calls)
	}
}
