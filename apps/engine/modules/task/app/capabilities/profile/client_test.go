package profile

import (
	"context"
	"errors"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestHandoffBuildFailureNeverRegistersClient(t *testing.T) {
	for _, effects := range []bool{false, true} {
		f := newHandoffFixture(t)
		f.profile.d.Turns = buildFunc(func(capabilityport.SelectedJournal, clientport.ProfileClient, peerport.Authority, bool) (capabilityport.HandoffTurn, error) {
			if len(f.profile.clients) != 0 {
				t.Fatal("provisional client visible")
			}
			return nil, domain.ErrInvalid
		})
		var err error
		if effects {
			_, err = f.run(t, f.scope("task"), task.Create)
		} else {
			err = f.profile.Read(context.Background(), f.scope("task"), nil)
		}
		if err != domain.ErrInvalid || len(f.opened) != 1 || f.opened[0].closes != 1 || len(f.retained(t).Clients) != 0 {
			t.Fatal(err, f.events)
		}
	}
}

func TestHandoffBuilderPanicClosesTheProvisionalClientAndUnlocks(t *testing.T) {
	for _, path := range []string{"effect", "read"} {
		t.Run(path, func(t *testing.T) {
			f := newHandoffFixture(t)
			fault := errors.New("builder panic")
			f.profile.d.Turns = buildFunc(func(capabilityport.SelectedJournal, clientport.ProfileClient, peerport.Authority, bool) (capabilityport.HandoffTurn, error) {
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
					_ = f.profile.Read(ctx, f.scope("task"), nil)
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
			if len(f.opened) != 1 || f.opened[0].closes != 1 || f.opened[0].abandoned || len(f.profile.clients) != 0 {
				t.Fatal("provisional client leaked", f.events)
			}
			if err := f.profile.Close(ctx); err != nil || f.opened[0].closes != 1 {
				t.Fatal("lifetime cleanup failed", err, f.events)
			}
		})
	}
}

func TestHandoffGrantIsSealedBeforeOpeningTheClient(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		scope.Grant.Authority = &fixtureAuthority{
			f:       f.fixture,
			recheck: domain.ErrIdentity,
		}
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
	if err := f.grant(context.Background(), fixtureBinding()); err != domain.ErrIdentity {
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
	if err := f.profile.Read(context.Background(), f.scope("other"), nil); err != domain.ErrUnavailable || f.opened[0].closes != 0 {
		t.Fatal("a registered client was taken or closed", err, f.opened[0].closes)
	}
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) { return c, errors.New("refused") }
	if err := f.profile.Read(context.Background(), f.scope("third"), nil); err != domain.ErrUnavailable || f.opened[len(f.opened)-1].closes != 1 {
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
	f.profile.d.Turns = buildFunc(func(capabilityport.SelectedJournal, clientport.ProfileClient, peerport.Authority, bool) (capabilityport.HandoffTurn, error) {
		return nil, domain.ErrInvalid
	})
	if _, err := f.run(t, f.scope("task"), task.Create); err != domain.ErrInvalid {
		t.Fatal("the close failure replaced the refusal", err)
	}
	for range 2 {
		if err := f.profile.Close(context.Background()); !errors.Is(err, stuck) {
			t.Fatal("the failed close was forgotten", err)
		}
	}
	if f.opened[0].closes != 1 {
		t.Fatal("the close was repeated", f.opened[0].closes)
	}
}

func TestReleaseJoinsTheOriginalRetirement(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	started, resume := make(chan struct{}), make(chan struct{})
	failure := errors.New("cleanup failed")
	c := &observedClient{close: func() error {
		close(started)
		<-resume
		return failure
	}}
	f.profile.clients[c] = registration{purpose: handoffRead}
	done := make(chan error, 2)
	go func() { done <- f.profile.release(ctx, c) }()
	<-started
	go func() { done <- f.profile.release(ctx, c) }()
	close(resume)
	if <-done != failure || <-done != failure {
		t.Fatal("a release lost the cleanup failure")
	}
	if err := f.profile.Close(ctx); !errors.Is(err, failure) || c.closes.Load() != 1 {
		t.Fatal("Close lost the original retirement", err, c.closes.Load())
	}
}
