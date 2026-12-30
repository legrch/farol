package connector_test

import (
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
)

func TestConnectorReleaseThenResumeKeepsOneParticipant(t *testing.T) {
	f := newFixture(t)
	r := f.journal
	if err := connector.Borrow(f.owner).Release(ctx); err == nil {
		t.Fatal("released before a known publication")
	}
	first, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(first).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(first).Release(ctx); err != nil || f.journal.withdrawals.Load() != 0 || f.journal.revoked {
		t.Fatal("release wrote or revoked", err)
	}
	if _, err = connector.Borrow(first).Reconnect(ctx); err == nil {
		t.Fatal("released owner stayed live")
	}
	if err = connector.Borrow(first).Release(ctx); err == nil {
		t.Fatal("released twice")
	}
	f.clock.advance(time.Minute) // renewal changes time, not the seal
	launch := f.launch
	launch.TurnCorrelation = "next-correlation"
	launch.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Second)
	second, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(second).Resume(ctx); err != nil || f.journal.publishes.Load() != 1 || r.resumes.Load() != 1 {
		t.Fatal("resume", err, f.journal.publishes.Load(), r.resumes.Load())
	}
	binding, err := connector.Borrow(second).Reconnect(ctx)
	if err != nil || binding.ParticipantID != f.launch.Participant.ParticipantID || binding.TurnID != "next-correlation" {
		t.Fatal("resumed binding", binding, err)
	}
	if err = connector.Borrow(second).Withdraw(ctx); err != nil || !f.journal.revoked {
		t.Fatal("withdraw of a resumed owner did not revoke", err)
	}
	third, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(third).Resume(ctx); err == nil {
		t.Fatal("revoked participant resumed")
	}
	if _, err = connector.Borrow(third).Reconnect(ctx); err == nil {
		t.Fatal("failed resume exposed liveness")
	}

	g := newFixture(t)
	if err = connector.Borrow(g.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	g.journal.changeResult = func(v *repo.ConnectorPublication) { v.OriginalPublished = true }
	crossed, err := connector.New(&sync.Mutex{}, g.journal, g.guard, g.clock, g.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(crossed).Resume(ctx); err == nil {
		t.Fatal("original publication readback accepted as a resume")
	}
	// A failed resume is one attempt: this owner neither resumes again nor
	// publishes the participant anew.
	resumes := g.journal.resumes.Load()
	if connector.Borrow(crossed).Resume(ctx) == nil || connector.Borrow(crossed).Publish(ctx) == nil ||
		g.journal.resumes.Load() != resumes || g.journal.publishes.Load() != 1 {
		t.Fatal("a failed resume was repeated", g.journal.resumes.Load(), g.journal.publishes.Load())
	}
}
