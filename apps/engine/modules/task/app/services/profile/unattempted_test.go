package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Unattempted states that no client of the selected read was ever attempted, so
// it is true only for an unavailable refusal of an open lifetime that has
// claimed no read.
func TestUnattemptedNeedsAnUnavailableRefusalOverAnUnclaimedLifetime(t *testing.T) {
	ctx := context.Background()
	ask := func(s *Service, q UnattemptedQuery) bool {
		t.Helper()
		out, err := s.Unattempted(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return out.Unattempted
	}
	refused := UnattemptedQuery{Failure: task.ErrUnavailable}
	f := newFixture(t)
	if !ask(f.service, refused) {
		t.Fatal("untouched lifetime reported an attempt")
	}
	for _, q := range []UnattemptedQuery{{}, {Failure: task.ErrUnknown}, {Selected: true, Failure: task.ErrUnavailable}} {
		if ask(f.service, q) {
			t.Fatal("unproved refusal reported no attempt", q)
		}
	}
	held := newHandoffOver(t, f)
	if _, err := held.run(t, held.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if !ask(f.service, refused) {
		t.Fatal("a task's client was counted as the read's")
	}
	claimed, source := claimFixture(t)
	source.reader = errors.New("broken")
	claimed.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return nil, nil }
	if _, err := (&Read{Lifetime: claimed.service, Origin: ownOrigin, Source: source}).Claim(ctx, ClaimCommand{}); err != task.ErrUnavailable || ask(claimed.service, refused) {
		t.Fatal("claimed slot reported no attempt", err)
	}
	closed := newFixture(t)
	closed.closed.Store(true)
	if ask(closed.service, refused) {
		t.Fatal("closed lifetime reported no attempt")
	}
	var absent *Service
	if out, err := absent.Unattempted(ctx, refused); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}

// A lifetime whose task and observing clients are already open may still refuse its
// read before any attempt. Their clients are not the read's: were they counted,
// closing the selected read would report its refusal as a failure.
func TestARefusedReadBesideOtherClientsWasNotAttempted(t *testing.T) {
	ctx := context.Background()
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.handoff.Read(ctx, f.scope("handed"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 {
		t.Fatal("the effect and the read each hold a client", len(f.opened))
	}
	_, err := (&Read{Lifetime: f.service, Origin: ownOrigin, Source: &fixtureSource{f: f.fixture, sealErr: task.ErrUnavailable}}).Claim(ctx, ClaimCommand{})
	if err != task.ErrUnavailable {
		t.Fatal(err)
	}
	out, asked := f.service.Unattempted(ctx, UnattemptedQuery{Failure: err})
	if asked != nil || !out.Unattempted || len(f.opened) != 2 {
		t.Fatal("a read that never had a client was reported as attempted", out, asked)
	}
}
