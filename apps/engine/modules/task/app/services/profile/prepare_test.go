package profile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestHandoffBuildFailureNeverRegistersClient(t *testing.T) {
	for _, effects := range []bool{false, true} {
		f := newHandoffFixture(t)
		f.handoff.turns = buildFunc(func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error) {
			if len(f.service.clients) != 0 {
				t.Fatal("provisional client visible")
			}
			return nil, task.ErrInvalid
		})
		var err error
		if effects {
			_, err = f.run(t, f.scope("task"), task.Create)
		} else {
			err = f.handoff.Read(context.Background(), f.scope("task"), nil)
		}
		if err != task.ErrInvalid || len(f.opened) != 1 || f.opened[0].closes != 1 || len(f.retained(t).Clients) != 0 {
			t.Fatal(err, f.events)
		}
	}
}

func TestHandoffBuilderPanicClosesTheProvisionalClientAndUnlocks(t *testing.T) {
	for _, path := range []string{"effect", "read"} {
		t.Run(path, func(t *testing.T) {
			f := newHandoffFixture(t)
			fault := errors.New("builder panic")
			f.handoff.turns = buildFunc(func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error) {
				f.held()
				panic(fault)
			})
			ctx := context.Background()
			done := make(chan any, 1)
			go func() {
				defer func() { done <- recover() }()
				if path == "effect" {
					_, _ = f.run(t, f.scope("task"), task.Create)
				} else {
					_ = f.handoff.Read(ctx, f.scope("task"), nil)
				}
			}()
			select {
			case got := <-done:
				if got != fault {
					t.Fatal("builder panic lost", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("claim release blocked after panic")
			}
			if !f.gate.TryLock() {
				t.Fatal("builder left the lifetime locked")
			}
			f.gate.Unlock()
			if len(f.opened) != 1 || f.opened[0].closes != 1 || f.opened[0].abandoned || len(f.service.clients) != 0 {
				t.Fatal("provisional client leaked", f.events)
			}
			if _, err := f.service.Close(ctx, CloseCommand{}); err != nil || f.opened[0].closes != 1 {
				t.Fatal("lifetime cleanup failed", err, f.events)
			}
		})
	}
}

func TestHandoffGrantIsSealedBeforeOpeningTheClient(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		scope.Grant.Authority = &fixtureAuthority{f: f.fixture, recheck: task.ErrIdentity}
		return c, nil
	}
	if _, err := f.run(t, scope, task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.grant(context.Background(), fixtureBinding()); err != nil {
		t.Fatal("the caller changed an existing grant", err)
	}
	if _, err := f.run(t, scope, task.Message); err != nil {
		t.Fatal(err)
	}
	if err := f.grant(context.Background(), fixtureBinding()); err != task.ErrIdentity {
		t.Fatal("the next operation kept an old grant", err)
	}
}

// The lifetime closes a client only while no task holds it: one that a factory
// hands out again stays with its task, and one that comes with an error goes.
func TestHandoffNeverClosesARegisteredClientFromAnotherOpening(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return f.opened[0], nil }
	if err := f.handoff.Read(context.Background(), f.scope("other"), nil); err != task.ErrUnavailable || f.opened[0].closes != 0 {
		t.Fatal("a registered client was taken or closed", err, f.opened[0].closes)
	}
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) { return c, errors.New("refused") }
	if err := f.handoff.Read(context.Background(), f.scope("third"), nil); err != task.ErrUnavailable || f.opened[len(f.opened)-1].closes != 1 {
		t.Fatal("the client of a failed opening stayed open", err)
	}
}

// A failed close is kept like any other: the lifetime's Close reports it and
// does not try again.
func TestHandoffKeepsTheFailedCloseForClose(t *testing.T) {
	f := newHandoffFixture(t)
	stuck := errors.New("client would not close")
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		c.(*fixtureClient).err = stuck
		return c, nil
	}
	f.handoff.turns = buildFunc(func(repo.SelectedJournal, clientport.ProfileClient, peer.Authority, bool) (capability.HandoffTurn, error) {
		return nil, task.ErrInvalid
	})
	if _, err := f.run(t, f.scope("task"), task.Create); err != task.ErrInvalid {
		t.Fatal("the close failure replaced the refusal", err)
	}
	for range 2 {
		if out, err := f.service.Close(context.Background(), CloseCommand{}); out != nil || !errors.Is(err, stuck) {
			t.Fatal("the failed close was forgotten", out, err)
		}
	}
	if f.opened[0].closes != 1 {
		t.Fatal("the close was repeated", f.opened[0].closes)
	}
}
