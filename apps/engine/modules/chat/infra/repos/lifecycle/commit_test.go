package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"testing"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestPlanLedgerKeepsAStoredPlanThroughABrowserCommit(t *testing.T) {
	outcome := PlanOutcome{
		State:          "completed",
		ResponseDigest: hexdigest.Of([]byte("response-original")),
		HTTPStatus:     200,
	}
	for _, recorded := range []*PlanOutcome{nil, &outcome} {
		r, p := initial(t)
		plan := storePlan(t, r, p, "plan-op", recorded)
		if _, err := r.CommitJournal(context.Background(), admissionWrite(t)); err != nil {
			t.Fatal(err)
		}
		image, err := decode(p.raw, r.owner.limits)
		if err != nil || len(image.Writes) != 1 || len(image.Plans) != 1 || !reflect.DeepEqual(image.Plans[0], plan) {
			t.Fatal("stored plan metadata lost", err)
		}
	}
}

func TestExactKnownCASAndRepositoryCopiesHaveOneOwner(t *testing.T) {
	r, p := initial(t)
	copy := *r
	w := admissionWrite(t)
	receipt, err := copy.CommitJournal(context.Background(), w)
	if err != nil || receipt.Write != w || p.replaces != 1 {
		t.Fatal(receipt, err)
	}
	if _, err := r.CommitJournal(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("duplicate replay", err)
	}
	if _, err := copy.CommitJournal(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("copy escaped sticky owner", err)
	}
}

func TestPublicationBeforeLostReplyAndCancelledReplyStayUnknown(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		r, p := initial(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if cancelled {
			p.hook = cancel
		} else {
			p.replaceFault = true
		}
		w := admissionWrite(t)
		receipt, err := r.CommitJournal(ctx, w)
		if receipt != nil || !errors.Is(err, Unknown) || p.replaces != 1 {
			t.Fatal("uncertain publication became known", receipt, err)
		}
		var classified *Failure
		if !errors.As(err, &classified) || !classified.OutcomeUnknown {
			t.Fatal("lost uncertainty", err)
		}
		if _, err := r.CommitJournal(context.Background(), w); !errors.Is(err, Unknown) || p.replaces != 1 {
			t.Fatal("mutation retried", err)
		}
		retained, err := decode(p.raw, r.owner.limits)
		if err != nil || len(retained.Writes) != 1 {
			t.Fatal("publication evidence discarded", err)
		}
	}
}

func TestExternalBytesAndMetadataBoundsRefuseBeforePublication(t *testing.T) {
	r, p := initial(t)
	p.raw = append(p.raw, ' ')
	if _, err := r.CommitJournal(context.Background(), admissionWrite(t)); !errors.Is(err, Unavailable) || p.replaces != 0 {
		t.Fatal("external replacement accepted", err)
	}
	r, p = initial(t)
	r.owner.limits.Records = 1
	w := admissionWrite(t)
	if _, err := r.CommitJournal(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	q, _ := turn.NewQueue(scope.ProfileID, scope.BackendGeneration)
	q.Admit(identity(binding()), digest)
	after, _ := q.Enqueue(identity(binding()))
	next := repoport.JournalWrite{
		Scope:            scope,
		PreviousRevision: 1,
		Revision:         2,
		Entry: repoport.JournalEntry{
			Binding: binding(),
			Kind:    "enqueue",
			Before:  w.Entry.After,
			After:   after,
		},
	}
	if _, err := r.CommitJournal(context.Background(), next); !errors.Is(err, Refused) || p.replaces != 1 {
		t.Fatal("record budget evicted evidence", err)
	}
	r, p = initial(t)
	r.owner.limits.Bytes = len(p.raw)
	if _, err := r.CommitJournal(context.Background(), w); !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("byte budget violated", err)
	}
}

func TestStickyFailureKeepsKnownRefusalSeparateFromUnknown(t *testing.T) {
	r, p := initial(t)
	bad := admissionWrite(t)
	bad.Revision = 2
	firstErr := func() error { _, err := r.CommitJournal(context.Background(), bad); return err }()
	_, again := r.CommitJournal(context.Background(), admissionWrite(t))
	var f *Failure
	if firstErr != again || !errors.As(again, &f) || f.OutcomeUnknown || f.Code != Refused || p.replaces != 0 {
		t.Fatal("known refusal changed classification", firstErr, again)
	}
}
