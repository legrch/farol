package connector_test

import (
	"errors"
	"sync"
	"testing"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestPublicationFailureAfterAcknowledgementAndResumeClassification(t *testing.T) {
	f := newFixture(t)
	var calls int
	f.guard.check = func() {
		calls++
		if calls == 2 {
			f.guard.current = false
		}
	}
	err := f.owner.Publish(ctx)
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || kernel.Of(err) != kernel.Unknown {
		t.Fatal("late guard loss after an acknowledged publication was not unknown", err)
	}

	lost := errors.New("lost resume reply")
	g := newFixture(t)
	r := &lostResumeJournal{
		journal: g.journal,
		err:     lost,
	}
	owner, err := connectorcap.New(&sync.Mutex{}, r, g.guard, g.clock, g.launch)
	if err != nil {
		t.Fatal(err)
	}
	err = owner.Resume(ctx)
	if kernel.Of(err) != kernel.Refused || errors.As(err, &failure) && failure.Code == "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("a read-only resume failure claimed a possible publication", err)
	}
	own := kernel.New(kernel.Unknown, "FIXTURE_OWN_UNKNOWN")
	k := newFixture(t)
	r = &lostResumeJournal{
		journal: k.journal,
		err:     own,
	}
	if owner, err = connectorcap.New(&sync.Mutex{}, r, k.guard, k.clock, k.launch); err != nil {
		t.Fatal(err)
	}
	if err = owner.Resume(ctx); err != error(own) {
		t.Fatal("a marked unknown resume error was reclassified", err)
	}

	h := newFixture(t)
	publish(t, h)
	r = &lostResumeJournal{journal: h.journal}
	h.journal.changeResult = func(v *capabilityport.ConnectorPublication) { v.OriginalPublished = true }
	owner, err = connectorcap.New(&sync.Mutex{}, r, h.guard, h.clock, h.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Resume(ctx); kernel.Of(err) != kernel.Refused {
		t.Fatal("resume readback mismatch stopped being a refusal", err)
	}
}
