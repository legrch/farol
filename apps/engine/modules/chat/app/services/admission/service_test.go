package admission

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ownerFixture supplies an injected live-owner gate over the real pure Queue.
// Its committed flag is synthetic, not durable journal or native admission proof.
// This fixture is never constructed by boot or a production provider adapter.
type ownerFixture struct {
	mu        sync.Mutex
	fixed     turn.TurnBinding
	current   *capability.CurrentTurn
	queue     *turn.Queue
	before    error
	after     error
	enter     func()
	callbacks int
	ignore    bool
}

func fixture(t *testing.T) (*ownerFixture, *Service) {
	t.Helper()
	fixed := turn.TurnBinding{ProfileID: "fixture-profile", BackendGeneration: "fixture-backend",
		OwnerID: "fixture-owner", SessionID: "fixture-session", TaskID: "fixture-task",
		TaskEpoch: 9, ParticipantID: "fixture-participant", TurnID: "fixture-turn",
		OperationID: "fixture-operation", TurnGeneration: 7}
	q, err := turn.NewQueue(fixed.ProfileID, fixed.BackendGeneration)
	if err != nil {
		t.Fatal(err)
	}
	view, err := q.Admit(identity(fixed), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	owner := &ownerFixture{fixed: fixed, queue: q, callbacks: 1,
		current: &capability.CurrentTurn{Binding: fixed, Turn: view, Persistence: capability.Committed}}
	service, err := New(owner)
	if err != nil {
		t.Fatal(err)
	}
	return owner, service
}

func (o *ownerFixture) Binding() turn.TurnBinding { return o.fixed }
func (o *ownerFixture) WithCurrent(_ context.Context, inspect func(*capability.CurrentTurn) error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.before != nil {
		return o.before
	}
	if o.enter != nil {
		o.enter()
	}
	for n := 0; n < o.callbacks; n++ {
		var view *capability.CurrentTurn
		if o.current != nil {
			independent := *o.current
			view = &independent
		}
		if err := inspect(view); err != nil && !o.ignore {
			return err
		}
	}
	return o.after
}

func TestCancelledAndInvalidReaderCannotInspect(t *testing.T) {
	_, service := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := withCurrent(service, ctx, func(*TaskBinding) error { t.Fatal("cancelled inspect"); return nil }); !errors.Is(err, Cancelled) {
		t.Fatal(err)
	}
	if err := withCurrent(service, context.Background(), nil); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if err := withCurrent(service, nil, func(*TaskBinding) error { return nil }); !errors.Is(err, Invalid) {
		t.Fatal(err)
	}
	if s, err := New(nil); s != nil || !errors.Is(err, Unavailable) {
		t.Fatal(s, err)
	}
	owner, _ := fixture(t)
	owner.fixed.ParticipantID = ""
	if s, err := New(owner); s != nil || !errors.Is(err, Invalid) {
		t.Fatal(s, err)
	}
}

// This is an injected application projection over actual pure Queue transitions,
// not a provider/journal fixture. A result withdraws membership independently of
// browser disposal, delivery acknowledgement and eventual slot reuse.
